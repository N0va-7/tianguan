package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"golang.org/x/crypto/ssh"

	"tianguan/internal/secrets"
)

var (
	ErrNotFound = errors.New("host not found")
	ErrConflict = errors.New("host already exists")
)

var hostNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

type Inventory struct {
	path string
	mu   sync.RWMutex
}

func OpenInventory(path string) (*Inventory, error) {
	inv := &Inventory{path: path}
	if _, err := inv.read(); err != nil {
		return nil, err
	}
	return inv, nil
}

func (i *Inventory) Path() string { return i.path }

func (i *Inventory) read() ([]Host, error) {
	data, err := os.ReadFile(i.path)
	if errors.Is(err, os.ErrNotExist) {
		return []Host{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		return []Host{}, nil
	}
	var hosts []Host
	if err := json.Unmarshal(data, &hosts); err != nil {
		return nil, fmt.Errorf("parse %s: %w", i.path, err)
	}
	return hosts, nil
}

func (i *Inventory) write(hosts []Host) error {
	sort.Slice(hosts, func(a, b int) bool { return hosts[a].Name < hosts[b].Name })
	data, err := json.MarshalIndent(hosts, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(i.path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(i.path), ".hosts-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, i.path)
}

func normalizeTags(tags []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag != "" && !seen[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	sort.Strings(out)
	return out
}

func Normalize(h Host) (Host, error) {
	h.Name = strings.TrimSpace(h.Name)
	h.Host = strings.TrimSpace(h.Host)
	h.User = strings.TrimSpace(h.User)
	h.Group = strings.TrimSpace(h.Group)
	h.Note = strings.TrimSpace(h.Note)
	h.HostKey = strings.TrimSpace(h.HostKey)
	h.Tags = normalizeTags(h.Tags)
	h.Auth.Kind = strings.ToLower(strings.TrimSpace(h.Auth.Kind))
	h.Auth.SecretRef = strings.TrimSpace(h.Auth.SecretRef)
	h.Auth.PassphraseSecretRef = strings.TrimSpace(h.Auth.PassphraseSecretRef)
	if h.Port == 0 {
		h.Port = 22
	}
	if h.Auth.Kind == "" {
		h.Auth.Kind = "agent"
	}
	if !hostNameRE.MatchString(h.Name) {
		return h, fmt.Errorf("host name must match [A-Za-z0-9][A-Za-z0-9_.-]*")
	}
	if h.Host == "" {
		return h, fmt.Errorf("host address is required")
	}
	if h.Port < 1 || h.Port > 65535 {
		return h, fmt.Errorf("port must be 1-65535")
	}
	if h.User == "" {
		return h, fmt.Errorf("user is required")
	}
	switch h.Auth.Kind {
	case "key", "password":
		if !strings.HasPrefix(h.Auth.SecretRef, secrets.RefPrefix) {
			return h, fmt.Errorf("auth.secret_ref must be a secret:// reference; never put credentials in hosts.json")
		}
	case "agent":
		if h.Auth.SecretRef != "" {
			return h, fmt.Errorf("agent auth must not have secret_ref")
		}
	default:
		return h, fmt.Errorf("auth.kind must be key|password|agent")
	}
	if h.Auth.PassphraseSecretRef != "" && h.Auth.Kind != "key" {
		return h, fmt.Errorf("passphrase_secret_ref is only valid for key auth")
	}
	if h.Auth.PassphraseSecretRef != "" && !strings.HasPrefix(h.Auth.PassphraseSecretRef, secrets.RefPrefix) {
		return h, fmt.Errorf("passphrase_secret_ref must be a secret:// reference")
	}
	if h.HostKey != "" {
		if _, _, _, _, err := ssh.ParseAuthorizedKey([]byte(h.HostKey)); err != nil {
			return h, fmt.Errorf("host_key must be an OpenSSH public key: %w", err)
		}
	}
	return h, nil
}

func (i *Inventory) List() ([]Host, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	hosts, err := i.read()
	if err != nil {
		return nil, err
	}
	out := append([]Host(nil), hosts...)
	return out, nil
}

func (i *Inventory) Get(name string) (*Host, error) {
	i.mu.RLock()
	defer i.mu.RUnlock()
	hosts, err := i.read()
	if err != nil {
		return nil, err
	}
	for _, h := range hosts {
		if h.Name == name {
			copy := h
			return &copy, nil
		}
	}
	return nil, ErrNotFound
}

func (i *Inventory) Create(h Host) (*Host, error) {
	h, err := Normalize(h)
	if err != nil {
		return nil, err
	}
	i.mu.Lock()
	defer i.mu.Unlock()
	hosts, err := i.read()
	if err != nil {
		return nil, err
	}
	for _, existing := range hosts {
		if existing.Name == h.Name {
			return nil, ErrConflict
		}
	}
	hosts = append(hosts, h)
	if err := i.write(hosts); err != nil {
		return nil, err
	}
	return &h, nil
}

func (i *Inventory) Delete(name string) error {
	i.mu.Lock()
	defer i.mu.Unlock()
	hosts, err := i.read()
	if err != nil {
		return err
	}
	out := hosts[:0]
	found := false
	for _, h := range hosts {
		if h.Name == name {
			found = true
			continue
		}
		out = append(out, h)
	}
	if !found {
		return ErrNotFound
	}
	return i.write(out)
}
