package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"awake/internal/domain"
	"awake/internal/engine"
	"awake/internal/platform"
)

type IdentityProvider interface {
	ProcessIdentity(context.Context, int) (domain.ProcessID, string, error)
}

type CommandRunner interface {
	Run(context.Context, []string) (int, error)
}

type CLI struct {
	coordinator *engine.Coordinator
	identity    IdentityProvider
	commands    CommandRunner
	stdout      io.Writer
	stderr      io.Writer
	now         func() time.Time
}

func New(coordinator *engine.Coordinator, identity IdentityProvider, commands CommandRunner, stdout, stderr io.Writer) *CLI {
	if stdout == nil {
		stdout = io.Discard
	}
	if stderr == nil {
		stderr = io.Discard
	}
	return &CLI{coordinator: coordinator, identity: identity, commands: commands, stdout: stdout, stderr: stderr, now: time.Now}
}

type ExitError struct{ Code int }

func (e ExitError) Error() string { return fmt.Sprintf("command exited with status %d", e.Code) }

type Status struct {
	Active                  bool           `json:"active"`
	BatterySuppressed       bool           `json:"battery_suppressed"`
	ClamshellTimedOut       bool           `json:"clamshell_timed_out,omitempty"`
	ThermalSuppressed       bool           `json:"thermal_suppressed,omitempty"`
	BatteryGuard            bool           `json:"battery_guard_enabled"`
	BatteryGuardThreshold   int            `json:"battery_guard_threshold"`
	LidSupport              bool           `json:"lid_support_enabled"`
	LidSessionActive        bool           `json:"lid_session_active,omitempty"`
	DisplayAwake            bool           `json:"display_awake_enabled,omitempty"`
	AutomationsACOnly       bool           `json:"automations_ac_only,omitempty"`
	ClamshellTimeoutMinutes int            `json:"clamshell_timeout_minutes"`
	SnoozedUntil            *time.Time     `json:"snoozed_until,omitempty"`
	Requests                []domain.Lease `json:"requests"`
	Rules                   []domain.Rule  `json:"rules"`
	RecoveryPending         bool           `json:"recovery_pending"`
	RecoveryWarning         string         `json:"recovery_warning,omitempty"`
}

func (c *CLI) Run(ctx context.Context, args []string) error {
	if len(args) == 0 {
		args = []string{"status"}
	}
	command := args[0]
	args = args[1:]
	switch command {
	case "on", "start":
		return c.on(ctx, args)
	case "off", "stop":
		return c.off(ctx, args)
	case "status":
		return c.status(ctx, args)
	case "run", "exec":
		return c.run(ctx, args)
	case "tick":
		return c.tick(ctx, args)
	case "recover":
		return c.recover(ctx, args)
	case "hold":
		return c.hold(ctx, args)
	case "release":
		return c.release(ctx, args)
	case "snooze":
		return c.snooze(ctx, args)
	case "mcp":
		return c.mcp(ctx, args)
	case "hooks":
		return c.hooks(ctx, args)
	case "doctor":
		return c.doctor(ctx, args)
	case "history":
		return c.history(ctx, args)
	case "test", "verify":
		return c.verify(ctx)
	case "stop-automation":
		if len(args) != 0 {
			return fmt.Errorf("usage: awake stop-automation")
		}
		if err := c.coordinator.StopAutomation(ctx); err != nil {
			return err
		}
		_, err := c.coordinator.Tick(ctx)
		return err
	case "session-end":
		if len(args) != 0 {
			return fmt.Errorf("usage: awake session-end")
		}
		if err := c.coordinator.EndSession(ctx); err != nil {
			return err
		}
		_, err := c.coordinator.Tick(ctx)
		return err
	case "rule":
		return c.rule(ctx, args)
	case "set":
		return c.set(ctx, args)
	case "setup":
		return c.setup(ctx, args)
	case "help", "--help", "-h":
		c.help()
		return nil
	default:
		return fmt.Errorf("unknown command %q; run 'awake help'", command)
	}
}

func (c *CLI) on(ctx context.Context, args []string) error {
	duration := time.Duration(0)
	var owner *domain.ProcessID
	lidSession := false
	jsonOutput := false
	if len(args) > 0 && !strings.HasPrefix(args[0], "--") {
		parsed, err := ParseDuration(args[0])
		if err != nil {
			return err
		}
		duration = parsed
		args = args[1:]
	}
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--owner-pid":
			if i+1 >= len(args) {
				return fmt.Errorf("usage: awake on [duration] [--owner-pid PID] [--lid-session] [--json]")
			}
			pid, err := parsePID(args[i+1])
			if err != nil {
				return err
			}
			identity, _, err := c.identity.ProcessIdentity(ctx, pid)
			if err != nil {
				return fmt.Errorf("resolve manual request owner: %w", err)
			}
			owner = &identity
			i++
		case "--lid-session":
			lidSession = true
		case "--json":
			jsonOutput = true
		default:
			return fmt.Errorf("usage: awake on [duration] [--owner-pid PID] [--lid-session] [--json]")
		}
	}
	if err := c.coordinator.ActivateManualWithLid(ctx, duration, owner, lidSession); err != nil {
		return err
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	c.printEvaluation(result)
	return nil
}

func (c *CLI) off(ctx context.Context, args []string) error {
	jsonOutput := len(args) == 1 && args[0] == "--json"
	if len(args) != 0 && !jsonOutput {
		return fmt.Errorf("usage: awake off [--json]")
	}
	if err := c.coordinator.Off(ctx); err != nil {
		return err
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	c.printEvaluation(result)
	return nil
}

func (c *CLI) recover(ctx context.Context, args []string) error {
	jsonOutput := len(args) == 1 && args[0] == "--json"
	if len(args) != 0 && !jsonOutput {
		return fmt.Errorf("usage: awake recover [--json]")
	}
	if err := c.coordinator.Recover(ctx); err != nil {
		return err
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	return nil
}

func (c *CLI) writeStatusJSON(result domain.Evaluation) error {
	state, err := c.coordinator.Read()
	if err != nil {
		return err
	}
	encoder := json.NewEncoder(c.stdout)
	encoder.SetEscapeHTML(true)
	return encoder.Encode(statusFrom(state, result))
}

func (c *CLI) status(ctx context.Context, args []string) error {
	jsonOutput := len(args) == 1 && args[0] == "--json"
	if len(args) != 0 && !jsonOutput {
		return fmt.Errorf("usage: awake status [--json]")
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	state, err := c.coordinator.Read()
	if err != nil {
		return err
	}
	status := statusFrom(state, result)
	if jsonOutput {
		encoder := json.NewEncoder(c.stdout)
		encoder.SetEscapeHTML(true)
		return encoder.Encode(status)
	}
	c.printStatus(status)
	return nil
}

func (c *CLI) run(ctx context.Context, args []string) error {
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		return fmt.Errorf("usage: awake run <command> [args...]")
	}
	owner, _, err := c.identity.ProcessIdentity(ctx, os.Getpid())
	if err != nil {
		return fmt.Errorf("identify awake run process: %w", err)
	}
	leaseID, err := newLeaseID()
	if err != nil {
		return err
	}
	lease := domain.Lease{ID: leaseID, Source: domain.SourceCommand, Reason: "Command: " + filepath.Base(args[0]), Owner: owner}
	if err := c.coordinator.AddLease(ctx, lease); err != nil {
		return err
	}
	if _, err := c.coordinator.Tick(ctx); err != nil {
		fmt.Fprintf(c.stderr, "Awake warning: request recorded but sleep prevention could not be fully reconciled: %v\n", err)
	}

	code, runErr := c.commands.Run(ctx, args)
	cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.coordinator.Release(cleanupCtx, leaseID); err != nil {
		return errors.Join(runErr, fmt.Errorf("release command request: %w", err))
	}
	if _, err := c.coordinator.Tick(cleanupCtx); err != nil {
		return errors.Join(runErr, fmt.Errorf("reconcile after command: %w", err))
	}
	if runErr != nil {
		return runErr
	}
	if code != 0 {
		return ExitError{Code: code}
	}
	return nil
}

func (c *CLI) tick(ctx context.Context, args []string) error {
	var ownerPID int
	var bundleIDs []string
	var onAC *bool
	var batteryPercent *int
	var lidClosed *bool
	var thermalThrottled *bool
	jsonOutput := false

	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--automation-owner-pid":
			if i+1 >= len(args) {
				return fmt.Errorf("--automation-owner-pid requires a PID")
			}
			pid, err := parsePID(args[i+1])
			if err != nil {
				return err
			}
			ownerPID = pid
			i++
		case "--bundle-id":
			if i+1 >= len(args) || strings.TrimSpace(args[i+1]) == "" {
				return fmt.Errorf("--bundle-id requires a bundle identifier")
			}
			bundleIDs = append(bundleIDs, args[i+1])
			i++
		case "--on-ac":
			if i+1 >= len(args) {
				return fmt.Errorf("--on-ac requires true or false")
			}
			v, err := parseBoolFlag(args[i+1])
			if err != nil {
				return fmt.Errorf("invalid --on-ac value: %w", err)
			}
			onAC = &v
			i++
		case "--battery-percent":
			if i+1 >= len(args) {
				return fmt.Errorf("--battery-percent requires an integer 0-100")
			}
			pct, err := strconv.Atoi(args[i+1])
			if err != nil || pct < 0 || pct > 100 {
				return fmt.Errorf("--battery-percent must be between 0 and 100")
			}
			batteryPercent = &pct
			i++
		case "--lid-closed":
			if i+1 >= len(args) {
				return fmt.Errorf("--lid-closed requires true or false")
			}
			v, err := parseBoolFlag(args[i+1])
			if err != nil {
				return fmt.Errorf("invalid --lid-closed value: %w", err)
			}
			lidClosed = &v
			i++
		case "--thermal-throttled":
			if i+1 >= len(args) {
				return fmt.Errorf("--thermal-throttled requires true or false")
			}
			v, err := parseBoolFlag(args[i+1])
			if err != nil {
				return fmt.Errorf("invalid --thermal-throttled value: %w", err)
			}
			thermalThrottled = &v
			i++
		case "--json":
			jsonOutput = true
		default:
			return fmt.Errorf("unknown tick option %q", args[i])
		}
	}

	if ownerPID > 0 {
		// Avoid redundant ProcessIdentity + state write when the same owner PID is already registered.
		existing, readErr := c.coordinator.Read()
		if readErr != nil || existing.AutomationOwner == nil || existing.AutomationOwner.PID != ownerPID {
			owner, _, err := c.identity.ProcessIdentity(ctx, ownerPID)
			if err != nil {
				return fmt.Errorf("resolve automation owner: %w", err)
			}
			if err := c.coordinator.SetAutomationOwner(ctx, owner); err != nil {
				return err
			}
		}
	} else {
		existing, readErr := c.coordinator.Read()
		if readErr != nil || existing.AutomationOwner != nil {
			if err := c.coordinator.StopAutomation(ctx); err != nil {
				return err
			}
		}
	}

	obs := domain.Observation{
		OpenBundleIDs:    bundleIDs,
		ThermalThrottled: thermalThrottled,
	}
	if onAC != nil {
		power := &domain.PowerState{OnAC: *onAC}
		if batteryPercent != nil {
			power.BatteryPercent = *batteryPercent
			power.BatteryKnown = true
		}
		obs.Power = power
	}
	if lidClosed != nil {
		obs.LidClosed = *lidClosed
		obs.LidKnown = true
	}

	result, err := c.coordinator.Tick(ctx, obs)
	if err != nil {
		return err
	}
	// Edge-case guard: if ownerPID was recycled across a reboot, Tick cleared the stale
	// AutomationOwner; re-register the live owner identity and re-tick once.
	if ownerPID > 0 {
		if postState, readErr := c.coordinator.Read(); readErr == nil && postState.AutomationOwner == nil {
			owner, _, idErr := c.identity.ProcessIdentity(ctx, ownerPID)
			if idErr == nil {
				if setErr := c.coordinator.SetAutomationOwner(ctx, owner); setErr == nil {
					if retryResult, retryErr := c.coordinator.Tick(ctx, obs); retryErr == nil {
						result = retryResult
					}
				}
			}
		}
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	return nil
}

func (c *CLI) set(ctx context.Context, args []string) error {
	jsonOutput := false
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
		} else {
			filtered = append(filtered, arg)
		}
	}
	if len(filtered) != 2 {
		return fmt.Errorf("usage: awake set battery-guard|lid-support|battery-threshold|clamshell-timeout <value> [--json]")
	}
	switch filtered[0] {
	case "battery-guard":
		if filtered[1] != "on" && filtered[1] != "off" {
			return fmt.Errorf("usage: awake set battery-guard on|off [--json]")
		}
		if err := c.coordinator.SetBatteryGuard(ctx, filtered[1] == "on"); err != nil {
			return err
		}
	case "lid-support":
		if filtered[1] != "on" && filtered[1] != "off" {
			return fmt.Errorf("usage: awake set lid-support on|off [--json]")
		}
		if err := c.coordinator.SetLidSupport(ctx, filtered[1] == "on"); err != nil {
			return err
		}
	case "display-awake":
		if filtered[1] != "on" && filtered[1] != "off" {
			return fmt.Errorf("usage: awake set display-awake on|off [--json]")
		}
		if err := c.coordinator.SetDisplayAwake(ctx, filtered[1] == "on"); err != nil {
			return err
		}
	case "automations-ac-only":
		if filtered[1] != "on" && filtered[1] != "off" {
			return fmt.Errorf("usage: awake set automations-ac-only on|off [--json]")
		}
		if err := c.coordinator.SetAutomationsACOnly(ctx, filtered[1] == "on"); err != nil {
			return err
		}
	case "battery-threshold":
		raw := strings.TrimSuffix(strings.TrimSpace(filtered[1]), "%")
		pct, err := strconv.Atoi(raw)
		if err != nil {
			return fmt.Errorf("battery threshold must be an integer percentage (%d-%d)", domain.MinBatteryGuardThreshold, domain.MaxBatteryGuardThreshold)
		}
		if err := c.coordinator.SetBatteryGuardThreshold(ctx, pct); err != nil {
			return err
		}
	case "clamshell-timeout":
		val := strings.ToLower(strings.TrimSpace(filtered[1]))
		var minutes int
		if val == "off" || val == "unlimited" || val == "0" {
			minutes = 0
		} else {
			dur, err := ParseDuration(val)
			if err != nil || dur <= 0 {
				return fmt.Errorf("clamshell timeout must be a duration (e.g. 30m, 2h) or 'off'")
			}
			minutes = int(dur / time.Minute)
		}
		if err := c.coordinator.SetClamshellTimeoutMinutes(ctx, minutes); err != nil {
			return err
		}
	default:
		return fmt.Errorf("unknown setting %q", filtered[0])
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	c.printEvaluation(result)
	return nil
}

func (c *CLI) setup(ctx context.Context, args []string) error {
	if len(args) != 0 {
		return fmt.Errorf("usage: awake setup")
	}
	path, err := findSetupScript()
	if err != nil {
		return err
	}
	code, err := c.commands.Run(ctx, []string{path})
	if err != nil {
		return err
	}
	if code != 0 {
		return ExitError{Code: code}
	}
	return nil
}

func findSetupScript() (string, error) {
	if configured := os.Getenv("AWAKE_SETUP_SCRIPT"); configured != "" {
		if executableFile(configured) {
			return configured, nil
		}
		return "", fmt.Errorf("configured sudoers setup helper is not executable")
	}
	home, _ := os.UserHomeDir()
	executable, _ := os.Executable()
	workingDirectory, _ := os.Getwd()
	candidates := []string{
		filepath.Join(home, ".local", "lib", "awake", "setup-sudoers.sh"),
		filepath.Join(filepath.Dir(executable), "..", "lib", "awake", "setup-sudoers.sh"),
		filepath.Join(filepath.Dir(executable), "setup-sudoers.sh"),
		filepath.Join(workingDirectory, "scripts", "setup-sudoers.sh"),
	}
	for _, candidate := range candidates {
		if executableFile(candidate) {
			return candidate, nil
		}
	}
	return "", fmt.Errorf("sudoers setup helper not found; reinstall Awake or run make setup from the source checkout")
}

func executableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0o111 != 0
}

func (c *CLI) rule(ctx context.Context, args []string) error {
	jsonOutput := false
	smartMode := false
	appPathFlag := ""
	filtered := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOutput = true
		case "--smart":
			smartMode = true
		case "--app-path":
			if i+1 >= len(args) {
				return fmt.Errorf("--app-path requires a path")
			}
			appPathFlag = strings.TrimSpace(args[i+1])
			i++
		default:
			filtered = append(filtered, args[i])
		}
	}
	args = filtered
	if len(args) == 0 {
		return fmt.Errorf("usage: awake rule app|process|mode|enable|disable|remove ... [--json]")
	}
	var err error
	switch args[0] {
	case "app":
		if len(args) != 4 && len(args) != 5 {
			return fmt.Errorf("usage: awake rule app ID NAME BUNDLE_ID [APP_PATH] [--smart] [--json]")
		}
		appPath := appPathFlag
		if len(args) == 5 {
			appPath = strings.TrimSpace(args[4])
		}
		if smartMode {
			if appPath == "" {
				return fmt.Errorf("smart app rule requires an application path")
			}
			err = c.coordinator.SetRule(ctx, domain.Rule{
				ID:          args[1],
				Name:        args[2],
				Kind:        domain.RuleWorkProcess,
				BundleID:    args[3],
				AppPath:     appPath,
				Enabled:     true,
				SmartActive: true,
			})
		} else {
			err = c.coordinator.SetRule(ctx, domain.Rule{
				ID:       args[1],
				Name:     args[2],
				Kind:     domain.RuleAppOpen,
				BundleID: args[3],
				AppPath:  appPath,
				Enabled:  true,
			})
		}
	case "mode":
		if len(args) != 3 {
			return fmt.Errorf("usage: awake rule mode ID app_open|work_process [--app-path PATH] [--json]")
		}
		targetKind := domain.RuleKind(args[2])
		if targetKind != domain.RuleAppOpen && targetKind != domain.RuleWorkProcess {
			return fmt.Errorf("mode must be app_open or work_process")
		}
		state, readErr := c.coordinator.Read()
		if readErr != nil {
			return readErr
		}
		found := false
		for _, rule := range state.Rules {
			if rule.ID == args[1] {
				if appPathFlag != "" {
					rule.AppPath = appPathFlag
				}
				if targetKind == domain.RuleWorkProcess {
					if strings.TrimSpace(rule.AppPath) == "" && len(rule.ProcessNames) == 0 {
						return fmt.Errorf("rule %q requires an app path or process name for work_process mode", args[1])
					}
					rule.Kind = domain.RuleWorkProcess
					rule.SmartActive = true
				} else {
					if strings.TrimSpace(rule.BundleID) == "" {
						return fmt.Errorf("rule %q requires a bundle ID for app_open mode", args[1])
					}
					rule.Kind = domain.RuleAppOpen
					rule.SmartActive = false
				}
				err = c.coordinator.SetRule(ctx, rule)
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("rule %q was not found", args[1])
		}
	case "process":
		if (len(args) != 4 && len(args) != 5) || !validProcessName(args[3]) {
			return fmt.Errorf("usage: awake rule process ID NAME EXACT_PROCESS_NAME [BUNDLE_ID]")
		}
		bundleID := ""
		if len(args) == 5 {
			bundleID = args[4]
		}
		err = c.coordinator.SetRule(ctx, domain.Rule{ID: args[1], Name: args[2], Kind: domain.RuleWorkProcess, ProcessNames: []string{args[3]}, BundleID: bundleID, Enabled: true, SmartActive: true})
	case "schedule":
		if len(args) != 6 {
			return fmt.Errorf("usage: awake rule schedule ID NAME DAYS START END")
		}
		days, parseErr := parseWeekdays(args[3])
		if parseErr != nil {
			return parseErr
		}
		start, parseErr := parseClockTime(args[4])
		if parseErr != nil {
			return parseErr
		}
		end, parseErr := parseClockTime(args[5])
		if parseErr != nil {
			return parseErr
		}
		err = c.coordinator.SetRule(ctx, domain.Rule{ID: args[1], Name: args[2], Kind: domain.RuleSchedule, Weekdays: days, StartMinute: start, EndMinute: end, Enabled: true})
	case "enable", "disable", "remove":
		if len(args) != 2 {
			return fmt.Errorf("usage: awake rule %s ID", args[0])
		}
		if args[0] == "remove" {
			err = c.coordinator.RemoveRule(ctx, args[1])
		} else {
			state, readErr := c.coordinator.Read()
			if readErr != nil {
				return readErr
			}
			found := false
			for _, rule := range state.Rules {
				if rule.ID == args[1] {
					rule.Enabled = args[0] == "enable"
					err = c.coordinator.SetRule(ctx, rule)
					found = true
					break
				}
			}
			if !found {
				return fmt.Errorf("rule %q was not found", args[1])
			}
		}
	default:
		return fmt.Errorf("unknown rule operation %q", args[0])
	}
	if err != nil {
		return err
	}
	if jsonOutput {
		result, tickErr := c.coordinator.Tick(ctx)
		if tickErr != nil {
			return tickErr
		}
		return c.writeStatusJSON(result)
	}
	return nil
}

func statusFrom(state domain.State, evaluation domain.Evaluation) Status {
	var snoozedUntil *time.Time
	if !state.SnoozeUntil.IsZero() {
		snoozedUntil = &state.SnoozeUntil
	}
	rules := make([]domain.Rule, len(state.Rules))
	for i, rule := range state.Rules {
		r := rule
		for _, req := range evaluation.Requests {
			if req.ID == "rule:"+rule.ID {
				r.Active = true
				break
			}
		}
		if r.BundleID != "" && containsString(state.LastObservedBundleIDs, r.BundleID) {
			r.AppOpen = true
		}
		rules[i] = r
	}
	lidSessionActive := false
	for _, req := range evaluation.Requests {
		if req.LidSupport {
			lidSessionActive = true
			break
		}
	}
	return Status{
		Active:                  evaluation.Effective,
		BatterySuppressed:       evaluation.BatterySuppressed,
		ClamshellTimedOut:       evaluation.ClamshellTimedOut,
		ThermalSuppressed:       evaluation.ThermalSuppressed,
		BatteryGuard:            state.BatteryGuardEnabled,
		BatteryGuardThreshold:   domain.EffectiveBatteryGuardThreshold(state),
		LidSupport:              state.LidSupportEnabled,
		LidSessionActive:        lidSessionActive,
		DisplayAwake:            state.DisplayAwakeEnabled,
		AutomationsACOnly:       state.AutomationsACOnly,
		ClamshellTimeoutMinutes: domain.EffectiveClamshellTimeoutMinutes(state),
		SnoozedUntil:            snoozedUntil,
		Requests:                append([]domain.Lease{}, evaluation.Requests...),
		Rules:                   rules,
		RecoveryPending:         (state.SleepDisabledBaseline != nil && !evaluation.Effective) || state.LegacyAssertionPID != nil || state.RecoveryWarning != "",
		RecoveryWarning:         state.RecoveryWarning,
	}
}

func (c *CLI) verify(ctx context.Context) error {
	state, err := c.coordinator.Read()
	if err != nil {
		return err
	}
	evaluation, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	status := statusFrom(state, evaluation)
	fmt.Fprintln(c.stdout, "Awake System Sleep Verification:")
	if status.Active {
		fmt.Fprintln(c.stdout, "  Status: ACTIVE (system is currently prevented from sleeping)")
	} else {
		fmt.Fprintln(c.stdout, "  Status: INACTIVE (normal system sleep behavior)")
	}
	if cp, ok := c.identity.(platform.CapabilityProvider); ok {
		caps := cp.Capabilities()
		fmt.Fprintf(c.stdout, "  Platform: %s (Idle Engine: %s)\n", caps.OS, caps.IdleEngine)
		fmt.Fprintf(c.stdout, "  Lid-Closed Support: %v (%s)\n", caps.LidSupportSupported, caps.LidSupportMethod)
		fmt.Fprintf(c.stdout, "  Display Awake Support: %v | Battery Guard Support: %v\n", caps.DisplayAwakeSupported, caps.BatterySupported)
	} else {
		fmt.Fprintln(c.stdout, "  Native Engine: /usr/bin/caffeinate (runs without root or sudo permissions)")
	}
	fmt.Fprintf(c.stdout, "  Active Requests: %d\n", len(status.Requests))
	for _, req := range status.Requests {
		fmt.Fprintf(c.stdout, "    - %s (%s)\n", req.Reason, req.Source)
	}
	fmt.Fprintf(c.stdout, "  Active Rules: %d\n", len(status.Rules))
	return nil
}

func (c *CLI) printEvaluation(evaluation domain.Evaluation) {
	if evaluation.ThermalSuppressed {
		fmt.Fprintln(c.stdout, "Awake request saved; Thermal Guard is suppressing sleep prevention while Mac temperature is high.")
		return
	}
	if evaluation.BatterySuppressed {
		fmt.Fprintln(c.stdout, "Awake request saved; Battery Guard is suppressing sleep prevention until charging resumes or battery rises above 20%.")
		return
	}
	if evaluation.ClamshellTimedOut {
		fmt.Fprintln(c.stdout, "Awake request saved; Backpack protection has paused sleep prevention after 2 hours with lid closed on battery.")
		return
	}
	if evaluation.Effective {
		fmt.Fprintln(c.stdout, "Awake is active.")
	} else {
		fmt.Fprintln(c.stdout, "Awake is inactive.")
	}
}

func (c *CLI) printStatus(status Status) {
	if status.ThermalSuppressed {
		fmt.Fprintln(c.stdout, "Status: Paused by Thermal Guard (Mac temperature is high)")
	} else if status.BatterySuppressed {
		fmt.Fprintf(c.stdout, "Status: Suppressed by Battery Guard (below %d%%)\n", status.BatteryGuardThreshold)
	} else if status.ClamshellTimedOut {
		fmt.Fprintf(c.stdout, "Status: Paused by Backpack Clamshell %s timeout (on battery)\n", formatTimeoutMinutes(status.ClamshellTimeoutMinutes))
	} else if status.Active {
		fmt.Fprintln(c.stdout, "Status: Active")
	} else {
		fmt.Fprintln(c.stdout, "Status: Inactive")
	}
	for _, request := range status.Requests {
		reason := request.Reason
		if reason == "" {
			reason = string(request.Source)
		}
		fmt.Fprintf(c.stdout, "  • %s\n", reason)
	}
	if status.RecoveryPending {
		fmt.Fprintln(c.stdout, "Recovery: a system sleep setting needs reconciliation")
		if status.RecoveryWarning != "" {
			fmt.Fprintf(c.stdout, "  %s\n", status.RecoveryWarning)
		}
	}
}

func (c *CLI) help() {
	fmt.Fprintln(c.stdout, "Awake — local sleep prevention")
	fmt.Fprintln(c.stdout, "  awake on [duration] [--owner-pid PID] [--lid-session]")
	fmt.Fprintln(c.stdout, "  awake off")
	fmt.Fprintln(c.stdout, "  awake status [--json]")
	fmt.Fprintln(c.stdout, "  awake run <command> [args...]")
	fmt.Fprintln(c.stdout, "  awake hold <id> [--ttl <duration>]")
	fmt.Fprintln(c.stdout, "  awake release <id> [--json]")
	fmt.Fprintln(c.stdout, "  awake snooze [duration|off] [--json]")
	fmt.Fprintln(c.stdout, "  awake mcp")
	fmt.Fprintln(c.stdout, "  awake hooks install|uninstall|status claude-code")
	fmt.Fprintln(c.stdout, "  awake tick [--automation-owner-pid PID] [--bundle-id ID ...]")
	fmt.Fprintln(c.stdout, "  awake rule app|process|mode|enable|disable|remove ... [--json]")
	fmt.Fprintln(c.stdout, "  awake set battery-guard|lid-support|display-awake|automations-ac-only|battery-threshold|clamshell-timeout <value> [--json]")
	fmt.Fprintln(c.stdout, "  awake verify")
	fmt.Fprintln(c.stdout, "  awake doctor [--json]")
	fmt.Fprintln(c.stdout, "  awake history [--limit N] [--json]")
	fmt.Fprintln(c.stdout, "  awake setup")
	fmt.Fprintln(c.stdout, "  awake recover")
}

func formatTimeoutMinutes(minutes int) string {
	if minutes <= 0 {
		return "unlimited"
	}
	if minutes%60 == 0 {
		hours := minutes / 60
		if hours == 1 {
			return "1-hour"
		}
		return fmt.Sprintf("%d-hour", hours)
	}
	return fmt.Sprintf("%d-minute", minutes)
}

func containsString(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func parsePID(value string) (int, error) {
	pid, err := strconv.Atoi(value)
	if err != nil || pid <= 1 {
		return 0, fmt.Errorf("PID must be a positive process identifier")
	}
	return pid, nil
}

func parseBoolFlag(value string) (bool, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "true", "1", "yes":
		return true, nil
	case "false", "0", "no":
		return false, nil
	default:
		return false, fmt.Errorf("expected true or false, got %q", value)
	}
}

func validProcessName(value string) bool {
	if value == "" || value != strings.TrimSpace(value) || filepath.Base(value) != value || value == "." || value == ".." || strings.ContainsAny(value, "/\\\x00\n\r\t") {
		return false
	}
	for _, char := range value {
		if !(char >= 'a' && char <= 'z' || char >= 'A' && char <= 'Z' || char >= '0' && char <= '9' || strings.ContainsRune("._+- ()", char)) {
			return false
		}
	}
	return true
}

func parseWeekdays(value string) ([]time.Weekday, error) {
	weekdayMap := map[string]time.Weekday{
		"sun": time.Sunday,
		"mon": time.Monday,
		"tue": time.Tuesday,
		"wed": time.Wednesday,
		"thu": time.Thursday,
		"fri": time.Friday,
		"sat": time.Saturday,
	}
	parts := strings.Split(value, ",")
	days := make([]time.Weekday, 0, len(parts))
	seen := make(map[time.Weekday]bool)
	for _, part := range parts {
		cleaned := strings.ToLower(strings.TrimSpace(part))
		if cleaned == "" {
			continue
		}
		day, ok := weekdayMap[cleaned]
		if !ok || seen[day] {
			return nil, fmt.Errorf("invalid or duplicate weekday %q", strings.TrimSpace(part))
		}
		seen[day] = true
		days = append(days, day)
	}
	if len(days) == 0 {
		return nil, fmt.Errorf("at least one valid weekday is required")
	}
	return days, nil
}

func parseClockTime(value string) (int, error) {
	parsed, err := time.Parse("15:04", strings.TrimSpace(value))
	if err != nil {
		return 0, fmt.Errorf("time must use 24-hour HH:MM format: %w", err)
	}
	return parsed.Hour()*60 + parsed.Minute(), nil
}

func (c *CLI) hold(ctx context.Context, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: awake hold <id> [--ttl <duration>]")
	}
	id := strings.TrimSpace(args[0])
	if id == "" || strings.ContainsAny(id, "\x00\n\r\t") {
		return fmt.Errorf("invalid hold id %q", args[0])
	}
	ttl := 30 * time.Minute
	if len(args) > 1 {
		if len(args) != 3 || args[1] != "--ttl" {
			return fmt.Errorf("usage: awake hold <id> [--ttl <duration>]")
		}
		parsed, err := ParseDuration(args[2])
		if err != nil || parsed <= 0 {
			return fmt.Errorf("invalid ttl duration: %w", err)
		}
		ttl = parsed
	}
	now := c.now()
	lease := domain.Lease{
		ID:        "hold:" + id,
		Source:    domain.SourceCommand,
		Reason:    "Agent hold: " + id,
		ExpiresAt: now.Add(ttl),
	}
	if err := c.coordinator.AddLease(ctx, lease); err != nil {
		_ = c.coordinator.Release(ctx, lease.ID)
		if err := c.coordinator.AddLease(ctx, lease); err != nil {
			return err
		}
	}
	_, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	fmt.Fprintf(c.stdout, "Holding sleep prevention for %q (ttl %v)\n", id, ttl)
	return nil
}

func (c *CLI) release(ctx context.Context, args []string) error {
	jsonOutput := false
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
		} else {
			filtered = append(filtered, arg)
		}
	}
	if len(filtered) != 1 {
		return fmt.Errorf("usage: awake release <id> [--json]")
	}
	id := strings.TrimSpace(filtered[0])
	if id == "" || strings.ContainsAny(id, "\x00\n\r\t") {
		return fmt.Errorf("invalid release id %q", filtered[0])
	}
	targetID := id
	if !strings.HasPrefix(targetID, "hold:") && !strings.HasPrefix(targetID, "run:") {
		targetID = "hold:" + id
	}
	if err := c.coordinator.Release(ctx, targetID); err != nil {
		return err
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	fmt.Fprintf(c.stdout, "Released sleep prevention for %q\n", id)
	return nil
}

func (c *CLI) snooze(ctx context.Context, args []string) error {
	jsonOutput := false
	filtered := make([]string, 0, len(args))
	for _, arg := range args {
		if arg == "--json" {
			jsonOutput = true
		} else {
			filtered = append(filtered, arg)
		}
	}
	if len(filtered) > 1 {
		return fmt.Errorf("usage: awake snooze [duration|off] [--json]")
	}
	duration := 30 * time.Minute
	if len(filtered) == 1 {
		val := strings.ToLower(strings.TrimSpace(filtered[0]))
		if val == "off" || val == "0" || val == "clear" {
			duration = 0
		} else {
			parsed, err := ParseDuration(val)
			if err != nil || parsed <= 0 {
				return fmt.Errorf("invalid snooze duration %q", filtered[0])
			}
			duration = parsed
		}
	}
	if err := c.coordinator.Snooze(ctx, duration); err != nil {
		return err
	}
	result, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	if jsonOutput {
		return c.writeStatusJSON(result)
	}
	if duration == 0 {
		fmt.Fprintln(c.stdout, "Automations snooze cleared.")
	} else {
		fmt.Fprintf(c.stdout, "Automations snoozed for %v.\n", duration)
	}
	return nil
}

func newLeaseID() (string, error) {
	var bytes [16]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return "", fmt.Errorf("create request ID: %w", err)
	}
	return "run:" + hex.EncodeToString(bytes[:]), nil
}
