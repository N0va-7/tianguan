package ingest

import (
	"net"
	"path/filepath"
	"testing"
	"time"

	"tianguan/internal/storage"
	"tianguan/internal/workflow"
)

func TestParseSyslogRFC3164(t *testing.T) {
	parsed := ParseSyslog([]byte("<13>Dec 13 10:01:02 fw1 sshd[42]: deny src 1.2.3.4\n"), "auto")
	if parsed["format"] != "rfc3164" || parsed["hostname"] != "fw1" || parsed["app_name"] != "sshd" {
		t.Fatalf("bad parse: %+v", parsed)
	}
	if parsed["message"] != "deny src 1.2.3.4" || parsed["severity"] != "low" {
		t.Fatalf("bad message/severity: %+v", parsed)
	}
}

func TestParseSyslogRFC5424AndRaw(t *testing.T) {
	parsed := ParseSyslog([]byte("<34>1 2026-12-13T10:01:02Z host app 99 ID47 [exampleSDID@32473 x=\"y\"] boom"), "auto")
	if parsed["format"] != "rfc5424" || parsed["message"] != "boom" || parsed["hostname"] != "host" {
		t.Fatalf("bad 5424 parse: %+v", parsed)
	}
	raw := ParseSyslog([]byte("plain device line"), "auto")
	if raw["format"] != "raw" || raw["message"] != "plain device line" {
		t.Fatalf("bad raw parse: %+v", raw)
	}
}

func TestSyslogManagerUDPDispatchesWorkflow(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := workflow.NewStore(db)
	engine := &workflow.Engine{}
	service := workflow.NewService(store, engine, nil)
	defer service.Close()
	manager := NewSyslogManager(service)
	defer manager.Close()
	wf := &workflow.Workflow{
		Name: "syslog-test", Start: "n",
		Nodes:    []workflow.Node{{ID: "n", Type: "starlark", Code: "outputs['message'] = inputs.get('message', '')"}},
		Triggers: []workflow.Trigger{{Type: "syslog", Listen: "127.0.0.1:0", Protocol: "udp"}},
	}
	manager.Reload(map[string]*workflow.Workflow{"syslog-test": wf})
	statuses := manager.Status()
	if len(statuses) != 1 || !statuses[0].Running || statuses[0].Actual == "" {
		t.Fatalf("listener not running: %+v", statuses)
	}
	addr, err := net.ResolveUDPAddr("udp", statuses[0].Actual)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialUDP("udp", nil, addr)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("<13>Dec 13 10:01:02 fw1 app: deny src 1.2.3.4\n"))
	_ = conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := store.ListRuns("syslog-test", 10, 0)
		if len(runs) == 1 && runs[0].Status == workflow.RunSuccess {
			if runs[0].Inputs["message"] != "deny src 1.2.3.4" {
				t.Fatalf("bad syslog inputs: %+v", runs[0].Inputs)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	runs, _ := store.ListRuns("syslog-test", 10, 0)
	t.Fatalf("workflow did not finish; runs=%+v status=%+v", runs, manager.Status())
}

func TestSyslogManagerTCPDispatchesWorkflow(t *testing.T) {
	db, err := storage.Open(filepath.Join(t.TempDir(), "test.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := workflow.NewStore(db)
	service := workflow.NewService(store, &workflow.Engine{}, nil)
	defer service.Close()
	manager := NewSyslogManager(service)
	defer manager.Close()
	wf := &workflow.Workflow{
		Name: "syslog-tcp-test", Start: "n",
		Nodes:    []workflow.Node{{ID: "n", Type: "starlark", Code: "outputs['message'] = inputs.get('message', '')"}},
		Triggers: []workflow.Trigger{{Type: "syslog", Listen: "127.0.0.1:0", Protocol: "tcp"}},
	}
	manager.Reload(map[string]*workflow.Workflow{"syslog-tcp-test": wf})
	statuses := manager.Status()
	if len(statuses) != 1 || !statuses[0].Running {
		t.Fatalf("tcp listener not running: %+v", statuses)
	}
	conn, err := net.Dial("tcp", statuses[0].Actual)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = conn.Write([]byte("<13>Dec 13 10:01:02 fw1 app: tcp deny src 2.2.2.2\n"))
	_ = conn.Close()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		runs, _ := store.ListRuns("syslog-tcp-test", 10, 0)
		if len(runs) == 1 && runs[0].Status == workflow.RunSuccess {
			if runs[0].Inputs["message"] != "tcp deny src 2.2.2.2" {
				t.Fatalf("bad tcp syslog inputs: %+v", runs[0].Inputs)
			}
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	runs, _ := store.ListRuns("syslog-tcp-test", 10, 0)
	t.Fatalf("tcp workflow did not finish; runs=%+v status=%+v", runs, manager.Status())
}
