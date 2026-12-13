package intel

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"tianguan/internal/alert"
	"tianguan/internal/config"
	"tianguan/internal/secrets"
)

type Service struct {
	Cache     *CacheStore
	Providers map[string]Provider
	TTL       time.Duration
	HTTP      *http.Client
	// Emit is called after every lookup with the complete response. The server
	// installs an SSE hook; embedded/tests may leave nil.
	Emit func(*LookupResponse)

	mu sync.Mutex // serializes provider writes enough for SQLite while keeping logic simple
}

func NewService(cache *CacheStore, providers map[string]Provider, ttl time.Duration) *Service {
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	if providers == nil {
		providers = map[string]Provider{}
	}
	return &Service{Cache: cache, Providers: providers, TTL: ttl, HTTP: &http.Client{Timeout: 20 * time.Second}}
}

// BuildProviders constructs configured built-in intelligence providers. Keys
// may be secret:// references or plain values (plain values are useful for
// tests, but secret references remain the documented configuration).
func BuildProviders(cfg config.IntelConfig, secretStore *secrets.Store, client *http.Client) (map[string]Provider, []string) {
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	out := map[string]Provider{}
	warnings := []string{}
	for name, pc := range cfg.Providers {
		key := pc.APIKey
		if strings.HasPrefix(key, secrets.RefPrefix) {
			resolved, ok := secretStore.Resolve(key)
			if !ok || resolved == "" {
				warnings = append(warnings, fmt.Sprintf("intel provider %s key %q is not present in secrets", name, key))
				continue
			}
			key = resolved
		}
		if key == "" {
			warnings = append(warnings, fmt.Sprintf("intel provider %s has no api key", name))
			continue
		}
		switch strings.ToLower(name) {
		case "virustotal":
			out["virustotal"] = NewVirusTotal(key, pc.BaseURL, client)
		case "threatbook":
			out["threatbook"] = NewThreatBook(key, pc.BaseURL, client)
		default:
			warnings = append(warnings, fmt.Sprintf("unknown intel provider %q", name))
		}
	}
	return out, warnings
}

func (s *Service) ProviderNames() []string {
	names := make([]string, 0, len(s.Providers))
	for name := range s.Providers {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}

func (s *Service) Lookup(ctx context.Context, typ, value string, refresh bool, providerFilter string) (*LookupResponse, error) {
	ioc, err := alert.NormalizeIOC(typ, value)
	if err != nil {
		return nil, err
	}
	names := s.ProviderNames()
	if providerFilter != "" {
		providerFilter = strings.ToLower(strings.TrimSpace(providerFilter))
		if _, ok := s.Providers[providerFilter]; !ok {
			return nil, fmt.Errorf("intel provider %q is not configured", providerFilter)
		}
		names = []string{providerFilter}
	}
	resp := &LookupResponse{IOC: ioc, Results: []Verdict{}}
	for _, name := range names {
		provider := s.Providers[name]
		if provider == nil {
			continue
		}
		if !refresh && s.Cache != nil {
			if cached, err := s.Cache.Get(ctx, ioc, name); err == nil && cached != nil && time.Since(cached.FetchedAt) < s.TTL {
				resp.Results = append(resp.Results, *cached)
				continue
			}
		}
		verdict, err := provider.Lookup(ctx, ioc)
		if err != nil {
			resp.Results = append(resp.Results, Verdict{IOC: ioc, Provider: name, Verdict: "unknown", FetchedAt: time.Now().UTC(), Error: err.Error()})
			continue
		}
		if verdict == nil {
			resp.Results = append(resp.Results, Verdict{IOC: ioc, Provider: name, Verdict: "unknown", FetchedAt: time.Now().UTC(), Error: "provider returned no verdict"})
			continue
		}
		verdict.IOC = ioc
		verdict.Provider = name
		if verdict.FetchedAt.IsZero() {
			verdict.FetchedAt = time.Now().UTC()
		}
		verdict.Cached = false
		if s.Cache != nil {
			s.mu.Lock()
			_ = s.Cache.Put(ctx, *verdict)
			s.mu.Unlock()
		}
		resp.Results = append(resp.Results, *verdict)
	}
	resp.Merged = Merge(resp.Results)
	if s.Emit != nil {
		s.Emit(resp)
	}
	return resp, nil
}
