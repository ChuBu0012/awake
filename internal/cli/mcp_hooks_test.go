package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"awake/internal/domain"
	"awake/internal/engine"
	"awake/internal/store"
)

func TestMCPStdioHoldStatusAndRelease(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	app := New(coordinator, adapter, &fakeCommandRunner{}, &bytes.Buffer{}, &bytes.Buffer{})
	app.now = func() time.Time { return now }

	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"awake_hold","arguments":{"id":"agent-1","ttl":"1h"}}}`,
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"awake_status","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"awake_release","arguments":{"id":"agent-1"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := app.serveMCP(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatalf("serveMCP failed: %v", err)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 5 {
		t.Fatalf("expected 5 JSON-RPC responses (notification ignored), got %d:\n%s", len(lines), out.String())
	}
	for i, line := range lines {
		var resp jsonRPCResponse
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Fatalf("line %d invalid JSON: %v", i, err)
		}
		if resp.Error != nil {
			t.Fatalf("line %d unexpected RPC error: %+v", i, resp.Error)
		}
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Leases) != 0 {
		t.Fatalf("expected agent-1 lease to be released, got %+v", state.Leases)
	}
}

func TestClaudeHooksInstallIdempotentBackupAndUninstall(t *testing.T) {
	dir := t.TempDir()
	settingsPath := filepath.Join(dir, "settings.json")
	initial := `{"theme":"dark","hooks":{"SessionStart":[{"hooks":[{"type":"command","command":"echo hi"}]}]}}`
	if err := os.WriteFile(settingsPath, []byte(initial), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWAKE_CLAUDE_SETTINGS_PATH", settingsPath)

	var out bytes.Buffer
	app := New(nil, nil, nil, &out, &bytes.Buffer{})

	// Install twice (idempotent)
	if err := app.Run(context.Background(), []string{"hooks", "install", "claude-code"}); err != nil {
		t.Fatalf("hooks install failed: %v", err)
	}
	if err := app.Run(context.Background(), []string{"hooks", "install", "claude-code"}); err != nil {
		t.Fatalf("second hooks install failed: %v", err)
	}

	// Backup exists
	if _, err := os.Stat(settingsPath + ".bak"); err != nil {
		t.Fatalf("expected .bak backup file: %v", err)
	}

	// Status reports installed
	out.Reset()
	if err := app.Run(context.Background(), []string{"hooks", "status", "claude-code"}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "installed") {
		t.Fatalf("expected installed status, got: %s", out.String())
	}

	// Uninstall removes Awake hooks while keeping user's "echo hi" and "theme"
	if err := app.Run(context.Background(), []string{"hooks", "uninstall", "claude-code"}); err != nil {
		t.Fatalf("hooks uninstall failed: %v", err)
	}
	finalBytes, err := os.ReadFile(settingsPath)
	if err != nil {
		t.Fatal(err)
	}
	text := string(finalBytes)
	if strings.Contains(text, claudeHookStartCmd) || strings.Contains(text, claudeHookEndCmd) {
		t.Fatalf("Awake hooks still present after uninstall: %s", text)
	}
	if !strings.Contains(text, "echo hi") || !strings.Contains(text, `"theme": "dark"`) {
		t.Fatalf("existing user settings were not preserved: %s", text)
	}
}
