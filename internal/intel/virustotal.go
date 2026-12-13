package intel

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"tianguan/internal/alert"
)

const defaultVirusTotalBaseURL = "https://www.virustotal.com/api/v3"

type virusTotal struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewVirusTotal(apiKey, baseURL string, client *http.Client) Provider {
	if baseURL == "" {
		baseURL = defaultVirusTotalBaseURL
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &virusTotal{apiKey: apiKey, baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

func (v *virusTotal) Name() string { return "virustotal" }

func (v *virusTotal) Lookup(ctx context.Context, ioc alert.IOC) (*Verdict, error) {
	var path string
	switch ioc.Type {
	case "ip":
		path = "/ip_addresses/" + ioc.Value
	case "domain":
		path = "/domains/" + ioc.Value
	case "hash":
		path = "/files/" + ioc.Value
	case "url":
		path = "/urls/" + base64.RawURLEncoding.EncodeToString([]byte(ioc.Value))
	default:
		return nil, fmt.Errorf("unsupported ioc type %q", ioc.Type)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, v.baseURL+path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("x-apikey", v.apiKey)
	req.Header.Set("accept", "application/json")
	resp, err := v.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("virustotal HTTP %d: %s", resp.StatusCode, truncate(string(data), 240))
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	attrs := nestedMap(payload, "data", "attributes")
	stats := mapValue(attrs, "last_analysis_stats")
	malicious := numberValue(stats, "malicious")
	suspicious := numberValue(stats, "suspicious")
	harmless := numberValue(stats, "harmless")
	undetected := numberValue(stats, "undetected")
	total := malicious + suspicious + harmless + undetected
	score := 0.0
	if total > 0 {
		score = malicious / total * 100
	}
	verdict := "unknown"
	switch {
	case malicious >= 3 || (malicious > 0 && score >= 10):
		verdict = "malicious"
	case malicious > 0 || suspicious > 0:
		verdict = "suspicious"
	case total > 0:
		verdict = "benign"
	}
	tags := append(stringsFromAny(attrs["tags"]), stringsFromAny(attrs["threat_names"])...)
	return &Verdict{IOC: ioc, Verdict: verdict, Score: round1(score), Tags: uniqueStrings(tags), Provider: v.Name(), Raw: json.RawMessage(data), FetchedAt: time.Now().UTC()}, nil
}

func nestedMap(root map[string]any, keys ...string) map[string]any {
	cur := root
	for _, key := range keys {
		next, ok := cur[key].(map[string]any)
		if !ok {
			return map[string]any{}
		}
		cur = next
	}
	return cur
}

func mapValue(root map[string]any, key string) map[string]any {
	v, _ := root[key].(map[string]any)
	return v
}

func numberValue(root map[string]any, key string) float64 {
	switch v := root[key].(type) {
	case float64:
		return v
	case int:
		return float64(v)
	case json.Number:
		f, _ := v.Float64()
		return f
	default:
		return 0
	}
}

func stringsFromAny(v any) []string {
	out := []string{}
	switch x := v.(type) {
	case []any:
		for _, item := range x {
			if s, ok := item.(string); ok && s != "" {
				out = append(out, s)
			}
		}
	case []string:
		out = append(out, x...)
	case string:
		if x != "" {
			out = append(out, x)
		}
	}
	return out
}

func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item != "" && !seen[item] {
			seen[item] = true
			out = append(out, item)
		}
	}
	return out
}

func round1(v float64) float64 {
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return float64(int(v*10+0.5)) / 10
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
