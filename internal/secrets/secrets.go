// Package secrets implements the local secret store: a single JSON file
// with 0600 permissions holding API keys, tokens and credentials.
package secrets

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"sync"
)

// Store is a file-backed key-value secret store.
type Store struct {
	path string
	mu   sync.Mutex
	data map[string]string
}

// Open loads (or initializes) the store at path.
func Open(path string) (*Store, error) {
	s := &Store{path: path, data: map[string]string{}}
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	if len(data) > 0 {
		if err := json.Unmarshal(data, &s.data); err != nil {
			return nil, fmt.Errorf("parse %s: %w", path, err)
		}
	}
	return s, nil
}

// Get returns the secret for key, or ("", false).
func (s *Store) Get(key string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.data[key]
	return v, ok
}

// Set writes a secret and persists the file with 0600.
func (s *Store) Set(key, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data[key] = value
	return s.flush()
}

// Delete removes a key; returns false when absent.
func (s *Store) Delete(key string) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.data[key]; !ok {
		return false, nil
	}
	delete(s.data, key)
	return true, s.flush()
}

// Keys lists secret names (never values), sorted.
func (s *Store) Keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.data))
	for k := range s.data {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func (s *Store) flush() error {
	data, err := json.MarshalIndent(s.data, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(s.path, append(data, '\n'), 0o600)
}

// PermError returns an error when the file exists with permissions
// broader than 0600.
func PermError(path string) error {
	st, err := os.Stat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if perm := st.Mode().Perm(); perm&0o077 != 0 {
		return fmt.Errorf("permissions %o too broad, want 0600", perm)
	}
	return nil
}

// RefPrefix marks a value in config/hosts files as a secret reference.
const RefPrefix = "secret://"

// Resolve turns a "secret://name" reference into the stored secret.
// Plain values pass through unchanged (second return value reports resolution).
func (s *Store) Resolve(v string) (string, bool) {
	if !strings.HasPrefix(v, RefPrefix) {
		return v, false
	}
	key := strings.TrimPrefix(v, RefPrefix)
	val, ok := s.Get(key)
	return val, ok
}
