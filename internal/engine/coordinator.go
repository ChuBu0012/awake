package engine

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"awake/internal/domain"
	"awake/internal/store"
)

var (
	ErrRestoreConflict = errors.New("sleep setting changed outside Awake; preserved the external value")
	ErrLidBaseline     = errors.New("cannot enable lid support without reading the original sleep setting")
)

type Adapter interface {
	ReadPower(context.Context) (domain.PowerState, error)
	Observe(context.Context) (domain.Observation, error)
	ProcessIdentity(context.Context, int) (domain.ProcessID, string, error)
	ProcessAlive(domain.ProcessID) bool
	StartAssertion(context.Context, string, *domain.ProcessID) (domain.ProcessID, error)
	StopAssertion(domain.ProcessID) error
	ReadSleepDisabled(context.Context) (bool, error)
	SetSleepDisabled(context.Context, bool) error
}

// SelectiveObserver is an optional Adapter extension allowing Tick to skip
// process scans and lid queries when no active rule or battery condition needs them.
type SelectiveObserver interface {
	ObserveProcesses(context.Context) ([]domain.Process, error)
	ReadLidClosed(context.Context) (bool, error)
}

// BatchProcessChecker is an optional Adapter extension allowing Tick to verify
// liveness of multiple PIDs in a single OS call.
type BatchProcessChecker interface {
	ProcessesAlive(context.Context, []domain.ProcessID) map[domain.ProcessID]bool
}

// DisplayAssertionAdapter is an optional Adapter extension supporting display-awake assertions.
type DisplayAssertionAdapter interface {
	StartAssertionWithDisplay(context.Context, string, *domain.ProcessID, bool) (domain.ProcessID, error)
}

type Coordinator struct {
	state   *store.Store
	adapter Adapter
	now     func() time.Time
}

func New(state *store.Store, adapter Adapter, now func() time.Time) *Coordinator {
	if now == nil {
		now = time.Now
	}
	return &Coordinator{state: state, adapter: adapter, now: now}
}

func (c *Coordinator) Read() (domain.State, error) {
	return c.state.Read()
}

func (c *Coordinator) ReadHistory(limit int) ([]store.HistoryEvent, error) {
	return c.state.ReadHistory(limit)
}

func (c *Coordinator) History(limit int) ([]store.HistoryEvent, error) {
	return c.state.ReadHistory(limit)
}

func (c *Coordinator) ActivateManual(ctx context.Context, duration time.Duration, owner *domain.ProcessID) error {
	return c.ActivateManualWithLid(ctx, duration, owner, false)
}

func (c *Coordinator) ActivateManualWithLid(ctx context.Context, duration time.Duration, owner *domain.ProcessID, lidSupport bool) error {
	if duration < 0 {
		return fmt.Errorf("duration cannot be negative")
	}
	now := c.now()
	return c.state.Update(ctx, func(state *domain.State) error {
		removeSource(state, domain.SourceManual)
		lease := domain.Lease{ID: "manual", Source: domain.SourceManual, Reason: "Manual On", LidSupport: lidSupport}
		if duration > 0 {
			lease.ExpiresAt = now.Add(duration)
		}
		if owner != nil {
			lease.Owner = *owner
		}
		state.Leases = append(state.Leases, lease)
		state.SnoozeUntil = time.Time{}
		return nil
	})
}

// Off clears Manual On without snoozing Activity and Schedule requests.
func (c *Coordinator) Off(ctx context.Context) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		removeSource(state, domain.SourceManual)
		state.SnoozeUntil = time.Time{}
		return nil
	})
}

func (c *Coordinator) AddLease(ctx context.Context, lease domain.Lease) error {
	if strings.TrimSpace(lease.ID) == "" || lease.Source == "" {
		return fmt.Errorf("lease ID and source are required")
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		for _, existing := range state.Leases {
			if existing.ID == lease.ID {
				return fmt.Errorf("lease %q already exists", lease.ID)
			}
		}
		state.Leases = append(state.Leases, lease)
		return nil
	})
}

func (c *Coordinator) Release(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("lease ID is required")
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		leases := state.Leases[:0]
		for _, lease := range state.Leases {
			if lease.ID != id {
				leases = append(leases, lease)
			}
		}
		state.Leases = leases
		return nil
	})
}

func (c *Coordinator) SetRule(ctx context.Context, rule domain.Rule) error {
	if strings.TrimSpace(rule.ID) == "" {
		return fmt.Errorf("rule ID is required")
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		for i := range state.Rules {
			if state.Rules[i].ID == rule.ID {
				state.Rules[i] = rule
				if !rule.Enabled {
					delete(state.ActivityLastSeen, rule.ID)
				}
				return nil
			}
		}
		state.Rules = append(state.Rules, rule)
		return nil
	})
}

func (c *Coordinator) RemoveRule(ctx context.Context, id string) error {
	if strings.TrimSpace(id) == "" {
		return fmt.Errorf("rule ID is required")
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		rules := state.Rules[:0]
		for _, rule := range state.Rules {
			if rule.ID != id {
				rules = append(rules, rule)
			}
		}
		state.Rules = rules
		delete(state.ActivityLastSeen, id)
		return nil
	})
}

func (c *Coordinator) SetAutomationOwner(ctx context.Context, owner domain.ProcessID) error {
	if owner.PID <= 0 {
		return fmt.Errorf("automation owner PID must be a positive integer")
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		state.AutomationOwner = &owner
		return nil
	})
}

func (c *Coordinator) StopAutomation(ctx context.Context) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		state.AutomationOwner = nil
		state.ThermalThrottled = false
		return nil
	})
}

func (c *Coordinator) Recover(ctx context.Context) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		if state.SleepDisabledBaseline != nil {
			if state.SleepDisabledApplied != nil {
				current, err := c.adapter.ReadSleepDisabled(ctx)
				if err == nil && current == *state.SleepDisabledApplied {
					_ = c.adapter.SetSleepDisabled(ctx, *state.SleepDisabledBaseline)
				}
			}
			state.SleepDisabledBaseline = nil
			state.SleepDisabledApplied = nil
		}
		state.LegacyAssertionPID = nil
		state.RecoveryWarning = ""
		_ = c.state.AppendHistory(store.HistoryEvent{
			Timestamp: c.now().UTC(),
			Event:     "recovered",
			Reason:    "sleep setting recovery check",
		})
		return nil
	})
}

// EndSession detaches the menu bar app without snoozing schedules or Activity
// rules. Explicit command leases remain owned by their command processes.
func (c *Coordinator) EndSession(ctx context.Context) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		removeSource(state, domain.SourceManual)
		state.AutomationOwner = nil
		state.ThermalThrottled = false
		return nil
	})
}

func (c *Coordinator) SetBatteryGuard(ctx context.Context, enabled bool) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		state.BatteryGuardEnabled = enabled
		return nil
	})
}

func (c *Coordinator) SetBatteryGuardThreshold(ctx context.Context, percent int) error {
	if percent < domain.MinBatteryGuardThreshold || percent > domain.MaxBatteryGuardThreshold {
		return fmt.Errorf("battery guard threshold must be between %d and %d percent", domain.MinBatteryGuardThreshold, domain.MaxBatteryGuardThreshold)
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		state.BatteryGuardThreshold = percent
		return nil
	})
}

func (c *Coordinator) SetClamshellTimeoutMinutes(ctx context.Context, minutes int) error {
	if minutes != 0 && (minutes < domain.MinClamshellTimeoutMinutes || minutes > domain.MaxClamshellTimeoutMinutes) {
		return fmt.Errorf("clamshell timeout must be 0 (unlimited) or between %d and %d minutes", domain.MinClamshellTimeoutMinutes, domain.MaxClamshellTimeoutMinutes)
	}
	return c.state.Update(ctx, func(state *domain.State) error {
		val := minutes
		state.ClamshellTimeoutMinutes = &val
		if minutes == 0 {
			state.ClamshellBatteryActiveSince = time.Time{}
		}
		return nil
	})
}

func (c *Coordinator) SetLidSupport(ctx context.Context, enabled bool) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		state.LidSupportEnabled = enabled
		if !enabled {
			for i := range state.Leases {
				state.Leases[i].LidSupport = false
			}
		}
		return nil
	})
}

func (c *Coordinator) SetDisplayAwake(ctx context.Context, enabled bool) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		state.DisplayAwakeEnabled = enabled
		return nil
	})
}

func (c *Coordinator) SetAutomationsACOnly(ctx context.Context, enabled bool) error {
	return c.state.Update(ctx, func(state *domain.State) error {
		state.AutomationsACOnly = enabled
		return nil
	})
}

func (c *Coordinator) Snooze(ctx context.Context, duration time.Duration) error {
	if duration < 0 {
		return fmt.Errorf("snooze duration cannot be negative")
	}
	now := c.now()
	return c.state.Update(ctx, func(state *domain.State) error {
		if duration == 0 {
			state.SnoozeUntil = time.Time{}
		} else {
			state.SnoozeUntil = now.Add(duration)
		}
		return nil
	})
}

func (c *Coordinator) Tick(ctx context.Context, observed ...domain.Observation) (domain.Evaluation, error) {
	hasObserved := len(observed) > 0

	var power domain.PowerState
	if hasObserved && observed[0].Power != nil {
		power = *observed[0].Power
	} else {
		var err error
		power, err = c.adapter.ReadPower(ctx)
		if err != nil {
			return domain.Evaluation{}, fmt.Errorf("read power state: %w", err)
		}
	}

	selective, hasSelective := c.adapter.(SelectiveObserver)
	var observation domain.Observation
	processesRead := false
	lidRead := false

	if hasObserved {
		observation.OpenBundleIDs = append([]string(nil), observed[0].OpenBundleIDs...)
		if observed[0].Processes != nil {
			observation.Processes = append([]domain.Process(nil), observed[0].Processes...)
			processesRead = true
		}
		if observed[0].LidKnown || observed[0].LidClosed {
			observation.LidClosed = observed[0].LidClosed
			observation.LidKnown = true
			lidRead = true
		}
	}

	if hasSelective {
		peek, peekErr := c.state.Read()
		if peekErr == nil {
			if !processesRead && peek.AutomationOwner != nil && hasEnabledWorkProcessRule(peek.Rules) {
				procs, err := selective.ObserveProcesses(ctx)
				if err != nil {
					return domain.Evaluation{}, fmt.Errorf("read activity state: %w", err)
				}
				observation.Processes = procs
				processesRead = true
			}
			if !lidRead && domain.EffectiveClamshellTimeout(peek) > 0 && !power.OnAC && power.BatteryKnown && (len(peek.Leases) > 0 || (peek.AutomationOwner != nil && hasEnabledRules(peek.Rules))) {
				lid, err := selective.ReadLidClosed(ctx)
				if err == nil {
					observation.LidClosed = lid
					observation.LidKnown = true
				}
				lidRead = true
			}
		}
	} else {
		var err error
		obs, err := c.adapter.Observe(ctx)
		if err != nil {
			return domain.Evaluation{}, fmt.Errorf("read activity state: %w", err)
		}
		if !processesRead {
			observation.Processes = obs.Processes
			processesRead = true
		}
		if !lidRead {
			observation.LidClosed = obs.LidClosed
			lidRead = true
		}
	}

	var result domain.Evaluation
	var started []domain.ProcessID
	var assertionsSaved bool
	err := c.state.Transact(ctx, func(state *domain.State, save func() error) error {
		now := c.now()
		aliveCheck := c.buildAliveChecker(ctx, state)
		pruneLeases(state, now, aliveCheck)
		if state.AutomationOwner != nil && !aliveCheck(*state.AutomationOwner) {
			state.AutomationOwner = nil
			state.ThermalThrottled = false
		}
		if state.Assertions == nil {
			state.Assertions = make(map[string]domain.ProcessID)
		}
		if state.ActivityLastSeen == nil {
			state.ActivityLastSeen = make(map[string]time.Time)
		}
		if state.LegacyAssertionPID != nil {
			identity, name, identityErr := c.adapter.ProcessIdentity(ctx, *state.LegacyAssertionPID)
			if identityErr == nil && name == "caffeinate" {
				if _, exists := state.Assertions["legacy"]; !exists {
					state.Assertions["legacy"] = identity
				}
			} else {
				state.RecoveryWarning = "A legacy assertion PID could not be confirmed as Awake's caffeinate process; Awake did not signal it."
			}
			state.LegacyAssertionPID = nil
		}
		if hasObserved {
			state.LastObservedBundleIDs = append([]string(nil), observed[0].OpenBundleIDs...)
			observation.OpenBundleIDs = append([]string(nil), observed[0].OpenBundleIDs...)
			if observed[0].ThermalThrottled != nil {
				if state.AutomationOwner != nil || !*observed[0].ThermalThrottled {
					state.ThermalThrottled = *observed[0].ThermalThrottled
				}
			}
		} else {
			observation.OpenBundleIDs = append([]string(nil), state.LastObservedBundleIDs...)
		}

		// Lazy fallback if state changed concurrently between peek and lock acquisition
		if hasSelective && !processesRead && state.AutomationOwner != nil && hasEnabledWorkProcessRule(state.Rules) {
			procs, err := selective.ObserveProcesses(ctx)
			if err != nil {
				return fmt.Errorf("read activity state: %w", err)
			}
			observation.Processes = procs
			processesRead = true
		}

		evaluationState := *state
		if state.AutomationOwner == nil {
			evaluationState.Rules = nil
		}
		input := domain.EvaluationInput{
			Now:              now,
			Power:            power,
			LidClosed:        observation.LidClosed,
			ThermalThrottled: state.ThermalThrottled,
			OpenBundleIDs:    observation.OpenBundleIDs,
			Processes:        observation.Processes,
		}
		if state.AutomationOwner != nil {
			domain.RecordActivityMatches(state, input)
			evaluationState.ActivityLastSeen = state.ActivityLastSeen
		}
		result = domain.Evaluate(evaluationState, input)

		// Lazy lid check if active requests appeared on battery and lid was not yet read
		if hasSelective && !lidRead && domain.EffectiveClamshellTimeout(*state) > 0 && len(result.Requests) > 0 && !power.OnAC && power.BatteryKnown {
			if lid, err := selective.ReadLidClosed(ctx); err == nil {
				observation.LidClosed = lid
				input.LidClosed = lid
				result = domain.Evaluate(evaluationState, input)
			}
			lidRead = true
		}

		activeOnBatteryLidClosed := domain.EffectiveClamshellTimeout(*state) > 0 && len(result.Requests) > 0 && !power.OnAC && power.BatteryKnown && input.LidClosed
		if activeOnBatteryLidClosed {
			if state.ClamshellBatteryActiveSince.IsZero() {
				state.ClamshellBatteryActiveSince = now
			}
		} else {
			state.ClamshellBatteryActiveSince = time.Time{}
		}

		// Consolidate assertions by unique owner PID (+ display flag) so manual + app/process rules
		// owned by the same menu-bar app share a single caffeinate process.
		keepDisplay := state.DisplayAwakeEnabled
		desiredOwners := make(map[string]*domain.ProcessID)
		if result.Effective {
			for _, request := range result.Requests {
				owner := requestOwner(state, request.ID)
				key := assertionKeyForOwner(owner, keepDisplay)
				if _, exists := desiredOwners[key]; !exists {
					desiredOwners[key] = owner
				}
			}
		}

		for key, assertion := range state.Assertions {
			_, stillDesired := desiredOwners[key]
			alive := aliveCheck(assertion)
			if stillDesired && alive {
				continue
			}
			if alive {
				if err := c.adapter.StopAssertion(assertion); err != nil {
					return fmt.Errorf("stop assertion for %s: %w", key, err)
				}
			}
			delete(state.Assertions, key)
		}
		for key, owner := range desiredOwners {
			if assertion, ok := state.Assertions[key]; ok && aliveCheck(assertion) {
				continue
			}
			var assertion domain.ProcessID
			var startErr error
			if displayAdapter, ok := c.adapter.(DisplayAssertionAdapter); ok && keepDisplay {
				assertion, startErr = displayAdapter.StartAssertionWithDisplay(ctx, key, owner, true)
			} else {
				assertion, startErr = c.adapter.StartAssertion(ctx, key, owner)
			}
			if startErr != nil {
				_ = save()
				return fmt.Errorf("start assertion for %s: %w", key, startErr)
			}
			state.Assertions[key] = assertion
			started = append(started, assertion)
		}
		if err := save(); err != nil {
			return err
		}
		assertionsSaved = true
		if err := c.reconcileLid(ctx, state, result, save); err != nil {
			return err
		}
		nextEvent, nextReason := classifyTransition(result)
		if nextEvent != state.LastTransitionEvent && !(state.LastTransitionEvent == "" && nextEvent == "inactive") {
			state.LastTransitionEvent = nextEvent
			_ = c.state.AppendHistory(store.HistoryEvent{
				Timestamp: now.UTC(),
				Event:     nextEvent,
				Reason:    nextReason,
			})
		}
		return nil
	})
	if err != nil {
		if !assertionsSaved {
			for _, assertion := range started {
				_ = c.adapter.StopAssertion(assertion)
			}
		}
		return domain.Evaluation{}, err
	}
	return result, nil
}

func (c *Coordinator) buildAliveChecker(ctx context.Context, state *domain.State) func(domain.ProcessID) bool {
	batch, ok := c.adapter.(BatchProcessChecker)
	if !ok {
		return c.adapter.ProcessAlive
	}
	ids := make([]domain.ProcessID, 0, 1+len(state.Leases)+len(state.Assertions))
	if state.AutomationOwner != nil && state.AutomationOwner.PID > 0 {
		ids = append(ids, *state.AutomationOwner)
	}
	for _, lease := range state.Leases {
		if lease.Owner.PID > 0 {
			ids = append(ids, lease.Owner)
		}
	}
	for _, assertion := range state.Assertions {
		if assertion.PID > 0 {
			ids = append(ids, assertion)
		}
	}
	if len(ids) == 0 {
		return func(domain.ProcessID) bool { return false }
	}
	aliveByID := batch.ProcessesAlive(ctx, ids)
	return func(id domain.ProcessID) bool {
		if id.PID <= 0 {
			return false
		}
		return aliveByID[id]
	}
}

func assertionKeyForOwner(owner *domain.ProcessID, keepDisplay bool) string {
	base := "shared"
	if owner != nil && owner.PID > 0 {
		base = fmt.Sprintf("owner:%d", owner.PID)
	}
	if keepDisplay {
		return base + ":display"
	}
	return base
}

func hasEnabledWorkProcessRule(rules []domain.Rule) bool {
	for _, rule := range rules {
		if rule.Enabled && rule.Kind == domain.RuleWorkProcess {
			return true
		}
	}
	return false
}

func hasEnabledRules(rules []domain.Rule) bool {
	for _, rule := range rules {
		if rule.Enabled {
			return true
		}
	}
	return false
}

func classifyTransition(eval domain.Evaluation) (string, string) {
	reasons := make([]string, 0, len(eval.Requests))
	for _, req := range eval.Requests {
		if req.Reason != "" {
			reasons = append(reasons, req.Reason)
		} else if req.ID != "" {
			reasons = append(reasons, req.ID)
		}
	}
	reasonText := strings.Join(reasons, ", ")
	if eval.ThermalSuppressed {
		return "paused_thermal", reasonText
	}
	if eval.BatterySuppressed {
		return "paused_battery", reasonText
	}
	if eval.ClamshellTimedOut {
		return "paused_clamshell", reasonText
	}
	if eval.Effective {
		return "activated", reasonText
	}
	return "inactive", ""
}

func (c *Coordinator) reconcileLid(ctx context.Context, state *domain.State, evaluation domain.Evaluation, save func() error) error {
	lidRequested := state.LidSupportEnabled
	if !lidRequested {
		for _, req := range evaluation.Requests {
			if req.LidSupport {
				lidRequested = true
				break
			}
		}
	}
	wantDisabled := lidRequested && evaluation.Effective
	if wantDisabled && state.RecoveryWarning != "" && state.SleepDisabledBaseline == nil {
		return ErrLidBaseline
	}
	if wantDisabled {
		if state.SleepDisabledBaseline == nil {
			baseline, err := c.adapter.ReadSleepDisabled(ctx)
			if err != nil {
				return nil
			}
			state.SleepDisabledBaseline = &baseline
			state.SleepDisabledApplied = nil
			if err := save(); err != nil {
				return fmt.Errorf("save sleep-setting recovery journal: %w", err)
			}
		}
		if state.SleepDisabledApplied == nil && !*state.SleepDisabledBaseline {
			current, err := c.adapter.ReadSleepDisabled(ctx)
			if err != nil {
				state.SleepDisabledBaseline = nil
				_ = save()
				return nil
			}
			if !current {
				if err := c.adapter.SetSleepDisabled(ctx, true); err != nil {
					// Fall back gracefully to standard caffeinate without leaving a broken baseline journal
					state.SleepDisabledBaseline = nil
					state.SleepDisabledApplied = nil
					_ = save()
					return nil
				}
			}
			applied := true
			state.SleepDisabledApplied = &applied
			if err := save(); err != nil {
				return fmt.Errorf("save applied sleep-setting value: %w", err)
			}
		}
		if state.SleepDisabledApplied != nil {
			current, err := c.adapter.ReadSleepDisabled(ctx)
			if err != nil {
				return fmt.Errorf("read active sleep setting: %w", err)
			}
			if current != *state.SleepDisabledApplied {
				return ErrRestoreConflict
			}
		}
		return nil
	}

	if state.SleepDisabledBaseline == nil {
		return nil
	}
	if state.SleepDisabledApplied != nil {
		current, err := c.adapter.ReadSleepDisabled(ctx)
		if err != nil {
			return fmt.Errorf("read sleep setting before restore: %w", err)
		}
		if current != *state.SleepDisabledApplied {
			if current != *state.SleepDisabledBaseline {
				return ErrRestoreConflict
			}
		} else if err := c.adapter.SetSleepDisabled(ctx, *state.SleepDisabledBaseline); err != nil {
			return fmt.Errorf("restore original sleep setting: %w", err)
		}
	}
	state.SleepDisabledBaseline = nil
	state.SleepDisabledApplied = nil
	if err := save(); err != nil {
		return fmt.Errorf("clear sleep-setting recovery journal: %w", err)
	}
	return nil
}

func pruneLeases(state *domain.State, now time.Time, processAlive func(domain.ProcessID) bool) {
	leases := state.Leases[:0]
	for _, lease := range state.Leases {
		if lease.ID == "" || lease.Source == "" || (!lease.ExpiresAt.IsZero() && !now.Before(lease.ExpiresAt)) {
			continue
		}
		if lease.Owner.PID > 0 && !processAlive(lease.Owner) {
			continue
		}
		leases = append(leases, lease)
	}
	state.Leases = leases
}

func requestOwner(state *domain.State, requestID string) *domain.ProcessID {
	if strings.HasPrefix(requestID, "rule:") {
		if state.AutomationOwner != nil {
			owner := *state.AutomationOwner
			return &owner
		}
		return nil
	}
	for _, lease := range state.Leases {
		if lease.ID == requestID && lease.Owner.PID > 0 {
			owner := lease.Owner
			return &owner
		}
	}
	return nil
}

func removeSource(state *domain.State, source domain.Source) {
	leases := state.Leases[:0]
	for _, lease := range state.Leases {
		if lease.Source != source {
			leases = append(leases, lease)
		}
	}
	state.Leases = leases
}
