package server

import (
	"context"
	"encoding/json"
	"net"
	"net/url"
	"sync"
	"testing"
	"time"

	"tianguan/internal/alert"
	"tianguan/internal/client"
	"tianguan/internal/workflow"
)

func TestAlertAPIWriteListGetStatsAndCorrelate(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	var written alert.Alert
	if err := c.PostJSON(context.Background(), "/alert", map[string]any{
		"source": "manual", "severity": "high", "title": "manual bad ip", "raw": "manual alert src 9.9.9.9",
	}, &written); err != nil {
		t.Fatalf("create alert: %v", err)
	}
	if written.ID == "" || len(written.IOCs) != 1 {
		t.Fatalf("bad written alert: %+v", written)
	}
	var list struct {
		Items []alert.Alert `json:"items"`
		Total int           `json:"total"`
	}
	if err := c.GetJSON(context.Background(), "/alert?ioc=9.9.9.9&unhandled=1", &list); err != nil || list.Total != 1 {
		t.Fatalf("list alerts: %v %+v", err, list)
	}
	var got alert.Alert
	if err := c.GetJSON(context.Background(), "/alert/"+written.ID, &got); err != nil || got.Title != "manual bad ip" {
		t.Fatalf("get alert: %v %+v", err, got)
	}
	var stats alert.Stats
	if err := c.GetJSON(context.Background(), "/alert/stats", &stats); err != nil || stats.Total != 1 || stats.Unhandled != 1 {
		t.Fatalf("stats: %v %+v", err, stats)
	}
	var corr map[string]any
	if err := c.GetJSON(context.Background(), "/ioc/9.9.9.9/correlate", &corr); err != nil {
		t.Fatalf("correlate: %v", err)
	}
	alertsObj, _ := corr["alerts"].(map[string]any)
	if alertsObj["total"].(float64) != 1 {
		t.Fatalf("bad correlation: %+v", corr)
	}
}

func TestSyslogTriggerRunsBuiltinAlertTriage(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	var listeners struct {
		Items []struct {
			Listen    string   `json:"listen"`
			Actual    string   `json:"actual"`
			Running   bool     `json:"running"`
			Error     string   `json:"error"`
			Workflows []string `json:"workflows"`
		} `json:"items"`
	}
	if err := c.GetJSON(context.Background(), "/workflow/listeners", &listeners); err != nil {
		t.Fatalf("listeners: %v", err)
	}
	var target string
	for _, item := range listeners.Items {
		for _, id := range item.Workflows {
			if id == "alert-triage" {
				if !item.Running {
					t.Fatalf("alert-triage listener not running: %+v", item)
				}
				target = item.Actual
			}
		}
	}
	if target == "" {
		t.Fatalf("alert-triage listener absent: %+v", listeners)
	}
	addr, err := net.ResolveUDPAddr("udp", target)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("<13>Dec 13 10:01:02 fw1 sensor: deny src 5.6.7.8\n"))
	_ = conn.Close()

	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		var list struct {
			Items []alert.Alert `json:"items"`
			Total int           `json:"total"`
		}
		if err := c.GetJSON(context.Background(), "/alert?ioc=5.6.7.8", &list); err == nil && list.Total == 1 {
			item := list.Items[0]
			if item.Source != "syslog" || item.Verdict != "unknown" || item.Severity != "low" {
				t.Fatalf("unexpected alert: %+v", item)
			}
			var runs struct {
				Items []workflow.Execution `json:"items"`
			}
			if err := c.GetJSON(context.Background(), "/workflow/alert-triage/runs", &runs); err != nil || len(runs.Items) == 0 {
				t.Fatalf("workflow runs: %v %+v", err, runs)
			}
			if runs.Items[0].Trigger != "syslog" || runs.Items[0].Status != workflow.RunSuccess {
				t.Fatalf("unexpected run: %+v", runs.Items[0])
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	var runs struct {
		Items []workflow.Execution `json:"items"`
	}
	_ = c.GetJSON(context.Background(), "/workflow/alert-triage/runs", &runs)
	t.Fatalf("syslog alert did not appear; runs=%+v", runs.Items)
}

func TestWebhookRawInputExtractsIP(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	var trigger map[string]any
	if err := c.PostJSON(context.Background(), "/workflow/alert-triage/trigger", map[string]any{"raw": "deny src 5.6.7.9"}, &trigger); err != nil {
		t.Fatalf("trigger webhook: %v", err)
	}
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		var list struct {
			Items []alert.Alert `json:"items"`
			Total int           `json:"total"`
		}
		if err := c.GetJSON(context.Background(), "/alert?ioc=5.6.7.9", &list); err == nil && list.Total == 1 {
			if list.Items[0].Verdict != "unknown" {
				t.Fatalf("unexpected alert: %+v", list.Items[0])
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("webhook raw input did not produce an alert for extracted ip")
}

func TestSecurityEventsArePublished(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := c.ConnectEvents(ctx, []string{"alert", "intel"}, false)
	if err != nil {
		t.Fatalf("connect events: %v", err)
	}
	stream := client.NewSSEStream(resp)
	var mu sync.Mutex
	seen := map[string]int{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = stream.ReadLoop(ctx, func(eventType string, data []byte) {
			var env struct {
				Type string `json:"type"`
			}
			if json.Unmarshal(data, &env) == nil {
				mu.Lock()
				seen[env.Type]++
				mu.Unlock()
			}
		})
	}()
	if err := c.PostJSON(context.Background(), "/alert", map[string]any{"raw": "event test 4.4.4.4"}, &alert.Alert{}); err != nil {
		t.Fatalf("create alert: %v", err)
	}
	var lookup map[string]any
	if err := c.GetJSON(context.Background(), "/intel/ip/4.4.4.4", &lookup); err != nil {
		t.Fatalf("intel lookup: %v", err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		ok := seen["alert.new"] > 0 && seen["intel.lookup"] > 0
		mu.Unlock()
		if ok {
			cancel()
			<-done
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	<-done
	mu.Lock()
	defer mu.Unlock()
	t.Fatalf("missing security events: %+v", seen)
}

func TestIntelAPIAcceptsEscapedURLValue(t *testing.T) {
	fx := newServerFixture(t)
	c := bootstrapAPIClient(t, fx)
	// No providers are configured in the fixture; the API should still return a
	// successful unknown merged verdict and must preserve slash-containing URLs.
	u := "https://evil.example/path/to payload"
	path := "/intel/url/" + url.PathEscape(u)
	var out struct {
		IOC struct {
			Type  string `json:"type"`
			Value string `json:"value"`
		} `json:"ioc"`
		Merged struct {
			Verdict string `json:"verdict"`
		} `json:"merged"`
	}
	if err := c.GetJSON(context.Background(), path, &out); err != nil {
		t.Fatalf("intel lookup: %v", err)
	}
	if out.IOC.Value != u || out.Merged.Verdict != "unknown" {
		t.Fatalf("bad intel response: %+v", out)
	}
}
