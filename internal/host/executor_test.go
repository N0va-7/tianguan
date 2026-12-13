package host

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"io"
	"net"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/ssh"

	"tianguan/internal/secrets"
	"tianguan/internal/storage"
)

type testSSHServer struct {
	listener net.Listener
	signer   ssh.Signer
	close    func()
}

type exitStatusPayload struct{ Status uint32 }

func startTestSSHServer(t *testing.T, password string, clientPublic ssh.PublicKey) *testSSHServer {
	t.Helper()
	_, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	hostSigner, err := ssh.NewSignerFromKey(priv)
	if err != nil {
		t.Fatal(err)
	}
	config := &ssh.ServerConfig{
		PasswordCallback: func(conn ssh.ConnMetadata, pass []byte) (*ssh.Permissions, error) {
			if string(pass) == password {
				return nil, nil
			}
			return nil, fmt.Errorf("bad password")
		},
		PublicKeyCallback: func(conn ssh.ConnMetadata, key ssh.PublicKey) (*ssh.Permissions, error) {
			if clientPublic != nil && string(key.Marshal()) == string(clientPublic.Marshal()) {
				return nil, nil
			}
			return nil, fmt.Errorf("bad key")
		},
	}
	config.AddHostKey(hostSigner)
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				close(done)
				return
			}
			go handleTestSSHConn(conn, config)
		}
	}()
	server := &testSSHServer{listener: listener, signer: hostSigner}
	server.close = func() {
		listener.Close()
		<-done
	}
	t.Cleanup(server.close)
	return server
}

func handleTestSSHConn(conn net.Conn, config *ssh.ServerConfig) {
	sshConn, chans, reqs, err := ssh.NewServerConn(conn, config)
	if err != nil {
		conn.Close()
		return
	}
	defer sshConn.Close()
	go ssh.DiscardRequests(reqs)
	for newChannel := range chans {
		if newChannel.ChannelType() != "session" {
			newChannel.Reject(ssh.UnknownChannelType, "unsupported")
			continue
		}
		channel, requests, err := newChannel.Accept()
		if err != nil {
			continue
		}
		go handleTestSSHSession(channel, requests)
	}
}

func handleTestSSHSession(channel ssh.Channel, requests <-chan *ssh.Request) {
	for req := range requests {
		if req.Type != "exec" {
			req.Reply(false, nil)
			continue
		}
		var payload struct{ Command string }
		if err := ssh.Unmarshal(req.Payload, &payload); err != nil {
			req.Reply(false, nil)
			continue
		}
		req.Reply(true, nil)
		runFakeCommand(channel, payload.Command)
		return
	}
	channel.Close()
}

func runFakeCommand(channel ssh.Channel, command string) {
	defer channel.Close()
	status := uint32(0)
	writeStatus := func() {
		_, _ = channel.SendRequest("exit-status", false, ssh.Marshal(exitStatusPayload{Status: status}))
	}
	defer writeStatus()
	switch {
	case command == "printf tianguan-ssh-ok":
		_, _ = io.WriteString(channel, "tianguan-ssh-ok")
	case command == "echo out; echo err >&2":
		_, _ = io.WriteString(channel, "out\n")
		_, _ = io.WriteString(channel.Stderr(), "err\n")
	case command == "exit 7":
		_, _ = io.WriteString(channel.Stderr(), "failed\n")
		status = 7
	case command == "sleep 5":
		time.Sleep(300 * time.Millisecond)
	case command == "/bin/sh -s" || command == "/bin/bash -s":
		data, _ := io.ReadAll(channel)
		script := string(data)
		if strings.Contains(script, "echo script-ok") {
			_, _ = io.WriteString(channel, "script-ok\n")
		} else {
			_, _ = io.WriteString(channel.Stderr(), "unexpected script\n")
			status = 2
		}
	case strings.HasPrefix(command, "echo "):
		_, _ = io.WriteString(channel, strings.TrimPrefix(command, "echo ")+"\n")
	default:
		_, _ = io.WriteString(channel.Stderr(), "unknown fake command\n")
		status = 127
	}
}

func executorFixture(t *testing.T) (*Executor, *Inventory, *secrets.Store, *testSSHServer) {
	t.Helper()
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	secretStore, err := secrets.Open(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := secretStore.Set("ssh.test.password", "secret-password"); err != nil {
		t.Fatal(err)
	}
	server := startTestSSHServer(t, "secret-password", nil)
	inv, err := OpenInventory(filepath.Join(dir, "hosts.json"))
	if err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(inv, secretStore, NewAuditStore(db), time.Second, 2, 4096)
	return executor, inv, secretStore, server
}

func addPasswordHost(t *testing.T, inv *Inventory, server *testSSHServer) {
	t.Helper()
	_, port, _ := net.SplitHostPort(server.listener.Addr().String())
	var portNum int
	_, _ = fmt.Sscanf(port, "%d", &portNum)
	_, err := inv.Create(Host{
		Name: "test-host", Host: "127.0.0.1", Port: portNum, User: "test",
		Auth:    Auth{Kind: "password", SecretRef: "secret://ssh.test.password"},
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.signer.PublicKey()))),
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestInventoryValidationAndCRUD(t *testing.T) {
	dir := t.TempDir()
	inv, err := OpenInventory(filepath.Join(dir, "hosts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := inv.Create(Host{Name: "bad", Host: "x", User: "u", Auth: Auth{Kind: "password", SecretRef: "plain-password"}}); err == nil {
		t.Fatal("plaintext credential accepted")
	}
	if _, err := inv.Create(Host{Name: "agent-host", Host: "example.internal", User: "me", Auth: Auth{Kind: "agent"}, Tags: []string{"b", "a", "a"}}); err != nil {
		t.Fatal(err)
	}
	got, err := inv.Get("agent-host")
	if err != nil || got.Port != 22 || len(got.Tags) != 2 {
		t.Fatalf("bad host: %v %+v", err, got)
	}
	if _, err := inv.Create(*got); err != ErrConflict {
		t.Fatalf("duplicate should conflict: %v", err)
	}
	if err := inv.Delete("agent-host"); err != nil {
		t.Fatal(err)
	}
	if _, err := inv.Get("agent-host"); err != ErrNotFound {
		t.Fatalf("deleted host still present: %v", err)
	}
}

func TestSSHExecutePasswordAndAudit(t *testing.T) {
	executor, inv, _, server := executorFixture(t)
	addPasswordHost(t, inv, server)
	res, err := executor.Execute(context.Background(), ExecRequest{Host: "test-host", Command: "printf tianguan-ssh-ok", Caller: Caller{Kind: "test", ID: "unit"}})
	if err != nil {
		t.Fatalf("execute: %v", err)
	}
	if !res.Success || res.Stdout != "tianguan-ssh-ok" || res.ExitCode == nil || *res.ExitCode != 0 || res.AuditID == "" {
		t.Fatalf("bad result: %+v", res)
	}
	audits, err := executor.Audit.List(context.Background(), 10)
	if err != nil || len(audits) != 1 {
		t.Fatalf("audit list: %v %+v", err, audits)
	}
	if audits[0].CommandDigest != res.CommandDigest || audits[0].CallerKind != "test" || audits[0].ExitCode == nil {
		t.Fatalf("bad audit: %+v", audits[0])
	}
}

func TestSSHExecuteScriptAndNonZero(t *testing.T) {
	executor, inv, _, server := executorFixture(t)
	addPasswordHost(t, inv, server)
	res, err := executor.Execute(context.Background(), ExecRequest{Host: "test-host", Script: "echo script-ok\n", Caller: Caller{Kind: "test", ID: "unit"}})
	if err != nil || !res.Success || res.Stdout != "script-ok\n" {
		t.Fatalf("script result: %v %+v", err, res)
	}
	res, err = executor.Execute(context.Background(), ExecRequest{Host: "test-host", Command: "exit 7"})
	if err != nil {
		t.Fatalf("nonzero execute returned transport error: %v", err)
	}
	if res.Success || res.ExitCode == nil || *res.ExitCode != 7 || res.Stderr != "failed\n" {
		t.Fatalf("bad nonzero result: %+v", res)
	}
}

func TestSSHExecuteKeyAuth(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	secretStore, err := secrets.Open(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	if err := secretStore.Set("ssh.test.key", string(keyPEM)); err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}
	server := startTestSSHServer(t, "unused", clientSigner.PublicKey())
	inv, err := OpenInventory(filepath.Join(dir, "hosts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var portNum int
	_, _ = fmt.Sscanf(strings.TrimPrefix(server.listener.Addr().String(), "127.0.0.1:"), "%d", &portNum)
	_, err = inv.Create(Host{
		Name: "key-host", Host: "127.0.0.1", Port: portNum, User: "test",
		Auth: Auth{Kind: "key", SecretRef: "secret://ssh.test.key"}, HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.signer.PublicKey()))),
	})
	if err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(inv, secretStore, NewAuditStore(db), time.Second, 2, 4096)
	res, err := executor.Execute(context.Background(), ExecRequest{Host: "key-host", Command: "printf tianguan-ssh-ok"})
	if err != nil || !res.Success {
		t.Fatalf("key auth execute: %v %+v", err, res)
	}
}

func TestSSHExecuteEncryptedKeyAuth(t *testing.T) {
	dir := t.TempDir()
	db, err := storage.Open(filepath.Join(dir, "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	secretStore, err := secrets.Open(filepath.Join(dir, "secrets.json"))
	if err != nil {
		t.Fatal(err)
	}
	_, clientPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	block, err := ssh.MarshalPrivateKeyWithPassphrase(clientPriv, "test", []byte("key-pass"))
	if err != nil {
		t.Fatal(err)
	}
	if err := secretStore.Set("ssh.test.key", string(pem.EncodeToMemory(block))); err != nil {
		t.Fatal(err)
	}
	if err := secretStore.Set("ssh.test.key.pass", "key-pass"); err != nil {
		t.Fatal(err)
	}
	clientSigner, err := ssh.NewSignerFromKey(clientPriv)
	if err != nil {
		t.Fatal(err)
	}
	server := startTestSSHServer(t, "unused", clientSigner.PublicKey())
	inv, err := OpenInventory(filepath.Join(dir, "hosts.json"))
	if err != nil {
		t.Fatal(err)
	}
	var portNum int
	_, _ = fmt.Sscanf(strings.TrimPrefix(server.listener.Addr().String(), "127.0.0.1:"), "%d", &portNum)
	_, err = inv.Create(Host{
		Name: "encrypted-key-host", Host: "127.0.0.1", Port: portNum, User: "test",
		Auth:    Auth{Kind: "key", SecretRef: "secret://ssh.test.key", PassphraseSecretRef: "secret://ssh.test.key.pass"},
		HostKey: strings.TrimSpace(string(ssh.MarshalAuthorizedKey(server.signer.PublicKey()))),
	})
	if err != nil {
		t.Fatal(err)
	}
	executor := NewExecutor(inv, secretStore, NewAuditStore(db), time.Second, 2, 4096)
	res, err := executor.Execute(context.Background(), ExecRequest{Host: "encrypted-key-host", Command: "printf tianguan-ssh-ok"})
	if err != nil || !res.Success {
		t.Fatalf("encrypted key auth execute: %v %+v", err, res)
	}
}

func TestSSHRejectsMismatchedPinnedHostKey(t *testing.T) {
	executor, inv, _, server := executorFixture(t)
	addPasswordHost(t, inv, server)
	_, wrongPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	wrongSigner, err := ssh.NewSignerFromKey(wrongPriv)
	if err != nil {
		t.Fatal(err)
	}
	item, err := inv.Get("test-host")
	if err != nil {
		t.Fatal(err)
	}
	if err := inv.Delete(item.Name); err != nil {
		t.Fatal(err)
	}
	item.HostKey = strings.TrimSpace(string(ssh.MarshalAuthorizedKey(wrongSigner.PublicKey())))
	if _, err := inv.Create(*item); err != nil {
		t.Fatal(err)
	}
	res, err := executor.Execute(context.Background(), ExecRequest{Host: "test-host", Command: "printf tianguan-ssh-ok"})
	if err != nil {
		t.Fatalf("host-key failure should be an execution result, not transport error: %v", err)
	}
	if res.Success || !strings.Contains(res.Error, "host key") {
		t.Fatalf("mismatched host key unexpectedly accepted: %+v", res)
	}
}

func TestSSHExecutionTimeout(t *testing.T) {
	executor, inv, _, server := executorFixture(t)
	addPasswordHost(t, inv, server)
	started := time.Now()
	res, err := executor.Execute(context.Background(), ExecRequest{Host: "test-host", Command: "sleep 5", Timeout: 30 * time.Millisecond})
	if err != nil {
		t.Fatalf("timeout should be an execution result: %v", err)
	}
	if res.Success || !res.TimedOut || res.Error == "" {
		t.Fatalf("bad timeout result: %+v", res)
	}
	if time.Since(started) > 2*time.Second {
		t.Fatalf("timeout did not terminate execution promptly: %+v", res)
	}
	if res.AuditID == "" {
		t.Fatalf("timeout execution was not audited: %+v", res)
	}
}
