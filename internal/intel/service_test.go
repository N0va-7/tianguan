package intel

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"tianguan/internal/alert"
	"tianguan/internal/storage"
)

func TestVirusTotalLookupAndCache(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/ip_addresses/1.2.3.4" {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		if r.Header.Get("x-apikey") != "k" {
			t.Errorf("missing api key")
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": map[string]any{"attributes": map[string]any{
			"last_analysis_stats": map[string]any{"malicious": 8, "suspicious": 1, "harmless": 60, "undetected": 10},
			"tags":                []any{"c2"},
		}}})
	}))
	defer server.Close()
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(NewCacheStore(db), map[string]Provider{"virustotal": NewVirusTotal("k", server.URL, server.Client())}, time.Hour)
	res, err := service.Lookup(context.Background(), "ip", "1.2.3.4", false, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Merged.Verdict != "malicious" || len(res.Results) != 1 || res.Results[0].Cached {
		t.Fatalf("unexpected first lookup: %+v", res)
	}
	res, err = service.Lookup(context.Background(), "ip", "1.2.3.4", false, "")
	if err != nil {
		t.Fatal(err)
	}
	if !res.Results[0].Cached || res.Results[0].RawRef != "intel_cache" {
		t.Fatalf("expected cached result: %+v", res.Results[0])
	}
	if calls.Load() != 1 {
		t.Fatalf("cache did not prevent second provider call: %d", calls.Load())
	}
	_, err = service.Lookup(context.Background(), "ip", "1.2.3.4", true, "")
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 {
		t.Fatalf("refresh did not query provider: %d", calls.Load())
	}
}

func TestThreatBookIPParsing(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scene/ip_reputation" || r.URL.Query().Get("resource") != "8.8.8.8" {
			t.Errorf("unexpected request %s?%s", r.URL.Path, r.URL.RawQuery)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"response_code": 0, "verbose_msg": "Ok",
			"data": map[string]any{"8.8.8.8": map[string]any{"is_malicious": true, "severity": "low", "confidence_level": "low", "judgments": []any{"scanner"}}},
		})
	}))
	defer server.Close()
	provider := NewThreatBook("k", server.URL, server.Client())
	verdict, err := provider.Lookup(context.Background(), alert.IOC{Type: "ip", Value: "8.8.8.8"})
	if err != nil {
		t.Fatal(err)
	}
	if verdict.Verdict != "suspicious" || verdict.Score != 25 || len(verdict.Tags) != 1 {
		t.Fatalf("unexpected verdict: %+v", verdict)
	}
}

func TestMergePrecedence(t *testing.T) {
	ioc := alert.IOC{Type: "domain", Value: "example.com"}
	merged := Merge([]Verdict{
		{IOC: ioc, Verdict: "benign", Score: 5, Tags: []string{"a"}},
		{IOC: ioc, Verdict: "suspicious", Score: 55, Tags: []string{"b"}},
		{IOC: ioc, Verdict: "malicious", Score: 90, Tags: []string{"c"}},
	})
	if merged.Verdict != "malicious" || merged.Score != 90 || len(merged.Tags) != 3 {
		t.Fatalf("bad merge: %+v", merged)
	}
	if Merge(nil).Verdict != "unknown" {
		t.Fatal("empty merge must be unknown")
	}
}

func TestThreatBookChineseLevels(t *testing.T) {
	verdict, score, _ := parseThreatBookVerdict("ip", map[string]any{"is_malicious": true, "severity": "低", "confidence_level": "高"})
	if verdict != "malicious" || score != 40 {
		t.Fatalf("unexpected chinese-level verdict: %s %v", verdict, score)
	}
	verdict, _, _ = parseThreatBookVerdict("domain", map[string]any{"threat_level": "恶意"})
	if verdict != "malicious" {
		t.Fatalf("unexpected chinese threat_level verdict: %s", verdict)
	}
}
