package intel

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"tianguan/internal/alert"
)

type CacheStore struct{ db *sql.DB }

func NewCacheStore(db *sql.DB) *CacheStore { return &CacheStore{db: db} }

func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func parseTime(s string) time.Time  { t, _ := time.Parse(time.RFC3339, s); return t }

func (s *CacheStore) Get(ctx context.Context, ioc alert.IOC, provider string) (*Verdict, error) {
	var payload, fetched string
	err := s.db.QueryRowContext(ctx, `SELECT verdict_json,fetched_at FROM intel_cache WHERE ioc_type=? AND ioc_value=? AND provider=?`, ioc.Type, ioc.Value, provider).Scan(&payload, &fetched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var v Verdict
	if err := json.Unmarshal([]byte(payload), &v); err != nil {
		return nil, err
	}
	v.Cached = true
	v.RawRef = "intel_cache"
	v.FetchedAt = parseTime(fetched)
	return &v, nil
}

func (s *CacheStore) Put(ctx context.Context, v Verdict) error {
	v.Cached = false
	v.RawRef = ""
	payload, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO intel_cache(ioc_type,ioc_value,provider,verdict_json,fetched_at) VALUES (?,?,?,?,?)
		ON CONFLICT(ioc_type,ioc_value,provider) DO UPDATE SET verdict_json=excluded.verdict_json,fetched_at=excluded.fetched_at`,
		v.IOC.Type, v.IOC.Value, v.Provider, string(payload), timeString(v.FetchedAt))
	return err
}

func (s *CacheStore) ForValue(ctx context.Context, value string) ([]Verdict, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT verdict_json,fetched_at FROM intel_cache WHERE ioc_value=? ORDER BY provider`, value)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Verdict{}
	for rows.Next() {
		var payload, fetched string
		if err := rows.Scan(&payload, &fetched); err != nil {
			return nil, err
		}
		var v Verdict
		if json.Unmarshal([]byte(payload), &v) == nil {
			v.Cached = true
			v.RawRef = "intel_cache"
			v.FetchedAt = parseTime(fetched)
			out = append(out, v)
		}
	}
	return out, rows.Err()
}
