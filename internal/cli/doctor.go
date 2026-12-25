package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"awake/internal/domain"
	"awake/internal/platform"
)

type DoctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // "ok", "warn", "info"
	Detail string `json:"detail"`
}

type DoctorReport struct {
	Platform string        `json:"platform"`
	Arch     string        `json:"arch"`
	Checks   []DoctorCheck `json:"checks"`
}

func (c *CLI) doctor(ctx context.Context, args []string) error {
	jsonOutput := len(args) == 1 && args[0] == "--json"
	if len(args) != 0 && !jsonOutput {
		return fmt.Errorf("usage: awake doctor [--json]")
	}

	report := DoctorReport{
		Platform: runtime.GOOS,
		Arch:     runtime.GOARCH,
	}

	// 1. Platform capabilities
	if cp, ok := c.identity.(platform.CapabilityProvider); ok {
		caps := cp.Capabilities()
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "platform",
			Status: "ok",
			Detail: fmt.Sprintf("%s (%s) — lid support: %v, display awake: %v", caps.OS, caps.IdleEngine, caps.LidSupportSupported, caps.DisplayAwakeSupported),
		})
	} else {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "platform",
			Status: "info",
			Detail: fmt.Sprintf("%s/%s", runtime.GOOS, runtime.GOARCH),
		})
	}

	// 2. State & recovery check
	state, err := c.coordinator.Read()
	if err != nil {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "state",
			Status: "warn",
			Detail: fmt.Sprintf("unable to read state: %v", err),
		})
	} else {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "state",
			Status: "ok",
			Detail: fmt.Sprintf("schema v%d — %d lease(s), %d rule(s), battery guard %v (%d%%)",
				state.SchemaVersion, len(state.Leases), len(state.Rules), state.BatteryGuardEnabled,
				domain.EffectiveBatteryGuardThreshold(state)),
		})
		if state.RecoveryWarning != "" {
			report.Checks = append(report.Checks, DoctorCheck{
				Name:   "recovery",
				Status: "warn",
				Detail: state.RecoveryWarning,
			})
		} else if state.SleepDisabledBaseline != nil && len(state.Leases) == 0 {
			report.Checks = append(report.Checks, DoctorCheck{
				Name:   "recovery",
				Status: "warn",
				Detail: "SleepDisabled recovery journal present with no active leases; run 'awake recover'",
			})
		} else {
			report.Checks = append(report.Checks, DoctorCheck{
				Name:   "recovery",
				Status: "ok",
				Detail: "no pending sleep-setting recovery",
			})
		}
	}

	// 3. macOS LaunchAgent & sudoers hints
	if runtime.GOOS == "darwin" {
		if home, err := os.UserHomeDir(); err == nil {
			plist := filepath.Join(home, "Library", "LaunchAgents", "app.awake.launcher.plist")
			if _, statErr := os.Stat(plist); statErr == nil {
				report.Checks = append(report.Checks, DoctorCheck{
					Name:   "launch_agent",
					Status: "ok",
					Detail: "Start at Login LaunchAgent installed",
				})
			} else {
				report.Checks = append(report.Checks, DoctorCheck{
					Name:   "launch_agent",
					Status: "info",
					Detail: "Start at Login not enabled",
				})
			}
		}
	}

	if jsonOutput {
		enc := json.NewEncoder(c.stdout)
		enc.SetEscapeHTML(true)
		return enc.Encode(report)
	}

	fmt.Fprintf(c.stdout, "Awake Doctor (%s/%s)\n", report.Platform, report.Arch)
	for _, check := range report.Checks {
		icon := "✓"
		if check.Status == "warn" {
			icon = "!"
		} else if check.Status == "info" {
			icon = "i"
		}
		fmt.Fprintf(c.stdout, "  [%s] %-14s %s\n", icon, check.Name, check.Detail)
	}
	return nil
}

func (c *CLI) history(_ context.Context, args []string) error {
	jsonOutput := false
	limit := 20
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--json":
			jsonOutput = true
		case "--limit":
			if i+1 >= len(args) {
				return fmt.Errorf("usage: awake history [--limit N] [--json]")
			}
			n, err := strconv.Atoi(args[i+1])
			if err != nil || n < 0 {
				return fmt.Errorf("invalid --limit value %q", args[i+1])
			}
			limit = n
			i++
		default:
			return fmt.Errorf("usage: awake history [--limit N] [--json]")
		}
	}

	events, err := c.coordinator.ReadHistory(limit)
	if err != nil {
		return err
	}
	if jsonOutput {
		enc := json.NewEncoder(c.stdout)
		enc.SetEscapeHTML(true)
		return enc.Encode(events)
	}
	if len(events) == 0 {
		fmt.Fprintln(c.stdout, "No Awake session history recorded yet.")
		return nil
	}
	for _, ev := range events {
		reason := ""
		if strings.TrimSpace(ev.Reason) != "" {
			reason = " — " + ev.Reason
		}
		fmt.Fprintf(c.stdout, "%s  %-16s%s\n", ev.Timestamp.Local().Format("2006-01-02 15:04:05"), ev.Event, reason)
	}
	return nil
}
