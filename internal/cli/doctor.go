package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"awake/internal/domain"
	"awake/internal/platform"
	"awake/internal/store"
)

type DoctorCheck struct {
	Name   string `json:"name"`
	OK     bool   `json:"ok"`
	Detail string `json:"detail"`
}

type DoctorReport struct {
	OS           string                 `json:"os"`
	Arch         string                 `json:"arch"`
	Capabilities *platform.Capabilities `json:"capabilities,omitempty"`
	Status       Status                 `json:"status"`
	HistoryCount int                    `json:"history_count"`
	Checks       []DoctorCheck          `json:"checks"`
}

func (c *CLI) doctor(ctx context.Context, args []string) error {
	jsonOutput := len(args) == 1 && args[0] == "--json"
	if len(args) != 0 && !jsonOutput {
		return fmt.Errorf("usage: awake doctor [--json]")
	}
	eval, err := c.coordinator.Tick(ctx)
	if err != nil {
		return err
	}
	state, err := c.coordinator.Read()
	if err != nil {
		return err
	}
	st := statusFrom(state, eval)
	history, _ := c.coordinator.History(0)

	report := DoctorReport{
		OS:           runtime.GOOS,
		Arch:         runtime.GOARCH,
		Status:       st,
		HistoryCount: len(history),
	}
	if cp, ok := c.identity.(platform.CapabilityProvider); ok {
		caps := cp.Capabilities()
		report.Capabilities = &caps
	}

	report.Checks = append(report.Checks, DoctorCheck{
		Name:   "State store",
		OK:     true,
		Detail: fmt.Sprintf("schema v%d (%d active requests, %d rules)", state.SchemaVersion, len(st.Requests), len(st.Rules)),
	})
	report.Checks = append(report.Checks, DoctorCheck{
		Name:   "Recovery journal",
		OK:     !st.RecoveryPending,
		Detail: doctorRecoveryDetail(st),
	})
	report.Checks = append(report.Checks, DoctorCheck{
		Name:   "Safety guards",
		OK:     true,
		Detail: fmt.Sprintf("Battery Guard %v (%d%%), Clamshell limit %s", st.BatteryGuard, st.BatteryGuardThreshold, formatTimeoutMinutes(st.ClamshellTimeoutMinutes)),
	})
	if report.Capabilities != nil {
		report.Checks = append(report.Checks, DoctorCheck{
			Name:   "Platform engine",
			OK:     true,
			Detail: fmt.Sprintf("%s (lid-closed: %v)", report.Capabilities.IdleEngine, report.Capabilities.LidSupportSupported),
		})
	}

	if jsonOutput {
		enc := json.NewEncoder(c.stdout)
		enc.SetEscapeHTML(true)
		return enc.Encode(report)
	}

	fmt.Fprintf(c.stdout, "Awake Doctor (%s/%s)\n", report.OS, report.Arch)
	for _, check := range report.Checks {
		mark := "✓"
		if !check.OK {
			mark = "!"
		}
		fmt.Fprintf(c.stdout, "  [%s] %s: %s\n", mark, check.Name, check.Detail)
	}
	fmt.Fprintf(c.stdout, "  [i] Recorded transitions in history: %d\n", report.HistoryCount)
	return nil
}

func doctorRecoveryDetail(st Status) string {
	if !st.RecoveryPending {
		return "clean (no pending sleep recovery)"
	}
	if st.RecoveryWarning != "" {
		return st.RecoveryWarning
	}
	return "recovery pending — run 'awake recover'"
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
				return fmt.Errorf("--limit must be a non-negative integer")
			}
			limit = n
			i++
		default:
			return fmt.Errorf("usage: awake history [--limit N] [--json]")
		}
	}
	events, err := c.coordinator.History(limit)
	if err != nil {
		return err
	}
	if events == nil {
		events = []store.HistoryEvent{}
	}
	if jsonOutput {
		enc := json.NewEncoder(c.stdout)
		enc.SetEscapeHTML(true)
		return enc.Encode(events)
	}
	if len(events) == 0 {
		fmt.Fprintln(c.stdout, "No Awake history recorded yet.")
		return nil
	}
	for _, ev := range events {
		reason := strings.TrimSpace(ev.Reason)
		if reason != "" {
			fmt.Fprintf(c.stdout, "%s  %-16s  %s\n", ev.Timestamp.Local().Format("2006-01-02 15:04:05"), ev.Event, reason)
		} else {
			fmt.Fprintf(c.stdout, "%s  %s\n", ev.Timestamp.Local().Format("2006-01-02 15:04:05"), ev.Event)
		}
	}
	return nil
}

func formatEventReason(requests []domain.Lease) string {
	if len(requests) == 0 {
		return ""
	}
	reasons := make([]string, 0, len(requests))
	for _, req := range requests {
		if req.Reason != "" {
			reasons = append(reasons, req.Reason)
		} else if req.ID != "" {
			reasons = append(reasons, req.ID)
		}
	}
	return strings.Join(reasons, ", ")
}
