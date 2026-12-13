package cli

import (
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"tianguan/internal/agent"
	"tianguan/internal/auth"
	"tianguan/internal/provider"
	runtime "tianguan/internal/runtime"
	"tianguan/internal/server"
)

type cliFakeProvider struct{}

func (cliFakeProvider) ID() string { return "fake" }
func (cliFakeProvider) Models(context.Context) ([]provider.ModelInfo, error) {
	return []provider.ModelInfo{{ID: "fake"}}, nil
}
func (cliFakeProvider) Chat(ctx context.Context, req *provider.ChatRequest) (*provider.ChatResponse, error) {
	return cliFakeProvider{}.ChatStream(ctx, req, nil)
}
func (cliFakeProvider) ChatStream(ctx context.Context, req *provider.ChatRequest, emit func(provider.StreamChunk)) (*provider.ChatResponse, error) {
	if emit != nil {
		emit(provider.StreamChunk{Type: "text_delta", Delta: "remote ok"})
	}
	return &provider.ChatResponse{
		Message:    provider.Message{Role: "assistant", Parts: []provider.Part{{Type: "text", Text: "remote ok"}}},
		StopReason: "end_turn",
		Usage:      provider.TokenUsage{InputTokens: 1, OutputTokens: 2},
	}, nil
}

func captureStdout(t *testing.T, fn func() error) (string, error) {
	t.Helper()
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	defer func() { os.Stdout = old }()
	runErr := fn()
	_ = w.Close()
	os.Stdout = old
	data, _ := io.ReadAll(r)
	return string(data), runErr
}

func TestRunRemoteExecTextAndStreamJSON(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TIANGUAN_HOME", home)
	services, err := runtime.OpenLocal(filepath.Join(home, "work"))
	if err != nil {
		t.Fatal(err)
	}
	defer services.Close()
	services.Runner.ProviderFor = func(def *agent.Definition, override *agent.ModelRef) (provider.Provider, string, error) {
		return cliFakeProvider{}, "fake", nil
	}
	token, _, err := auth.NewStore(services.DB).CreateAPIToken("cli-test")
	if err != nil {
		t.Fatal(err)
	}
	httpServer := httptest.NewServer(server.New(services).Handler())
	defer httpServer.Close()

	oldServer, oldToken, oldFormat := gf.server, gf.token, gf.outputFormat
	gf.server, gf.token = httpServer.URL, token
	defer func() { gf.server, gf.token, gf.outputFormat = oldServer, oldToken, oldFormat }()

	flags := execFlags{agent: "sentinel", permissionMode: "default", wait: true}
	cmd := &cobra.Command{}
	cmd.SetContext(t.Context())
	out, err := captureStdout(t, func() error {
		return runRemoteExec(cmd, []string{"say ok"}, flags)
	})
	if err != nil {
		t.Fatalf("remote exec text: %v", err)
	}
	if strings.TrimSpace(out) != "remote ok" {
		t.Fatalf("text output: %q", out)
	}

	gf.outputFormat = "stream-json"
	out, err = captureStdout(t, func() error {
		return runRemoteExec(cmd, []string{"say ok"}, flags)
	})
	if err != nil {
		t.Fatalf("remote exec stream: %v", err)
	}
	for _, want := range []string{`"type":"session.status"`, `"type":"session.delta"`, `"type":"session.part"`, `"type":"result"`, `"result":"remote ok"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("stream output missing %s:\n%s", want, out)
		}
	}
}
