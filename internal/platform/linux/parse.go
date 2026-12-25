package linux

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"awake/internal/domain"
)

// parsePowerSupplyDir reads Linux /sys/class/power_supply entries into PowerState.
func parsePowerSupplyDir(baseDir string) (domain.PowerState, error) {
	entries, err := os.ReadDir(baseDir)
	if err != nil {
		return domain.PowerState{}, err
	}
	state := domain.PowerState{OnAC: true}
	sawMains := false
	sawBattery := false
	for _, entry := range entries {
		dir := filepath.Join(baseDir, entry.Name())
		kindBytes, err := os.ReadFile(filepath.Join(dir, "type"))
		if err != nil {
			continue
		}
		kind := strings.TrimSpace(string(kindBytes))
		switch kind {
		case "Mains":
			onlineBytes, err := os.ReadFile(filepath.Join(dir, "online"))
			if err == nil {
				sawMains = true
				if strings.TrimSpace(string(onlineBytes)) == "1" {
					state.OnAC = true
				} else if !sawBattery {
					state.OnAC = false
				}
			}
		case "Battery":
			sawBattery = true
			capBytes, err := os.ReadFile(filepath.Join(dir, "capacity"))
			if err == nil {
				if pct, convErr := strconv.Atoi(strings.TrimSpace(string(capBytes))); convErr == nil && pct >= 0 && pct <= 100 {
					state.BatteryPercent = pct
					state.BatteryKnown = true
				}
			}
			statusBytes, err := os.ReadFile(filepath.Join(dir, "status"))
			if err == nil && !sawMains {
				status := strings.TrimSpace(string(statusBytes))
				state.OnAC = (status == "Charging" || status == "Full" || status == "Not charging")
			}
		}
	}
	if sawMains {
		// Re-check Mains explicitly so an offline adapter overrides default OnAC=true.
		anyOnline := false
		for _, entry := range entries {
			dir := filepath.Join(baseDir, entry.Name())
			kindBytes, err := os.ReadFile(filepath.Join(dir, "type"))
			if err != nil || strings.TrimSpace(string(kindBytes)) != "Mains" {
				continue
			}
			onlineBytes, err := os.ReadFile(filepath.Join(dir, "online"))
			if err == nil && strings.TrimSpace(string(onlineBytes)) == "1" {
				anyOnline = true
				break
			}
		}
		state.OnAC = anyOnline
	}
	return state, nil
}

// parseLidStateText parses /proc/acpi/button/lid/*/state content (e.g. "state:      closed").
func parseLidStateText(content string) bool {
	return strings.Contains(strings.ToLower(content), "closed")
}

// parseProcStat extracts (comm, startTimeTicks) from a Linux /proc/<pid>/stat line.
func parseProcStat(line string) (string, string, bool) {
	openParen := strings.IndexByte(line, '(')
	closeParen := strings.LastIndexByte(line, ')')
	if openParen < 0 || closeParen <= openParen || closeParen+2 >= len(line) {
		return "", "", false
	}
	comm := line[openParen+1 : closeParen]
	fields := strings.Fields(line[closeParen+2:])
	// Field 22 in /proc/<pid>/stat is starttime; after "(comm) " field 3 is index 0, so field 22 is index 19.
	if len(fields) <= 19 {
		return "", "", false
	}
	return comm, fields[19], true
}
