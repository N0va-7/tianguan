package host

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/agent"
	"golang.org/x/crypto/ssh/knownhosts"

	"tianguan/internal/secrets"
)

type Executor struct {
	Inventory *Inventory
	Secrets   *secrets.Store
	Audit     *AuditStore

	DialTimeout       time.Duration
	DefaultTimeout    time.Duration
	OutputBytes       int
	GlobalConcurrency int

	sem       chan struct{}
	hostLocks sync.Map // map[string]*sync.Mutex
}

func NewExecutor(inv *Inventory, secretStore *secrets.Store, audit *AuditStore, dialTimeout time.Duration, globalConcurrency, outputBytes int) *Executor {
	if dialTimeout <= 0 {
		dialTimeout = 10 * time.Second
	}
	if globalConcurrency <= 0 {
		globalConcurrency = 10
	}
	if outputBytes <= 0 {
		outputBytes = 51200
	}
	return &Executor{
		Inventory: inv, Secrets: secretStore, Audit: audit,
		DialTimeout: dialTimeout, DefaultTimeout: 30 * time.Second,
		OutputBytes: outputBytes, GlobalConcurrency: globalConcurrency,
		sem: make(chan struct{}, globalConcurrency),
	}
}

func digestCommand(command string) string {
	sum := sha256.Sum256([]byte(command))
	return hex.EncodeToString(sum[:])
}

func (e *Executor) Execute(ctx context.Context, req ExecRequest) (*ExecResult, error) {
	name := strings.TrimSpace(req.Host)
	if name == "" {
		return nil, fmt.Errorf("host is required")
	}
	h, err := e.Inventory.Get(name)
	if err != nil {
		return nil, err
	}
	payload := req.Command
	isScript := false
	if req.Script != "" {
		payload = req.Script
		isScript = true
	}
	if strings.TrimSpace(payload) == "" {
		return nil, fmt.Errorf("command or script is required")
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = e.DefaultTimeout
	}
	if timeout > time.Hour {
		timeout = time.Hour
	}
	caller := req.Caller
	if caller.Kind == "" {
		caller.Kind = "cli"
	}
	if caller.ID == "" {
		caller.ID = "local"
	}

	select {
	case e.sem <- struct{}{}:
		defer func() { <-e.sem }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	lockAny, _ := e.hostLocks.LoadOrStore(name, &sync.Mutex{})
	lock := lockAny.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	started := time.Now()
	digest := digestCommand(payload)
	res := &ExecResult{Host: name, CommandDigest: digest}
	exitCode, stdout, stderr, timedOut, runErr := e.run(ctx, h, payload, isScript, req.Interpreter, timeout)
	res.DurationMS = time.Since(started).Milliseconds()
	res.ExitCode = exitCode
	res.Stdout = stdout
	res.Stderr = stderr
	res.TimedOut = timedOut
	if runErr != nil {
		res.Error = runErr.Error()
	}
	res.Success = runErr == nil && exitCode != nil && *exitCode == 0
	if e.Audit != nil {
		auditCtx, cancelAudit := context.WithTimeout(context.Background(), 5*time.Second)
		entry, err := e.Audit.Record(auditCtx, AuditEntry{
			Host: name, CommandDigest: digest, CallerKind: caller.Kind, CallerID: caller.ID,
			ExitCode: exitCode, DurationMS: res.DurationMS,
		})
		cancelAudit()
		if err == nil && entry != nil {
			res.AuditID = entry.ID
		} else if err != nil {
			if res.Error != "" {
				res.Error += "; "
			}
			res.Error += "ssh audit recording failed: " + err.Error()
			res.Success = false
		}
	}
	return res, nil
}

func (e *Executor) run(ctx context.Context, h *Host, payload string, isScript bool, interpreter string, timeout time.Duration) (*int, string, string, bool, error) {
	config, closeAuth, err := e.clientConfig(h)
	if err != nil {
		return nil, "", "", false, err
	}
	address := net.JoinHostPort(h.Host, fmt.Sprintf("%d", h.Port))
	dialer := net.Dialer{Timeout: e.DialTimeout}
	dialCtx, cancelDial := context.WithTimeout(ctx, e.DialTimeout)
	conn, err := dialer.DialContext(dialCtx, "tcp", address)
	cancelDial()
	if err != nil {
		return nil, "", "", false, fmt.Errorf("dial %s: %w", address, err)
	}
	_ = conn.SetDeadline(time.Now().Add(e.DialTimeout + 5*time.Second))
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		closeAuth()
		conn.Close()
		return nil, "", "", false, fmt.Errorf("ssh handshake %s: %w", address, err)
	}
	closeAuth()
	_ = conn.SetDeadline(time.Time{})
	client := ssh.NewClient(sshConn, chans, reqs)
	defer client.Close()

	session, err := client.NewSession()
	if err != nil {
		return nil, "", "", false, err
	}
	stdout := newCappedBuffer(e.OutputBytes)
	stderr := newCappedBuffer(e.OutputBytes)
	session.Stdout = stdout
	session.Stderr = stderr
	command := payload
	if isScript {
		command = strings.TrimSpace(interpreter)
		if command == "" {
			command = "/bin/sh -s"
		}
		session.Stdin = strings.NewReader(payload)
	}

	execCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- session.Run(command) }()
	var runErr error
	timedOut := false
	select {
	case runErr = <-done:
	case <-execCtx.Done():
		_ = session.Close()
		_ = client.Close()
		select {
		case <-done:
		case <-time.After(2 * time.Second):
		}
		timedOut = errors.Is(execCtx.Err(), context.DeadlineExceeded)
		runErr = execCtx.Err()
	}
	var exitCode *int
	if runErr == nil {
		code := 0
		exitCode = &code
	} else {
		var exitErr *ssh.ExitError
		if errors.As(runErr, &exitErr) {
			code := exitErr.ExitStatus()
			exitCode = &code
			runErr = nil
		}
	}
	return exitCode, stdout.String(), stderr.String(), timedOut, runErr
}

func (e *Executor) clientConfig(h *Host) (*ssh.ClientConfig, func(), error) {
	methods, closeAuth, err := e.authMethods(h)
	if err != nil {
		return nil, func() {}, err
	}
	hostKeyCallback, err := hostKeyCallback(h)
	if err != nil {
		closeAuth()
		return nil, func() {}, err
	}
	return &ssh.ClientConfig{User: h.User, Auth: methods, HostKeyCallback: hostKeyCallback, Timeout: e.DialTimeout}, closeAuth, nil
}

func (e *Executor) resolveSecret(ref string) (string, error) {
	if e.Secrets == nil {
		return "", fmt.Errorf("secret store unavailable")
	}
	value, ok := e.Secrets.Resolve(ref)
	if !ok || value == "" {
		return "", fmt.Errorf("secret %q not found", ref)
	}
	return value, nil
}

func (e *Executor) authMethods(h *Host) ([]ssh.AuthMethod, func(), error) {
	noop := func() {}
	switch h.Auth.Kind {
	case "password":
		password, err := e.resolveSecret(h.Auth.SecretRef)
		if err != nil {
			return nil, noop, err
		}
		return []ssh.AuthMethod{ssh.Password(password), keyboardInteractive(password)}, noop, nil
	case "key":
		keyPEM, err := e.resolveSecret(h.Auth.SecretRef)
		if err != nil {
			return nil, noop, err
		}
		var signer ssh.Signer
		var parseErr error
		if h.Auth.PassphraseSecretRef != "" {
			passphrase, err := e.resolveSecret(h.Auth.PassphraseSecretRef)
			if err != nil {
				return nil, noop, err
			}
			signer, parseErr = ssh.ParsePrivateKeyWithPassphrase([]byte(keyPEM), []byte(passphrase))
		} else {
			signer, parseErr = ssh.ParsePrivateKey([]byte(keyPEM))
		}
		if parseErr != nil {
			return nil, noop, fmt.Errorf("parse private key for host %s: %w", h.Name, parseErr)
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signer)}, noop, nil
	case "agent":
		socket := os.Getenv("SSH_AUTH_SOCK")
		if socket == "" {
			return nil, noop, fmt.Errorf("SSH_AUTH_SOCK is not set")
		}
		conn, err := net.Dial("unix", socket)
		if err != nil {
			return nil, noop, fmt.Errorf("connect ssh-agent: %w", err)
		}
		agentClient := agent.NewClient(conn)
		signers, err := agentClient.Signers()
		if err != nil {
			conn.Close()
			return nil, noop, fmt.Errorf("load ssh-agent signers: %w", err)
		}
		if len(signers) == 0 {
			conn.Close()
			return nil, noop, fmt.Errorf("ssh-agent has no keys")
		}
		return []ssh.AuthMethod{ssh.PublicKeys(signers...)}, func() { _ = conn.Close() }, nil
	default:
		return nil, noop, fmt.Errorf("unsupported auth kind %q", h.Auth.Kind)
	}
}

func keyboardInteractive(password string) ssh.AuthMethod {
	return ssh.KeyboardInteractive(func(user, instruction string, questions []string, echos []bool) ([]string, error) {
		answers := make([]string, len(questions))
		for i := range answers {
			answers[i] = password
		}
		return answers, nil
	})
}

func hostKeyCallback(h *Host) (ssh.HostKeyCallback, error) {
	if h.HostKey != "" {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.HostKey))
		if err != nil {
			return nil, fmt.Errorf("parse host_key for %s: %w", h.Name, err)
		}
		return ssh.FixedHostKey(key), nil
	}
	files := []string{}
	if home, err := os.UserHomeDir(); err == nil {
		for _, name := range []string{"known_hosts", "known_hosts2"} {
			path := filepath.Join(home, ".ssh", name)
			if st, err := os.Stat(path); err == nil && !st.IsDir() {
				files = append(files, path)
			}
		}
	}
	for _, path := range []string{"/etc/ssh/ssh_known_hosts", "/etc/ssh/ssh_known_hosts2"} {
		if st, err := os.Stat(path); err == nil && !st.IsDir() {
			files = append(files, path)
		}
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no known_hosts file found; pin host_key in hosts.json or create ~/.ssh/known_hosts")
	}
	callback, err := knownhosts.New(files...)
	if err != nil {
		return nil, err
	}
	return callback, nil
}

type cappedBuffer struct {
	limit   int
	buf     bytes.Buffer
	omitted int64
}

func newCappedBuffer(limit int) *cappedBuffer {
	if limit <= 0 {
		limit = 51200
	}
	return &cappedBuffer{limit: limit}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining > 0 {
		if len(p) <= remaining {
			_, _ = b.buf.Write(p)
		} else {
			_, _ = b.buf.Write(p[:remaining])
			b.omitted += int64(len(p) - remaining)
		}
	} else {
		b.omitted += int64(len(p))
	}
	return len(p), nil
}

func (b *cappedBuffer) String() string {
	if b.omitted == 0 {
		return b.buf.String()
	}
	return b.buf.String() + fmt.Sprintf("\n... [truncated %d bytes] ...\n", b.omitted)
}
