package engine

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"awake/internal/domain"
	"awake/internal/store"
)

func TestManualOffClearsManualWhileAutomationContinues(t *testing.T) {
	now := time.Date(2026, time.November, 20, 23, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })

	if err := coordinator.SetRule(context.Background(), domain.Rule{ID: "agent", Kind: domain.RuleWorkProcess, Enabled: true, ProcessNames: []string{"agentd"}}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetAutomationOwner(context.Background(), domain.ProcessID{PID: 42, StartTime: "menu-app", BootID: "boot"}); err != nil {
		t.Fatal(err)
	}
	adapter.observation.Processes = []domain.Process{{Name: "agentd"}}
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "run-1", Source: domain.SourceCommand}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.ActivateManual(context.Background(), 0, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.Off(context.Background()); err != nil {
		t.Fatal(err)
	}
	result, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if !result.Effective || len(result.Requests) != 2 {
		t.Fatalf("post-Off result = %#v, want command lease and automation to remain effective", result)
	}
	if _, exists := adapter.running["owner:42"]; !exists {
		t.Fatal("manual Off unexpectedly stopped the active automation rule assertion")
	}
	if _, exists := adapter.running["shared"]; !exists {
		t.Fatal("manual Off stopped the explicit command assertion")
	}
	for _, req := range result.Requests {
		if req.Source == domain.SourceManual {
			t.Fatal("manual Off failed to clear the manual lease")
		}
	}
}

func TestEndSessionClearsManualAndAutomationWithoutStartingSnooze(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.ActivateManual(context.Background(), 0, nil); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "run", Source: domain.SourceCommand}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetAutomationOwner(context.Background(), domain.ProcessID{PID: 42, StartTime: "menu-app", BootID: "boot"}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.EndSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.AutomationOwner != nil || len(state.Leases) != 1 || state.Leases[0].Source != domain.SourceCommand || !state.SnoozeUntil.IsZero() {
		t.Fatalf("session end state = %#v, want only command lease and no new snooze", state)
	}
}

func TestBatteryGuardKeepsLeaseAndStopsItsAssertion(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	adapter.power = domain.PowerState{OnAC: true, BatteryPercent: 90}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "run-2", Source: domain.SourceCommand}); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	adapter.power = domain.PowerState{OnAC: false, BatteryPercent: 20}
	result, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}

	if result.Effective || !result.BatterySuppressed || len(result.Requests) != 1 {
		t.Fatalf("battery guard result = %#v, want preserved request with suppressed assertion", result)
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if len(state.Leases) != 1 || state.Leases[0].ID != "run-2" {
		t.Fatalf("battery guard removed lease: %#v", state.Leases)
	}
	if len(adapter.running) != 0 {
		t.Fatalf("battery guard left assertions running: %#v", adapter.running)
	}
}

func TestTickWithoutFreshBundleObservationPreservesLastAppObservation(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.SetAutomationOwner(context.Background(), domain.ProcessID{PID: 42, StartTime: "menu-app", BootID: "boot"}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetRule(context.Background(), domain.Rule{ID: "editor", Kind: domain.RuleAppOpen, Enabled: true, BundleID: "com.example.editor"}); err != nil {
		t.Fatal(err)
	}
	first, err := coordinator.Tick(context.Background(), domain.Observation{OpenBundleIDs: []string{"com.example.editor"}})
	if err != nil {
		t.Fatal(err)
	}
	if !first.Effective {
		t.Fatal("matching app observation did not activate the rule")
	}

	second, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !second.Effective || len(second.Requests) != 1 || second.Requests[0].ID != "rule:editor" {
		t.Fatalf("tick without bundle input lost the previous observation: %#v", second)
	}
}

func TestLidSettingRestoresCapturedValueAfterLastRequest(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	adapter.sleepDisabled = false
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.SetLidSupport(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "manual-1", Source: domain.SourceManual}); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !adapter.sleepDisabled {
		t.Fatal("lid support did not apply disablesleep while request was active")
	}
	if err := coordinator.Release(context.Background(), "manual-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if adapter.sleepDisabled {
		t.Fatal("lid support did not restore the original disablesleep=false value")
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.SleepDisabledBaseline != nil || state.SleepDisabledApplied != nil {
		t.Fatalf("recovery journal remains after successful restore: %#v", state)
	}
}

func TestLidSetupFailureFallsBackToIdleAssertion(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	adapter.setSleepErr = errors.New("sudoers rule is missing")
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.SetLidSupport(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "manual-1", Source: domain.SourceManual}); err != nil {
		t.Fatal(err)
	}

	result, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatalf("Tick returned error on optional lid failure: %v", err)
	}
	if !result.Effective {
		t.Fatal("assertion should remain effective with standard caffeinate")
	}
	if _, exists := adapter.running["shared"]; !exists {
		t.Fatal("failed optional lid setup stopped the user-space idle assertion")
	}
	state, err := stateStore.Read()
	if err != nil {
		t.Fatal(err)
	}
	if state.SleepDisabledBaseline != nil || state.SleepDisabledApplied != nil {
		t.Fatalf("failed lid setup left lingering baseline journal: %#v", state)
	}
}

func TestLidRecoveryPreservesExternalReturnToOriginalValue(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.SetLidSupport(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "manual-1", Source: domain.SourceManual}); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	adapter.sleepDisabled = false // Another actor changed Awake's applied value.
	if err := coordinator.Release(context.Background(), "manual-1"); err != nil {
		t.Fatal(err)
	}
	_, err = coordinator.Tick(context.Background())
	if err != nil {
		t.Fatalf("reconcile error = %v, want current original value accepted", err)
	}
	if adapter.sleepDisabled {
		t.Fatal("recovery overwrote another actor's change")
	}
}

func TestClamshellOnBatteryTimeoutPreservedAcrossTicks(t *testing.T) {
	startTime := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	currentTime := startTime
	adapter := newFakeAdapter(startTime)
	adapter.power = domain.PowerState{OnAC: false, BatteryPercent: 80, BatteryKnown: true}
	adapter.observation.LidClosed = true
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return currentTime })
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "run-task", Source: domain.SourceCommand}); err != nil {
		t.Fatal(err)
	}

	// First tick at t=0: should be effective, ClamshellBatteryActiveSince should be set
	res1, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !res1.Effective || res1.ClamshellTimedOut {
		t.Fatalf("first tick: expected effective, got %#v", res1)
	}

	// Advance time past 2 hours
	currentTime = startTime.Add(2*time.Hour + time.Minute)

	// Tick at 2h+1m: should time out
	res2, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res2.Effective || !res2.ClamshellTimedOut {
		t.Fatalf("tick at 2h1m: expected timed out, got %#v", res2)
	}

	// Next tick at 2h+2m: should STILL time out!
	currentTime = startTime.Add(2*time.Hour + 2*time.Minute)
	res3, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if res3.Effective || !res3.ClamshellTimedOut {
		t.Fatalf("tick at 2h2m: expected still timed out, got %#v", res3)
	}

	// Plug in AC power: should resume immediately
	adapter.power.OnAC = true
	res4, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !res4.Effective || res4.ClamshellTimedOut {
		t.Fatalf("plugging in AC: expected active and not timed out, got %#v", res4)
	}

	// Unplug AC and open lid: should remain active on battery when lid is open
	adapter.power.OnAC = false
	adapter.observation.LidClosed = false
	res5, err := coordinator.Tick(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !res5.Effective || res5.ClamshellTimedOut {
		t.Fatalf("opening lid on battery: expected active and not timed out, got %#v", res5)
	}
}

type fakeAdapter struct {
	now           time.Time
	power         domain.PowerState
	observation   domain.Observation
	running       map[string]domain.ProcessID
	nextPID       int
	sleepDisabled bool
	setSleepErr   error
}

func newFakeAdapter(now time.Time) *fakeAdapter {
	return &fakeAdapter{now: now, power: domain.PowerState{OnAC: true, BatteryPercent: 100}, running: make(map[string]domain.ProcessID), nextPID: 1000}
}

func (f *fakeAdapter) ReadPower(context.Context) (domain.PowerState, error) {
	return f.power, nil
}

func (f *fakeAdapter) Observe(context.Context) (domain.Observation, error) {
	return f.observation, nil
}

func (f *fakeAdapter) ProcessIdentity(_ context.Context, pid int) (domain.ProcessID, string, error) {
	for _, process := range f.running {
		if process.PID == pid {
			return process, "caffeinate", nil
		}
	}
	return domain.ProcessID{PID: pid, StartTime: "menu-app", BootID: "boot"}, "Awake", nil
}

func (f *fakeAdapter) ProcessAlive(id domain.ProcessID) bool {
	if id.PID == 0 {
		return false
	}
	for _, running := range f.running {
		if running == id {
			return true
		}
	}
	return id.PID == 42
}

func (f *fakeAdapter) StartAssertion(_ context.Context, requestID string, _ *domain.ProcessID) (domain.ProcessID, error) {
	f.nextPID++
	id := domain.ProcessID{PID: f.nextPID, StartTime: f.now.String(), BootID: "boot"}
	f.running[requestID] = id
	return id, nil
}

func (f *fakeAdapter) StopAssertion(id domain.ProcessID) error {
	for key, running := range f.running {
		if running == id {
			delete(f.running, key)
			return nil
		}
	}
	return nil
}

func (f *fakeAdapter) ReadSleepDisabled(context.Context) (bool, error) {
	return f.sleepDisabled, nil
}

func TestPerSessionLidSupportRestoresOnOffAndDisable(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })

	// Activate manual with per-session lid support while persistent LidSupportEnabled is false.
	if err := coordinator.ActivateManualWithLid(context.Background(), 0, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !adapter.sleepDisabled {
		t.Fatal("expected sleepDisabled=true while per-session lid support is active")
	}

	// Turning Awake off must restore sleepDisabled=false without modifying LidSupportEnabled.
	if err := coordinator.Off(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if adapter.sleepDisabled {
		t.Fatal("expected sleepDisabled=false after awake off")
	}

	// Re-activate with per-session lid support, then turn lid-support off explicitly.
	if err := coordinator.ActivateManualWithLid(context.Background(), 0, nil, true); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !adapter.sleepDisabled {
		t.Fatal("expected sleepDisabled=true on second per-session activation")
	}
	if err := coordinator.SetLidSupport(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background()); err != nil {
		t.Fatal(err)
	}
	if adapter.sleepDisabled {
		t.Fatal("expected SetLidSupport(false) to clear per-session lid support")
	}
}

func (f *fakeAdapter) SetSleepDisabled(_ context.Context, disabled bool) error {
	if f.setSleepErr != nil {
		return f.setSleepErr
	}
	f.sleepDisabled = disabled
	return nil
}

func TestCoordinatorConsolidatesAssertionsByOwnerPID(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	appOwner := domain.ProcessID{PID: 42, StartTime: "menu-app", BootID: "boot"}
	if err := coordinator.SetAutomationOwner(context.Background(), appOwner); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetRule(context.Background(), domain.Rule{ID: "app1", Kind: domain.RuleAppOpen, Enabled: true, BundleID: "com.example.one"}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetRule(context.Background(), domain.Rule{ID: "app2", Kind: domain.RuleAppOpen, Enabled: true, BundleID: "com.example.two"}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.ActivateManual(context.Background(), 0, &appOwner); err != nil {
		t.Fatal(err)
	}

	res, err := coordinator.Tick(context.Background(), domain.Observation{
		OpenBundleIDs: []string{"com.example.one", "com.example.two"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Effective || len(res.Requests) != 3 {
		t.Fatalf("expected 3 active requests, got %#v", res)
	}
	if len(adapter.running) != 1 {
		t.Fatalf("manual + 2 app rules with same owner PID should share 1 caffeinate assertion, got %#v", adapter.running)
	}
	initialAssertion := adapter.running["owner:42"]

	// Turning Manual Off while app rules remain active must keep the exact same caffeinate PID running.
	if err := coordinator.Off(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := coordinator.Tick(context.Background(), domain.Observation{
		OpenBundleIDs: []string{"com.example.one"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := adapter.running["owner:42"]; got != initialAssertion {
		t.Fatalf("expected existing assertion %+v to stay alive without churn, got %+v", initialAssertion, got)
	}
}

func TestThermalGuardPausesAndResumesAllSourcesAndRestoresLid(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := newFakeAdapter(now)
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	appOwner := domain.ProcessID{PID: 42, StartTime: "menu-app", BootID: "boot"}
	if err := coordinator.SetAutomationOwner(context.Background(), appOwner); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.SetLidSupport(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.AddLease(context.Background(), domain.Lease{ID: "run-1", Source: domain.SourceCommand}); err != nil {
		t.Fatal(err)
	}

	// Active before thermal throttling
	hot := false
	res, err := coordinator.Tick(context.Background(), domain.Observation{ThermalThrottled: &hot})
	if err != nil || !res.Effective || !adapter.sleepDisabled || len(adapter.running) != 1 {
		t.Fatalf("before heat: res=%#v sleepDisabled=%v running=%#v err=%v", res, adapter.sleepDisabled, adapter.running, err)
	}

	// Thermal throttled -> stops assertions & restores SleepDisabled without dropping lease
	hot = true
	resHot, err := coordinator.Tick(context.Background(), domain.Observation{ThermalThrottled: &hot})
	if err != nil || resHot.Effective || !resHot.ThermalSuppressed || len(resHot.Requests) != 1 {
		t.Fatalf("while hot: res=%#v err=%v", resHot, err)
	}
	if adapter.sleepDisabled || len(adapter.running) != 0 {
		t.Fatalf("thermal guard must restore sleepDisabled and stop assertions: sleepDisabled=%v running=%#v", adapter.sleepDisabled, adapter.running)
	}

	// Cooling down -> resumes assertions & re-applies SleepDisabled
	hot = false
	resCool, err := coordinator.Tick(context.Background(), domain.Observation{ThermalThrottled: &hot})
	if err != nil || !resCool.Effective || resCool.ThermalSuppressed || !adapter.sleepDisabled || len(adapter.running) != 1 {
		t.Fatalf("after cooling: res=%#v sleepDisabled=%v running=%#v err=%v", resCool, adapter.sleepDisabled, adapter.running, err)
	}

	// If app dies while thermally throttled, ThermalThrottled must auto-clear so CLI leases resume
	hot = true
	if _, err := coordinator.Tick(context.Background(), domain.Observation{ThermalThrottled: &hot}); err != nil {
		t.Fatal(err)
	}
	if err := coordinator.EndSession(context.Background()); err != nil {
		t.Fatal(err)
	}
	resAfterQuit, err := coordinator.Tick(context.Background())
	if err != nil || !resAfterQuit.Effective || resAfterQuit.ThermalSuppressed {
		t.Fatalf("after EndSession, command lease should no longer be thermally suppressed: %#v err=%v", resAfterQuit, err)
	}
}

type selectiveFakeAdapter struct {
	*fakeAdapter
	powerCalls   int
	processCalls int
	lidCalls     int
	batchCalls   int
}

func (s *selectiveFakeAdapter) ReadPower(ctx context.Context) (domain.PowerState, error) {
	s.powerCalls++
	return s.fakeAdapter.ReadPower(ctx)
}

func (s *selectiveFakeAdapter) ObserveProcesses(context.Context) ([]domain.Process, error) {
	s.processCalls++
	return s.fakeAdapter.observation.Processes, nil
}

func (s *selectiveFakeAdapter) ReadLidClosed(context.Context) (bool, error) {
	s.lidCalls++
	return s.fakeAdapter.observation.LidClosed, nil
}

func (s *selectiveFakeAdapter) ProcessesAlive(_ context.Context, ids []domain.ProcessID) map[domain.ProcessID]bool {
	s.batchCalls++
	out := make(map[domain.ProcessID]bool, len(ids))
	for _, id := range ids {
		out[id] = s.fakeAdapter.ProcessAlive(id)
	}
	return out
}

func TestSelectiveObserverSkipsRedundantOSCallsWhenIdleAndNativeProvided(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	adapter := &selectiveFakeAdapter{fakeAdapter: newFakeAdapter(now)}
	stateStore, err := store.Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	coordinator := New(stateStore, adapter, func() time.Time { return now })
	if err := coordinator.SetAutomationOwner(context.Background(), domain.ProcessID{PID: 42, StartTime: "menu-app", BootID: "boot"}); err != nil {
		t.Fatal(err)
	}

	power := domain.PowerState{OnAC: true, BatteryPercent: 95, BatteryKnown: true}
	_, err = coordinator.Tick(context.Background(), domain.Observation{
		Power:    &power,
		LidKnown: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if adapter.powerCalls != 0 || adapter.processCalls != 0 || adapter.lidCalls != 0 {
		t.Fatalf("expected 0 power/process/lid calls when native provided and no process rules, got power=%d proc=%d lid=%d",
			adapter.powerCalls, adapter.processCalls, adapter.lidCalls)
	}
	if adapter.batchCalls != 1 {
		t.Fatalf("expected 1 batched process alive check, got %d", adapter.batchCalls)
	}
}
