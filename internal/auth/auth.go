// Package auth implements local user login sessions and API tokens.
package auth

import (
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"tianguan/internal/ids"
)

const (
	LoginCookieName = "tianguan_session"
	LoginTTL        = 7 * 24 * time.Hour
	KindLogin       = "login"
	KindToken       = "token"
)

var (
	ErrConflict        = errors.New("conflict")
	ErrUnauthorized    = errors.New("unauthorized")
	ErrNotFound        = errors.New("not found")
	ErrInvalidArgument = errors.New("invalid argument")
)

type Identity struct {
	UserID   string `json:"user_id"`
	Username string `json:"username"`
	Kind     string `json:"auth_kind"`
	TokenID  string `json:"token_id,omitempty"`
}

type APITokenInfo struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
}

type Store struct {
	db *sql.DB
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func utcNow() time.Time             { return time.Now().UTC().Truncate(time.Microsecond) }
func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func parseTime(s string) time.Time  { t, _ := time.Parse(time.RFC3339, s); return t }

func tokenHash(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

func newToken(prefix string) (string, error) {
	buf := make([]byte, 32)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(buf), nil
}

func validName(s string) bool {
	s = strings.TrimSpace(s)
	return len(s) >= 1 && len(s) <= 80 && !strings.ContainsAny(s, "\x00\r\n/\\")
}

func (s *Store) UserCount() (int, error) {
	var n int
	err := s.db.QueryRow(`SELECT COUNT(1) FROM users`).Scan(&n)
	return n, err
}

// Bootstrap creates the first local user. It is a conflict once any user exists.
func (s *Store) Bootstrap(username, password string) error {
	username = strings.TrimSpace(username)
	if !validName(username) || len(password) < 8 {
		return fmt.Errorf("%w: username required and password must be at least 8 characters", ErrInvalidArgument)
	}
	count, err := s.UserCount()
	if err != nil {
		return err
	}
	if count > 0 {
		return fmt.Errorf("%w: bootstrap user already exists", ErrConflict)
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO users(id,username,password_bcrypt,created_at) VALUES (?,?,?,?)`,
		ids.ULID(), username, string(hash), timeString(utcNow()))
	return err
}

// Login verifies username/password and returns a new opaque login token.
func (s *Store) Login(username, password string) (string, time.Time, error) {
	var userID, hash string
	err := s.db.QueryRow(`SELECT id,password_bcrypt FROM users WHERE username = ?`, strings.TrimSpace(username)).Scan(&userID, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return "", time.Time{}, ErrUnauthorized
	}
	if err != nil {
		return "", time.Time{}, err
	}
	if bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) != nil {
		return "", time.Time{}, ErrUnauthorized
	}
	token, err := newToken("tgs_")
	if err != nil {
		return "", time.Time{}, err
	}
	expires := utcNow().Add(LoginTTL)
	_, err = s.db.Exec(`INSERT INTO login_sessions(id,user_id,token_hash,expires_at,created_at) VALUES (?,?,?,?,?)`,
		ids.ULID(), userID, tokenHash(token), timeString(expires), timeString(utcNow()))
	if err != nil {
		return "", time.Time{}, err
	}
	return token, expires, nil
}

func (s *Store) Logout(token string) error {
	_, err := s.db.Exec(`DELETE FROM login_sessions WHERE token_hash = ?`, tokenHash(token))
	return err
}

func (s *Store) authenticateLogin(token string) (*Identity, error) {
	row := s.db.QueryRow(`SELECT u.id,u.username,l.expires_at FROM login_sessions l JOIN users u ON u.id=l.user_id WHERE l.token_hash = ?`, tokenHash(token))
	var id, username, expires string
	if err := row.Scan(&id, &username, &expires); err != nil {
		return nil, ErrUnauthorized
	}
	if utcNow().After(parseTime(expires)) {
		_, _ = s.db.Exec(`DELETE FROM login_sessions WHERE token_hash = ?`, tokenHash(token))
		return nil, ErrUnauthorized
	}
	return &Identity{UserID: id, Username: username, Kind: KindLogin}, nil
}

func (s *Store) authenticateAPIToken(token string) (*Identity, error) {
	row := s.db.QueryRow(`SELECT id,name FROM api_tokens WHERE token_hash = ?`, tokenHash(token))
	var id, name string
	if err := row.Scan(&id, &name); err != nil {
		return nil, ErrUnauthorized
	}
	_, _ = s.db.Exec(`UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, timeString(utcNow()), id)
	// API tokens are machine credentials. There is no separate user row for them in V1;
	// expose the token name as the actor while keeping auth_kind explicit.
	return &Identity{UserID: "token:" + id, Username: name, Kind: KindToken, TokenID: id}, nil
}

// AuthenticateBearer accepts API tokens and login tokens as bearer credentials.
func (s *Store) AuthenticateBearer(token string) (*Identity, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrUnauthorized
	}
	if id, err := s.authenticateAPIToken(token); err == nil {
		return id, nil
	}
	return s.authenticateLogin(token)
}

func (s *Store) AuthenticateCookie(token string) (*Identity, error) {
	if strings.TrimSpace(token) == "" {
		return nil, ErrUnauthorized
	}
	return s.authenticateLogin(token)
}

func (s *Store) CreateAPIToken(name string) (string, *APITokenInfo, error) {
	name = strings.TrimSpace(name)
	if !validName(name) {
		return "", nil, fmt.Errorf("%w: token name required", ErrInvalidArgument)
	}
	token, err := newToken("tg_")
	if err != nil {
		return "", nil, err
	}
	id := ids.ULID()
	created := utcNow()
	_, err = s.db.Exec(`INSERT INTO api_tokens(id,name,token_hash,created_at) VALUES (?,?,?,?)`, id, name, tokenHash(token), timeString(created))
	if err != nil {
		if strings.Contains(strings.ToLower(err.Error()), "unique") {
			return "", nil, fmt.Errorf("%w: api token %q already exists", ErrConflict, name)
		}
		return "", nil, err
	}
	return token, &APITokenInfo{ID: id, Name: name, CreatedAt: created}, nil
}

func (s *Store) ListAPITokens() ([]APITokenInfo, error) {
	rows, err := s.db.Query(`SELECT id,name,created_at,last_used_at FROM api_tokens ORDER BY created_at DESC, id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []APITokenInfo{}
	for rows.Next() {
		var info APITokenInfo
		var created string
		var last sql.NullString
		if err := rows.Scan(&info.ID, &info.Name, &created, &last); err != nil {
			return nil, err
		}
		info.CreatedAt = parseTime(created)
		if last.Valid {
			t := parseTime(last.String)
			info.LastUsedAt = &t
		}
		out = append(out, info)
	}
	return out, rows.Err()
}

func (s *Store) DeleteAPIToken(name string) error {
	res, err := s.db.Exec(`DELETE FROM api_tokens WHERE name = ?`, name)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}
