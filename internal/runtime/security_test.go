package runtime

import (
	"context"
	"path/filepath"
	"testing"

	"tianguan/internal/alert"
	"tianguan/internal/tool"
)

func TestSecurityToolsRegisteredAndAlertSearch(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	for _, name := range []string{"intel_lookup", "ioc_correlate", "alert_search", "alert_get", "alerts_write"} {
		if _, ok := services.Tools.Get(name); !ok {
			t.Fatalf("tool %s not registered", name)
		}
	}
	if _, err := services.Alerts.Write(context.Background(), []alert.Input{{Raw: "tool test 3.3.3.3", Severity: "info"}}); err != nil {
		t.Fatal(err)
	}
	toolImpl, _ := services.Tools.Get("alert_search")
	res, err := toolImpl.Execute(context.Background(), &tool.Context{WorkDir: services.Workdir}, map[string]any{"ioc": "3.3.3.3"})
	if err != nil || !res.Success {
		t.Fatalf("alert_search: %v %+v", err, res)
	}
	obj, _ := res.Obj.(map[string]any)
	if obj["total"] != float64(1) {
		t.Fatalf("unexpected alert_search object: %+v", res.Obj)
	}
	intelTool, _ := services.Tools.Get("intel_lookup")
	res, err = intelTool.Execute(context.Background(), &tool.Context{}, map[string]any{"type": "ip", "value": "3.3.3.3"})
	if err != nil || !res.Success {
		t.Fatalf("intel_lookup: %v %+v", err, res)
	}
}
