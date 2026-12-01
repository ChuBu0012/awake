package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"awake/internal/domain"
	"awake/internal/engine"
	"awake/internal/store"
)

func TestRunPassesArgumentsWithoutShellAndReleasesOnlyItsLease(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	runner := &fakeCommandRunner{exitCode: 0}
	var stdout, stderr bytes.Buffer
	app := New(coordinator, adapter, runner, &stdout, &stderr)

	command := []string{"printf", "hello; pmset -a disablesleep 1"}
	if err := app.Run(context.Background(), append([]string{"run"}, command...)); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(runner.args, command) {
		t.Fatalf("child arguments = %#v, want %#v without shell rewriting", runner.args, command)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Leases) != 0 {
		t.Fatalf("run lease remained after command returned: %#v", state.Leases)
	}
	if len(adapter.running) != 0 {
		t.Fatalf("run assertion remained after command returned: %#v", adapter.running)
	}
}

func TestRunRequiresCommand(t *testing.T) {
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: time.Now()}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	app := New(engine.New(stateStore, adapter, time.Now), adapter, &fakeCommandRunner{}, &bytes.Buffer{}, &bytes.Buffer{})
	if err := app.Run(context.Background(), []string{"run"}); err == nil {
		t.Fatal("run without a child command unexpectedly succeeded")
	}
}

func TestRecoverPreservesLiveAutomationOwner(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	owner := domain.ProcessID{PID: 42, StartTime: "current", BootID: "boot"}
	if err := coordinator.SetAutomationOwner(context.Background(), owner); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetRule(context.Background(), domain.Rule{ID: "editor", Kind: domain.RuleAppOpen, Enabled: true, BundleID: "com.example.editor"}); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background(), domain.Observation{OpenBundleIDs: []string{"com.example.editor"}}); err != nil {
		t.Fatal(err)
	}
	app := New(coordinator, adapter, &fakeCommandRunner{}, &bytes.Buffer{}, &bytes.Buffer{})
	if err := app.Run(context.Background(), []string{"recover"}); err != nil {
		t.Fatal(err)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.AutomationOwner == nil || state.AutomationOwner.PID != 42 {
		t.Fatalf("recover cleared the live automation owner: %#v", state.AutomationOwner)
	}
}

func TestSetupRunsExactInstalledHelperPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "setup-sudoers.sh")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWAKE_SETUP_SCRIPT", path)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: time.Now()}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	runner := &fakeCommandRunner{}
	app := New(engine.New(stateStore, adapter, time.Now), adapter, runner, &bytes.Buffer{}, &bytes.Buffer{})
	if err := app.Run(context.Background(), []string{"setup"}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(runner.args, []string{path}) {
		t.Fatalf("setup helper invocation = %#v, want exact path as one argv", runner.args)
	}
}

func TestStatusJSONUsesEmptyArraysForNoRequestsOrRules(t *testing.T) {
	data, err := json.Marshal(statusFrom(domain.State{}, domain.Evaluation{}))
	if err != nil {
		t.Fatal(err)
	}
	var result map[string]json.RawMessage
	if err := json.Unmarshal(data, &result); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"requests", "rules"} {
		var values []json.RawMessage
		if err := json.Unmarshal(result[key], &values); err != nil {
			t.Fatalf("%s must be a JSON array, got %s: %v", key, result[key], err)
		}
		if values == nil {
			t.Fatalf("%s must be [] rather than null", key)
		}
	}
}

type fakeAdapter struct {
	running       map[string]domain.ProcessID
	now           time.Time
	nextPID       int
	sleepDisabled bool
}

func (f *fakeAdapter) ReadPower(context.Context) (domain.PowerState, error) {
	return domain.PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true}, nil
}

func (f *fakeAdapter) Observe(context.Context) (domain.Observation, error) {
	return domain.Observation{}, nil
}

func (f *fakeAdapter) ProcessIdentity(_ context.Context, pid int) (domain.ProcessID, string, error) {
	return domain.ProcessID{PID: pid, StartTime: "current", BootID: "boot"}, "awake", nil
}

func (f *fakeAdapter) ProcessAlive(id domain.ProcessID) bool {
	if id.StartTime == "current" && id.BootID == "boot" {
		return true
	}
	for _, process := range f.running {
		if process == id {
			return true
		}
	}
	return false
}

func (f *fakeAdapter) StartAssertion(_ context.Context, requestID string, _ *domain.ProcessID) (domain.ProcessID, error) {
	f.nextPID++
	id := domain.ProcessID{PID: 1000 + f.nextPID, StartTime: f.now.String(), BootID: "boot"}
	f.running[requestID] = id
	return id, nil
}

func (f *fakeAdapter) StopAssertion(id domain.ProcessID) error {
	for key, process := range f.running {
		if process == id {
			delete(f.running, key)
		}
	}
	return nil
}

func (f *fakeAdapter) ReadSleepDisabled(context.Context) (bool, error) {
	return f.sleepDisabled, nil
}

func (f *fakeAdapter) SetSleepDisabled(_ context.Context, disabled bool) error {
	f.sleepDisabled = disabled
	return nil
}

type fakeCommandRunner struct {
	args     []string
	exitCode int
}

func (f *fakeCommandRunner) Run(_ context.Context, args []string) (int, error) {
	f.args = append([]string(nil), args...)
	return f.exitCode, nil
}

func TestValidProcessName(t *testing.T) {
	valid := []string{
		"node",
		"swift-frontend",
		"Code Helper",
		"Code Helper (Renderer)",
		"Code Helper (Plugin)",
		"Google Chrome Helper",
		"cursor_daemon+v1",
		"my-proc.bin",
	}
	for _, name := range valid {
		if !validProcessName(name) {
			t.Errorf("validProcessName(%q) = false, want true", name)
		}
	}

	invalid := []string{
		"",
		"   ",
		" Code Helper",
		"Code Helper ",
		"/bin/sh",
		"../proc",
		".",
		"..",
		"proc\nname",
		"rm -rf *",
		"foo;bar",
		"foo|bar",
		"foo`bar`",
		"foo$bar",
	}
	for _, name := range invalid {
		if validProcessName(name) {
			t.Errorf("validProcessName(%q) = true, want false", name)
		}
	}
}

func TestRuleProcessAllowsProcessNameWithSpaces(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	runner := &fakeCommandRunner{exitCode: 0}
	app := New(coordinator, adapter, runner, &bytes.Buffer{}, &bytes.Buffer{})

	err = app.Run(context.Background(), []string{"rule", "process", "proc-1", "Visual Studio Code", "Code Helper"})
	if err != nil {
		t.Fatalf("rule process with spaces failed: %v", err)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Rules) != 1 {
		t.Fatalf("expected 1 rule, got %d", len(state.Rules))
	}
	rule := state.Rules[0]
	if rule.Name != "Visual Studio Code" || len(rule.ProcessNames) != 1 || rule.ProcessNames[0] != "Code Helper" {
		t.Fatalf("unexpected rule contents: %+v", rule)
	}
}

func TestParseWeekdaysAndClockTime(t *testing.T) {
	// Standard with spaces after comma
	days, err := parseWeekdays("mon, tue, wed, thu, fri")
	if err != nil {
		t.Fatalf("expected valid weekdays with spaces, got error: %v", err)
	}
	if len(days) != 5 || days[0] != time.Monday || days[4] != time.Friday {
		t.Fatalf("unexpected weekdays parsed: %v", days)
	}

	// Without spaces
	days, err = parseWeekdays("sat,sun")
	if err != nil {
		t.Fatalf("expected valid weekdays without spaces, got error: %v", err)
	}
	if len(days) != 2 || days[0] != time.Saturday || days[1] != time.Sunday {
		t.Fatalf("unexpected weekdays parsed: %v", days)
	}

	// Duplicate check
	if _, err := parseWeekdays("mon,tue,mon"); err == nil {
		t.Fatal("expected error for duplicate weekday, got nil")
	}

	// Invalid check
	if _, err := parseWeekdays("mon,funday"); err == nil {
		t.Fatal("expected error for invalid weekday, got nil")
	}

	// Clock time with spaces
	mins, err := parseClockTime(" 22:30 ")
	if err != nil {
		t.Fatalf("expected valid clock time, got error: %v", err)
	}
	if mins != 22*60+30 {
		t.Fatalf("expected 1350 minutes, got %d", mins)
	}

	// Invalid clock time
	if _, err := parseClockTime("25:00"); err == nil {
		t.Fatal("expected error for invalid clock time, got nil")
	}
}

func TestRuleProcessWithBundleIDAndStatusActiveAppOpen(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	runner := &fakeCommandRunner{exitCode: 0}
	app := New(coordinator, adapter, runner, &bytes.Buffer{}, &bytes.Buffer{})

	err = app.Run(context.Background(), []string{"rule", "process", "proc-1", "VS Code", "Code Helper", "com.microsoft.VSCode"})
	if err != nil {
		t.Fatalf("rule process with bundle_id failed: %v", err)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Rules) != 1 || state.Rules[0].BundleID != "com.microsoft.VSCode" {
		t.Fatalf("unexpected rule: %+v", state.Rules)
	}

	state.LastObservedBundleIDs = []string{"com.microsoft.VSCode"}
	evaluation := domain.Evaluation{
		Effective: true,
		Requests:  []domain.Lease{{ID: "rule:proc-1"}},
	}
	status := statusFrom(state, evaluation)
	if len(status.Rules) != 1 {
		t.Fatalf("expected 1 rule in status, got %d", len(status.Rules))
	}
	if !status.Rules[0].Active {
		t.Error("expected rule.Active = true")
	}
	if !status.Rules[0].AppOpen {
		t.Error("expected rule.AppOpen = true")
	}
}

func TestHoldAndReleaseLease(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	currentTime := now
	coordinator := engine.New(stateStore, adapter, func() time.Time { return currentTime })
	runner := &fakeCommandRunner{exitCode: 0}
	outBuf := &bytes.Buffer{}
	app := New(coordinator, adapter, runner, outBuf, &bytes.Buffer{})
	app.now = func() time.Time { return currentTime }

	// Test 1: awake hold claude-session --ttl 15m
	if err := app.Run(context.Background(), []string{"hold", "claude-session", "--ttl", "15m"}); err != nil {
		t.Fatalf("awake hold failed: %v", err)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Leases) != 1 || state.Leases[0].ID != "hold:claude-session" {
		t.Fatalf("expected lease hold:claude-session, got %#v", state.Leases)
	}
	if state.Leases[0].ExpiresAt != now.Add(15*time.Minute) {
		t.Fatalf("expected expires_at %v, got %v", now.Add(15*time.Minute), state.Leases[0].ExpiresAt)
	}

	// Test 2: awake release claude-session
	if err := app.Run(context.Background(), []string{"release", "claude-session"}); err != nil {
		t.Fatalf("awake release failed: %v", err)
	}
	stateAfterRelease, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(stateAfterRelease.Leases) != 0 {
		t.Fatalf("expected 0 leases after release, got %#v", stateAfterRelease.Leases)
	}

	// Test 3: TTL expiry without explicit release
	if err := app.Run(context.Background(), []string{"hold", "expiring-task", "--ttl", "10m"}); err != nil {
		t.Fatalf("awake hold failed: %v", err)
	}
	// Fast forward time past 10m TTL
	currentTime = now.Add(11 * time.Minute)
	if err := app.Run(context.Background(), []string{"status"}); err != nil {
		t.Fatalf("awake status failed: %v", err)
	}
	stateAfterExpiry, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(stateAfterExpiry.Leases) != 0 {
		t.Fatalf("expected lease to be pruned after TTL expired, got: %#v", stateAfterExpiry.Leases)
	}
}

func TestHoldAndReleaseValidation(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	runner := &fakeCommandRunner{exitCode: 0}
	app := New(coordinator, adapter, runner, &bytes.Buffer{}, &bytes.Buffer{})

	// Empty hold
	if err := app.Run(context.Background(), []string{"hold"}); err == nil {
		t.Error("expected error for empty hold args")
	}

	// Invalid ttl
	if err := app.Run(context.Background(), []string{"hold", "task", "--ttl"}); err == nil {
		t.Error("expected error for hold missing ttl value")
	}
	if err := app.Run(context.Background(), []string{"hold", "task", "--ttl", "0"}); err == nil {
		t.Error("expected error for hold zero ttl")
	}

	// Empty release
	if err := app.Run(context.Background(), []string{"release"}); err == nil {
		t.Error("expected error for empty release args")
	}
}

func TestStatusClamshellTimedOut(t *testing.T) {
	evaluation := domain.Evaluation{
		Effective:         false,
		ClamshellTimedOut: true,
		Requests:          []domain.Lease{{ID: "manual", Source: domain.SourceManual, Reason: "Manual On"}},
	}
	status := statusFrom(domain.State{BatteryGuardEnabled: true}, evaluation)
	if !status.ClamshellTimedOut {
		t.Errorf("expected ClamshellTimedOut to be true")
	}

	var buf bytes.Buffer
	app := New(nil, nil, nil, &buf, &bytes.Buffer{})
	app.printStatus(status)
	if !strings.Contains(buf.String(), "Backpack Clamshell 2-hour timeout") {
		t.Errorf("expected printStatus to mention Backpack Clamshell timeout, got: %s", buf.String())
	}
}

func TestVerifyCommand(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	var outBuf bytes.Buffer
	app := New(coordinator, adapter, &fakeCommandRunner{}, &outBuf, &bytes.Buffer{})

	if err := app.Run(context.Background(), []string{"verify"}); err != nil {
		t.Fatalf("awake verify failed: %v", err)
	}
	output := outBuf.String()
	if !strings.Contains(output, "Awake System Sleep Verification:") {
		t.Errorf("verify output missing header: %s", output)
	}
}

func TestOnWithLidSessionFlagAndStatusJSON(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &fakeAdapter{running: make(map[string]domain.ProcessID), now: now}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := engine.New(stateStore, adapter, func() time.Time { return now })
	var outBuf bytes.Buffer
	app := New(coordinator, adapter, &fakeCommandRunner{}, &outBuf, &bytes.Buffer{})

	if err := app.Run(context.Background(), []string{"on", "1h", "--lid-session"}); err != nil {
		t.Fatalf("awake on --lid-session failed: %v", err)
	}

	outBuf.Reset()
	if err := app.Run(context.Background(), []string{"status", "--json"}); err != nil {
		t.Fatalf("awake status --json failed: %v", err)
	}
	var st Status
	if err := json.Unmarshal(outBuf.Bytes(), &st); err != nil {
		t.Fatalf("decode status json: %v", err)
	}
	if !st.Active || !st.LidSessionActive || st.LidSupport {
		t.Fatalf("unexpected status after --lid-session: %+v", st)
	}

	if err := app.Run(context.Background(), []string{"off"}); err != nil {
		t.Fatalf("awake off failed: %v", err)
	}
	outBuf.Reset()
	if err := app.Run(context.Background(), []string{"status", "--json"}); err != nil {
		t.Fatalf("awake status --json after off failed: %v", err)
	}
	var stOff Status
	if err := json.Unmarshal(outBuf.Bytes(), &stOff); err != nil {
		t.Fatalf("decode status json after off: %v", err)
	}
	if stOff.Active || stOff.LidSessionActive {
		t.Fatalf("expected inactive and lid_session_active=false after off: %+v", stOff)
	}
}
