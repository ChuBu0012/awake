package domain

import (
	"testing"
	"time"
)

func TestSnoozeSuppressesAutomationButPreservesCommandRequest(t *testing.T) {
	location := time.FixedZone("UTC+7", 7*60*60)
	now := time.Date(2026, time.November, 20, 23, 0, 0, 0, location) // Friday
	state := State{
		SnoozeUntil: now.Add(30 * time.Minute),
		Leases:      []Lease{{ID: "run-1", Source: SourceCommand, ExpiresAt: now.Add(time.Hour)}},
		Rules: []Rule{
			{ID: "agent", Kind: RuleWorkProcess, Enabled: true, ProcessNames: []string{"agentd"}},
			{ID: "overnight", Kind: RuleSchedule, Enabled: true, Weekdays: []time.Weekday{time.Friday}, StartMinute: 22 * 60, EndMinute: 2 * 60},
		},
	}
	input := EvaluationInput{Now: now, Power: PowerState{OnAC: true, BatteryPercent: 100}, Processes: []Process{{Name: "agentd"}}}

	result := Evaluate(state, input)

	if !result.Effective {
		t.Fatal("awake should remain effective for the explicit command request")
	}
	if len(result.Requests) != 1 || result.Requests[0].ID != "run-1" {
		t.Fatalf("requests during snooze = %#v, want only command lease run-1", result.Requests)
	}
}

func TestBatteryGuardSuppressesAssertionWithoutDiscardingLease(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{BatteryGuardEnabled: true, Leases: []Lease{{ID: "run-1", Source: SourceCommand}}}
	input := EvaluationInput{Now: now, Power: PowerState{OnAC: false, BatteryPercent: 20}}

	result := Evaluate(state, input)

	if result.Effective || !result.BatterySuppressed {
		t.Fatalf("battery guard result = %#v, want suppressed and ineffective", result)
	}
	if len(result.Requests) != 1 || result.Requests[0].ID != "run-1" {
		t.Fatalf("guard discarded lease: requests = %#v", result.Requests)
	}
}

func TestBatteryGuardFailsSafeWhenChargeCannotBeRead(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{BatteryGuardEnabled: true, Leases: []Lease{{ID: "manual", Source: SourceManual}}}
	input := EvaluationInput{Now: now, Power: PowerState{OnAC: false, BatteryKnown: false}}

	result := Evaluate(state, input)

	if !result.BatterySuppressed || result.Effective || len(result.Requests) != 1 {
		t.Fatalf("unknown battery result = %#v, want safely suppressed with request preserved", result)
	}
}

func TestOvernightScheduleUsesSelectedStartDay(t *testing.T) {
	location := time.FixedZone("UTC+7", 7*60*60)
	rule := Rule{ID: "weekday", Kind: RuleSchedule, Enabled: true, Weekdays: []time.Weekday{time.Friday}, StartMinute: 22 * 60, EndMinute: 2 * 60}

	fridayLate := time.Date(2026, time.November, 20, 23, 0, 0, 0, location)
	saturdayEarly := time.Date(2026, time.November, 21, 1, 30, 0, 0, location)
	saturdayLate := time.Date(2026, time.November, 21, 2, 0, 0, 0, location)

	if !ScheduleActive(rule, fridayLate) {
		t.Fatal("Friday start day should be active after 22:00")
	}
	if !ScheduleActive(rule, saturdayEarly) {
		t.Fatal("Friday schedule should continue into Saturday before 02:00")
	}
	if ScheduleActive(rule, saturdayLate) {
		t.Fatal("schedule should be inactive at its exclusive 02:00 end")
	}
}

func TestScheduleMovesNonexistentDSTStartToNextValidLocalTime(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	rule := Rule{ID: "spring", Kind: RuleSchedule, Enabled: true, Weekdays: []time.Weekday{time.Sunday}, StartMinute: 2*60 + 30, EndMinute: 3*60 + 30}
	at := time.Date(2026, time.March, 8, 3, 0, 0, 0, location)
	if !ScheduleActive(rule, at) {
		t.Fatal("nonexistent 02:30 start should move to the next valid local time, 03:00")
	}
	if ScheduleActive(rule, time.Date(2026, time.March, 8, 3, 30, 0, 0, location)) {
		t.Fatal("schedule should end at 03:30 local time")
	}
}

func TestRepeatedDSTBoundariesFormOneContinuousInterval(t *testing.T) {
	location, err := time.LoadLocation("America/New_York")
	if err != nil {
		t.Fatal(err)
	}
	rule := Rule{ID: "fall", Kind: RuleSchedule, Enabled: true, Weekdays: []time.Weekday{time.Sunday}, StartMinute: 90, EndMinute: 105}
	firstOccurrence := time.Date(2026, time.November, 1, 5, 50, 0, 0, time.UTC).In(location)  // 01:50 EDT
	secondOccurrence := time.Date(2026, time.November, 1, 6, 40, 0, 0, time.UTC).In(location) // 01:40 EST
	secondEnd := time.Date(2026, time.November, 1, 6, 45, 0, 0, time.UTC).In(location)        // 01:45 EST
	if !ScheduleActive(rule, firstOccurrence) || !ScheduleActive(rule, secondOccurrence) {
		t.Fatal("the repeated 01:30–01:45 interval should remain one active lease across both occurrences")
	}
	if ScheduleActive(rule, secondEnd) {
		t.Fatal("the repeated interval should end after the second 01:45 boundary")
	}
}

func TestActivityWatchModesMatchTheirIntendedIdentity(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{Rules: []Rule{
		{ID: "app", Kind: RuleAppOpen, Enabled: true, BundleID: "com.example.editor"},
		{ID: "work", Kind: RuleWorkProcess, Enabled: true, ProcessNames: []string{"agentd"}},
	}}
	input := EvaluationInput{
		Now:           now,
		Power:         PowerState{OnAC: true, BatteryPercent: 100},
		OpenBundleIDs: []string{"com.example.editor"},
		Processes:     []Process{{Name: "agentd"}, {Name: "node"}},
	}

	result := Evaluate(state, input)

	if len(result.Requests) != 2 {
		t.Fatalf("matched requests = %#v, want app and exact work process", result.Requests)
	}
}

func TestActivityRequestStopsImmediatelyWhenProcessDisappears(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{
		Rules:            []Rule{{ID: "agent", Kind: RuleWorkProcess, Enabled: true, ProcessNames: []string{"agentd"}}},
		ActivityLastSeen: map[string]time.Time{"agent": now.Add(-5 * time.Second)},
	}
	input := EvaluationInput{Now: now, Power: PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true}}
	if got := Evaluate(state, input); got.Effective || len(got.Requests) != 0 {
		t.Fatalf("request without running process = %#v, want immediately inactive", got)
	}
}

func TestClamshellOnBatteryCapsSleepToTwoHours(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{
		Leases:                      []Lease{{ID: "manual", Source: SourceManual}},
		ClamshellBatteryActiveSince: now.Add(-2*time.Hour - 5*time.Minute),
	}
	input := EvaluationInput{
		Now:       now,
		Power:     PowerState{OnAC: false, BatteryPercent: 80, BatteryKnown: true},
		LidClosed: true,
	}

	result := Evaluate(state, input)
	if result.Effective || !result.ClamshellTimedOut {
		t.Fatalf("clamshell on battery after >2h should time out, got = %#v", result)
	}

	// While under 2 hours, it should remain effective
	state.ClamshellBatteryActiveSince = now.Add(-1 * time.Hour)
	resultWithin2h := Evaluate(state, input)
	if !resultWithin2h.Effective || resultWithin2h.ClamshellTimedOut {
		t.Fatalf("clamshell on battery under 2h should be effective, got = %#v", resultWithin2h)
	}
}

func TestSmartActivityDebouncesLowCPUProcess(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	rule := Rule{
		ID:           "cursor-agent",
		Kind:         RuleWorkProcess,
		Enabled:      true,
		ProcessNames: []string{"Cursor Helper"},
		SmartActive:  true,
	}

	// Case 1: Process running with CPU > 5% -> Asserted active
	state := State{
		Rules: []Rule{rule},
	}
	inputActive := EvaluationInput{
		Now:       now,
		Power:     PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		Processes: []Process{{Name: "Cursor Helper", CPUPercent: 15.2}},
	}
	RecordActivityMatches(&state, inputActive)
	resActive := Evaluate(state, inputActive)
	if !resActive.Effective || len(resActive.Requests) != 1 {
		t.Fatalf("smart activity with CPU > 5%% should be active, got %#v", resActive)
	}

	// Case 2: Process CPU drops to 0.2% (waiting for network) within 30s -> Still active due to debounce
	inputLowCPU := EvaluationInput{
		Now:       now.Add(30 * time.Second),
		Power:     PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		Processes: []Process{{Name: "Cursor Helper", CPUPercent: 0.2}},
	}
	resDebounce := Evaluate(state, inputLowCPU)
	if !resDebounce.Effective || len(resDebounce.Requests) != 1 {
		t.Fatalf("smart activity within 60s debounce window should remain active, got %#v", resDebounce)
	}

	// Case 3: Process CPU remains < 5% after 65s sustained idle -> Inactive / released
	inputSustainedIdle := EvaluationInput{
		Now:       now.Add(65 * time.Second),
		Power:     PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		Processes: []Process{{Name: "Cursor Helper", CPUPercent: 0.1}},
	}
	resIdle := Evaluate(state, inputSustainedIdle)
	if resIdle.Effective || len(resIdle.Requests) != 0 {
		t.Fatalf("smart activity after 65s sustained idle should be released, got %#v", resIdle)
	}
}

func TestSmartActivityReleasesIdleProcessReportedAtZeroCPU(t *testing.T) {
	start := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	rule := Rule{
		ID:           "idle-agent",
		Kind:         RuleWorkProcess,
		Enabled:      true,
		ProcessNames: []string{"agentd"},
		SmartActive:  true,
	}
	state := State{Rules: []Rule{rule}}
	power := PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true}

	// Process was busy once, then reports exactly 0.0% CPU on every later tick.
	busy := EvaluationInput{Now: start, Power: power, Processes: []Process{{Name: "agentd", CPUPercent: 12}}}
	RecordActivityMatches(&state, busy)
	for i := 1; i <= 10; i++ {
		idle := EvaluationInput{Now: start.Add(time.Duration(i*10) * time.Second), Power: power, Processes: []Process{{Name: "agentd", CPUPercent: 0}}}
		RecordActivityMatches(&state, idle)
	}

	after := EvaluationInput{Now: start.Add(2 * time.Minute), Power: power, Processes: []Process{{Name: "agentd", CPUPercent: 0}}}
	if res := Evaluate(state, after); res.Effective || len(res.Requests) != 0 {
		t.Fatalf("idle process at 0%% CPU must release after the 60s debounce, got %#v", res)
	}
}

func TestSmartActivityAggregatesCPUAcrossMultipleProcessesWithSameName(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	rule := Rule{
		ID:           "vscode-helper",
		Kind:         RuleWorkProcess,
		Enabled:      true,
		ProcessNames: []string{"Code Helper"},
		SmartActive:  true,
	}
	state := State{Rules: []Rule{rule}}
	input := EvaluationInput{
		Now:   now,
		Power: PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		// First matching helper is idle (0.1%), but sibling helpers total 5.6% >= 5.0%.
		Processes: []Process{
			{Name: "Code Helper", CPUPercent: 0.1},
			{Name: "Code Helper", CPUPercent: 3.0},
			{Name: "Code Helper", CPUPercent: 2.5},
		},
	}

	RecordActivityMatches(&state, input)
	if _, ok := state.ActivityLastSeen[rule.ID]; !ok {
		t.Fatal("expected RecordActivityMatches to record timestamp when aggregate CPU >= 5%")
	}
	res := Evaluate(state, input)
	if !res.Effective || len(res.Requests) != 1 {
		t.Fatalf("aggregate CPU across sibling processes should keep Awake active, got %#v", res)
	}
}

func TestThermalGuardSuppressesAllSourcesWithoutDiscardingRequests(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{
		Leases: []Lease{
			{ID: "manual", Source: SourceManual},
			{ID: "run-1", Source: SourceCommand},
		},
		Rules: []Rule{
			{ID: "editor", Kind: RuleAppOpen, Enabled: true, BundleID: "com.example.editor"},
		},
	}
	hotInput := EvaluationInput{
		Now:              now,
		Power:            PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		ThermalThrottled: true,
		OpenBundleIDs:    []string{"com.example.editor"},
	}

	hot := Evaluate(state, hotInput)
	if hot.Effective || !hot.ThermalSuppressed {
		t.Fatalf("thermal guard should suppress sleep prevention, got %#v", hot)
	}
	if len(hot.Requests) != 3 {
		t.Fatalf("thermal guard must preserve all 3 requests for resumption, got %#v", hot.Requests)
	}

	coolInput := hotInput
	coolInput.ThermalThrottled = false
	cool := Evaluate(state, coolInput)
	if !cool.Effective || cool.ThermalSuppressed || len(cool.Requests) != 3 {
		t.Fatalf("cooling down should resume all requests, got %#v", cool)
	}
}

func TestConfigurableBatteryGuardThreshold(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{
		BatteryGuardEnabled:   true,
		BatteryGuardThreshold: 35,
		Leases:                []Lease{{ID: "manual", Source: SourceManual}},
	}

	atThreshold := Evaluate(state, EvaluationInput{Now: now, Power: PowerState{OnAC: false, BatteryPercent: 35, BatteryKnown: true}})
	if atThreshold.Effective || !atThreshold.BatterySuppressed {
		t.Fatalf("at custom 35%% threshold should suppress, got %#v", atThreshold)
	}

	aboveThreshold := Evaluate(state, EvaluationInput{Now: now, Power: PowerState{OnAC: false, BatteryPercent: 36, BatteryKnown: true}})
	if !aboveThreshold.Effective || aboveThreshold.BatterySuppressed {
		t.Fatalf("above custom 35%% threshold should remain effective, got %#v", aboveThreshold)
	}
}

func TestConfigurableClamshellTimeoutAndUnlimited(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	input := EvaluationInput{
		Now:       now,
		Power:     PowerState{OnAC: false, BatteryPercent: 80, BatteryKnown: true},
		LidClosed: true,
	}

	oneHour := 60
	stateCustom := State{
		Leases:                      []Lease{{ID: "manual", Source: SourceManual}},
		ClamshellTimeoutMinutes:     &oneHour,
		ClamshellBatteryActiveSince: now.Add(-61 * time.Minute),
	}
	resCustom := Evaluate(stateCustom, input)
	if resCustom.Effective || !resCustom.ClamshellTimedOut {
		t.Fatalf("custom 60m clamshell timeout should trigger at 61m, got %#v", resCustom)
	}

	unlimited := 0
	stateUnlimited := State{
		Leases:                      []Lease{{ID: "manual", Source: SourceManual}},
		ClamshellTimeoutMinutes:     &unlimited,
		ClamshellBatteryActiveSince: now.Add(-10 * time.Hour),
	}
	resUnlimited := Evaluate(stateUnlimited, input)
	if !resUnlimited.Effective || resUnlimited.ClamshellTimedOut {
		t.Fatalf("unlimited clamshell timeout (0) should never time out, got %#v", resUnlimited)
	}
}

func TestSmartActivityMatchesAppBundlePathPrefixAcrossHelpers(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	rule := Rule{
		ID:          "vscode-smart",
		Kind:        RuleWorkProcess,
		Enabled:     true,
		BundleID:    "com.microsoft.VSCode",
		AppPath:     "/Applications/Visual Studio Code.app",
		SmartActive: true,
	}
	state := State{Rules: []Rule{rule}}
	input := EvaluationInput{
		Now:   now,
		Power: PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		Processes: []Process{
			{Name: "Electron", Path: "/Applications/Visual Studio Code.app/Contents/MacOS/Electron", CPUPercent: 1.5},
			{Name: "Code Helper (Plugin)", Path: "/Applications/Visual Studio Code.app/Contents/Frameworks/Code Helper (Plugin).app/Contents/MacOS/Code Helper (Plugin)", CPUPercent: 4.0},
			{Name: "Other", Path: "/Applications/Visual Studio Code.app2/Contents/MacOS/Other", CPUPercent: 99.0},
		},
	}

	RecordActivityMatches(&state, input)
	res := Evaluate(state, input)
	if !res.Effective || len(res.Requests) != 1 {
		t.Fatalf("expected bundle path prefix sum (5.5%%) to activate smart rule, got %#v", res)
	}

	// Only the similarly-named app2 running -> must NOT match!
	inputOnlyOther := EvaluationInput{
		Now:   now.Add(2 * time.Minute),
		Power: PowerState{OnAC: true, BatteryPercent: 100, BatteryKnown: true},
		Processes: []Process{
			{Name: "Other", Path: "/Applications/Visual Studio Code.app2/Contents/MacOS/Other", CPUPercent: 99.0},
		},
	}
	resOther := Evaluate(state, inputOnlyOther)
	if resOther.Effective || len(resOther.Requests) != 0 {
		t.Fatalf("bundle path prefix must not match sibling directory name, got %#v", resOther)
	}
}

func TestAutomationsACOnlySkipsRulesOnBatteryWhileKeepingManualAndCommand(t *testing.T) {
	now := time.Date(2026, time.November, 21, 10, 0, 0, 0, time.UTC)
	state := State{
		AutomationsACOnly: true,
		Leases:            []Lease{{ID: "run-1", Source: SourceCommand}},
		Rules:             []Rule{{ID: "editor", Kind: RuleAppOpen, Enabled: true, BundleID: "com.example.ed"}},
	}

	onBattery := Evaluate(state, EvaluationInput{
		Now:           now,
		Power:         PowerState{OnAC: false, BatteryPercent: 80, BatteryKnown: true},
		OpenBundleIDs: []string{"com.example.ed"},
	})
	if !onBattery.Effective || len(onBattery.Requests) != 1 || onBattery.Requests[0].ID != "run-1" {
		t.Fatalf("on battery with AC-only automations should skip app rule but keep command lease, got %#v", onBattery)
	}

	onAC := Evaluate(state, EvaluationInput{
		Now:           now,
		Power:         PowerState{OnAC: true, BatteryPercent: 80, BatteryKnown: true},
		OpenBundleIDs: []string{"com.example.ed"},
	})
	if !onAC.Effective || len(onAC.Requests) != 2 {
		t.Fatalf("on AC should evaluate both app rule and command lease, got %#v", onAC)
	}
}
