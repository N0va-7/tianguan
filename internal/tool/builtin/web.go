package builtin

import (
	"context"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"tianguan/internal/tool"
)

var webClient = &http.Client{Timeout: 30 * time.Second}

type webfetchTool struct{}

func (webfetchTool) Info() tool.Info {
	return tool.Info{Name: "webfetch", Description: "Fetch a public web page and return readable text with HTML tags stripped.", Category: "web", Permission: "safe"}
}
func (webfetchTool) Schema() map[string]any {
	return schema(map[string]any{
		"url":       stringProp("http or https URL to fetch"),
		"max_bytes": intProp("maximum response bytes to read, default 51200"),
	}, []string{"url"})
}
func (webfetchTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	rawURL, err := stringArg(args, "url", true)
	if err != nil {
		return nil, err
	}
	maxBytes, err := intArg(args, "max_bytes", 51200)
	if err != nil {
		return nil, err
	}
	parsed, err := url.Parse(rawURL)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("url must be http or https")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("user-agent", "tianguan/0.1")
	resp, err := webClient.Do(req)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	defer resp.Body.Close()
	if maxBytes <= 0 {
		maxBytes = 51200
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(maxBytes)+1))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	truncated := len(data) > maxBytes
	if truncated {
		data = data[:maxBytes]
	}
	text := htmlToText(string(data))
	text = tool.Truncate(text, maxBytes)
	obj := map[string]any{"url": resp.Request.URL.String(), "status": resp.StatusCode, "content_type": resp.Header.Get("content-type"), "truncated": truncated}
	return tool.ObjectResult(text, obj), nil
}

type websearchTool struct{}

func (websearchTool) Info() tool.Info {
	return tool.Info{Name: "websearch", Description: "Search the public web through the configured fallback engine (DuckDuckGo HTML in M1).", Category: "web", Permission: "safe"}
}
func (websearchTool) Schema() map[string]any {
	return schema(map[string]any{
		"query": stringProp("search query"),
		"limit": intProp("maximum results, default 5, maximum 10"),
	}, []string{"query"})
}
func (websearchTool) Execute(ctx context.Context, tc *tool.Context, args map[string]any) (*tool.Result, error) {
	query, err := stringArg(args, "query", true)
	if err != nil {
		return nil, err
	}
	limit, err := intArg(args, "limit", 5)
	if err != nil {
		return nil, err
	}
	if limit <= 0 {
		limit = 5
	}
	if limit > 10 {
		limit = 10
	}
	endpoint := "https://html.duckduckgo.com/html/?q=" + url.QueryEscape(query)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("user-agent", "tianguan/0.1")
	resp, err := webClient.Do(req)
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 256<<10))
	if err != nil {
		return tool.ErrorResult(err), nil
	}
	results := parseDuckDuckGoResults(string(data), limit)
	if len(results) == 0 {
		return tool.ObjectResult("no results", map[string]any{"results": results, "engine": "duckduckgo"}), nil
	}
	lines := make([]string, 0, len(results))
	for i, r := range results {
		lines = append(lines, fmt.Sprintf("%d. %s\n   %s", i+1, r["title"], r["url"]))
	}
	return tool.ObjectResult(strings.Join(lines, "\n"), map[string]any{"results": results, "engine": "duckduckgo"}), nil
}

var (
	tagRE    = regexp.MustCompile(`(?s)<[^>]+>`)
	scriptRE = regexp.MustCompile(`(?is)<(script|style)[^>]*>.*?</(script|style)>`)
	spaceRE  = regexp.MustCompile(`[ \t\r\f\v]+`)
	duckRE   = regexp.MustCompile(`(?s)<a[^>]+class="[^"]*result__a[^"]*"[^>]+href="([^"]+)"[^>]*>(.*?)</a>`)
	duckUddg = regexp.MustCompile(`[?&]uddg=([^&]+)`)
	blockRE  = regexp.MustCompile(`(?i)</?(p|div|h[1-6]|li|br|tr|section|article|table)[^>]*>`)
)

func htmlToText(input string) string {
	input = scriptRE.ReplaceAllString(input, " ")
	input = blockRE.ReplaceAllString(input, "\n")
	input = tagRE.ReplaceAllString(input, " ")
	input = html.UnescapeString(input)
	lines := strings.Split(input, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(spaceRE.ReplaceAllString(line, " "))
		if line != "" {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

func parseDuckDuckGoResults(page string, limit int) []map[string]string {
	matches := duckRE.FindAllStringSubmatch(page, limit)
	out := make([]map[string]string, 0, len(matches))
	for _, m := range matches {
		link := html.UnescapeString(m[1])
		if mm := duckUddg.FindStringSubmatch(link); len(mm) == 2 {
			if decoded, err := url.QueryUnescape(mm[1]); err == nil {
				link = decoded
			}
		}
		title := htmlToText(m[2])
		if title != "" && link != "" {
			out = append(out, map[string]string{"title": title, "url": link})
		}
	}
	return out
}
