package intel

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"tianguan/internal/alert"
)

const defaultThreatBookBaseURL = "https://api.threatbook.cn/v3"

type threatBook struct {
	apiKey  string
	baseURL string
	client  *http.Client
}

func NewThreatBook(apiKey, baseURL string, client *http.Client) Provider {
	if baseURL == "" {
		baseURL = defaultThreatBookBaseURL
	}
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	return &threatBook{apiKey: apiKey, baseURL: strings.TrimRight(baseURL, "/"), client: client}
}

func (t *threatBook) Name() string { return "threatbook" }

func (t *threatBook) Lookup(ctx context.Context, ioc alert.IOC) (*Verdict, error) {
	var path, param string
	switch ioc.Type {
	case "ip":
		path, param = "/scene/ip_reputation", "resource"
	case "domain":
		path, param = "/domain/query", "resource"
	case "hash":
		path, param = "/file/report", "resource"
	case "url":
		path, param = "/url/report", "url"
	default:
		return nil, fmt.Errorf("unsupported ioc type %q", ioc.Type)
	}
	u, err := url.Parse(t.baseURL + path)
	if err != nil {
		return nil, err
	}
	q := u.Query()
	q.Set("apikey", t.apiKey)
	q.Set(param, ioc.Value)
	u.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, err
	}
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 6<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("threatbook HTTP %d: %s", resp.StatusCode, truncate(string(data), 240))
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, err
	}
	if code := numberValue(payload, "response_code"); code != 0 {
		msg, _ := payload["verbose_msg"].(string)
		return nil, fmt.Errorf("threatbook response_code %.0f: %s", code, msg)
	}
	item := threatbookItem(payload, ioc.Value)
	verdict, score, tags := parseThreatBookVerdict(ioc.Type, item)
	return &Verdict{IOC: ioc, Verdict: verdict, Score: score, Tags: tags, Provider: t.Name(), Raw: json.RawMessage(data), FetchedAt: time.Now().UTC()}, nil
}

func threatbookItem(payload map[string]any, value string) map[string]any {
	data := mapValue(payload, "data")
	if keyed, ok := data[value].(map[string]any); ok {
		return keyed
	}
	for _, collection := range []string{"ips", "domains"} {
		if m := mapValue(data, collection); len(m) > 0 {
			if keyed, ok := m[value].(map[string]any); ok {
				return keyed
			}
		}
		if m := mapValue(payload, collection); len(m) > 0 {
			if keyed, ok := m[value].(map[string]any); ok {
				return keyed
			}
		}
	}
	return data
}

func parseThreatBookVerdict(typ string, item map[string]any) (string, float64, []string) {
	tags := []string{}
	tags = append(tags, stringsFromAny(item["judgments"])...)
	tags = append(tags, stringsFromAny(item["malware_family"])...)
	tags = append(tags, stringsFromAny(item["malware_type"])...)
	if classes := mapValue(item, "tags_classes"); len(classes) > 0 {
		for key := range classes {
			tags = append(tags, key)
		}
	}
	if typ == "ip" {
		malicious, _ := item["is_malicious"].(bool)
		severity := threatbookLevel(stringValue(item, "severity"))
		confidence := threatbookLevel(stringValue(item, "confidence_level"))
		score := threatbookSeverityScore(severity)
		if confidence == "low" && score > 15 {
			score -= 15
		}
		if malicious {
			if severity == "high" || severity == "medium" || confidence == "high" {
				return "malicious", score, uniqueStrings(tags)
			}
			return "suspicious", score, uniqueStrings(tags)
		}
		if len(item) == 0 {
			return "unknown", 0, uniqueStrings(tags)
		}
		return "benign", score, uniqueStrings(tags)
	}
	level := threatbookLevel(stringValue(item, "threat_level"))
	if level == "" {
		if summary := mapValue(item, "summary"); len(summary) > 0 {
			level = threatbookLevel(stringValue(summary, "threat_level"))
			tags = append(tags, stringsFromAny(summary["malware_family"])...)
			tags = append(tags, stringsFromAny(summary["malware_type"])...)
		}
	}
	switch level {
	case "malicious":
		return "malicious", 90, uniqueStrings(tags)
	case "suspicious":
		return "suspicious", 55, uniqueStrings(tags)
	case "clean", "benign", "safe":
		return "benign", 5, uniqueStrings(tags)
	default:
		return "unknown", 0, uniqueStrings(tags)
	}
}

func threatbookLevel(value string) string {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "critical", "严重":
		return "critical"
	case "high", "高":
		return "high"
	case "medium", "中", "中等":
		return "medium"
	case "low", "低":
		return "low"
	case "info", "informational", "信息":
		return "info"
	case "malicious", "恶意":
		return "malicious"
	case "suspicious", "可疑":
		return "suspicious"
	case "clean", "benign", "safe", "良性", "安全":
		return "benign"
	default:
		return strings.ToLower(strings.TrimSpace(value))
	}
}

func threatbookSeverityScore(severity string) float64 {
	switch severity {
	case "critical":
		return 95
	case "high":
		return 90
	case "medium":
		return 70
	case "low":
		return 40
	case "info":
		return 10
	default:
		return 0
	}
}

func stringValue(root map[string]any, key string) string {
	s, _ := root[key].(string)
	return s
}
