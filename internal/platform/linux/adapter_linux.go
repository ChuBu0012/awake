//go:build linux

package linux

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"awake/internal/domain"
	"awake/internal/platform"
)

var ErrLidUnsupported = errors.New("lid-closed sleep override is not supported on Linux in v1")

type Adapter struct {
	bootOnce sync.Once
	bootID   string
	bootErr  error
}

func New() *Adapter { return &Adapter{} }

func (a *Adapter) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		OS:                    "linux",
		IdleEngine:            "systemd-inhibit",
		LidSupportSupported:   false,
		LidSupportMethod:      "unsupported in v1 (idle inhibit only)",
		BatterySupported:      true,
		DisplayAwakeSupported: false,
	}
}

func (a *Adapter) readBootID() (string, error) {
	a.bootOnce.Do(func() {
		data, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
		if err != nil {
			a.bootErr = err
			return
		}
		a.bootID = strings.TrimSpace(string(data))
	})
	return a.bootID, a.bootErr
}

func (a *Adapter) ReadPower(context.Context) (domain.PowerState, error) {
	state, err := parsePowerSupplyDir("/sys/class/power_supply")
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.PowerState{OnAC: true, BatteryKnown: false}, nil
		}
		return domain.PowerState{}, err
	}
	return state, nil
}

func (a *Adapter) Observe(ctx context.Context) (domain.Observation, error) {
	procs, err := a.ObserveProcesses(ctx)
	if err != nil {
		return domain.Observation{}, err
	}
	lid, _ := a.ReadLidClosed(ctx)
	return domain.Observation{Processes: procs, LidClosed: lid, LidKnown: true}, nil
}

func (a *Adapter) ObserveProcesses(context.Context) ([]domain.Process, error) {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil, err
	}
	var processes []domain.Process
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		commBytes, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(commBytes))
		if name == "" {
			continue
		}
		exePath, _ := os.Readlink(filepath.Join("/proc", entry.Name(), "exe"))
		processes = append(processes, domain.Process{Name: name, Path: exePath})
	}
	return processes, nil
}

func (a *Adapter) ReadLidClosed(context.Context) (bool, error) {
	matches, err := filepath.Glob("/proc/acpi/button/lid/*/state")
	if err != nil || len(matches) == 0 {
		return false, nil
	}
	for _, path := range matches {
		data, err := os.ReadFile(path)
		if err == nil && parseLidStateText(string(data)) {
			return true, nil
		}
	}
	return false, nil
}

func (a *Adapter) ProcessIdentity(_ context.Context, pid int) (domain.ProcessID, string, error) {
	if pid <= 1 {
		return domain.ProcessID{}, "", fmt.Errorf("invalid process ID")
	}
	statBytes, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return domain.ProcessID{}, "", os.ErrProcessDone
		}
		return domain.ProcessID{}, "", err
	}
	comm, startTicks, ok := parseProcStat(string(statBytes))
	if !ok {
		return domain.ProcessID{}, "", os.ErrProcessDone
	}
	bootID, err := a.readBootID()
	if err != nil {
		return domain.ProcessID{}, "", err
	}
	return domain.ProcessID{PID: pid, StartTime: startTicks, BootID: bootID}, comm, nil
}

func (a *Adapter) ProcessAlive(id domain.ProcessID) bool {
	current, _, err := a.ProcessIdentity(context.Background(), id.PID)
	return err == nil && current.StartTime == id.StartTime && current.BootID == id.BootID
}

func (a *Adapter) StartAssertion(ctx context.Context, requestID string, _ *domain.ProcessID) (domain.ProcessID, error) {
	if strings.TrimSpace(requestID) == "" {
		return domain.ProcessID{}, fmt.Errorf("assertion request ID is required")
	}
	inhibitPath, err := exec.LookPath("systemd-inhibit")
	if err != nil {
		return domain.ProcessID{}, fmt.Errorf("systemd-inhibit not found (systemd-logind is required on Linux): %w", err)
	}
	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		sleepPath = "/bin/sleep"
	}
	cmd := exec.Command(inhibitPath, "--what=idle", "--who=Awake", "--why=Awake sleep prevention", "--mode=block", sleepPath, "infinity")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return domain.ProcessID{}, fmt.Errorf("start systemd-inhibit: %w", err)
	}
	pid := cmd.Process.Pid
	for attempt := 0; attempt < 20; attempt++ {
		identity, _, idErr := a.ProcessIdentity(ctx, pid)
		if idErr == nil {
			if err := cmd.Process.Release(); err != nil {
				return domain.ProcessID{}, fmt.Errorf("release systemd-inhibit handle: %w", err)
			}
			return identity, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Process.Release()
	return domain.ProcessID{}, fmt.Errorf("systemd-inhibit process did not become observable")
}

func (a *Adapter) StopAssertion(id domain.ProcessID) error {
	if id.PID <= 1 || id.StartTime == "" || id.BootID == "" {
		return fmt.Errorf("refusing to signal an incomplete process identity")
	}
	current, name, err := a.ProcessIdentity(context.Background(), id.PID)
	if err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return nil
		}
		return err
	}
	if !strings.Contains(name, "systemd-inhibit") && name != "sleep" {
		return fmt.Errorf("refusing to signal PID %d: process %q is not systemd-inhibit", id.PID, name)
	}
	if current.StartTime != id.StartTime || current.BootID != id.BootID {
		return fmt.Errorf("refusing to signal PID %d: process identity mismatch", id.PID)
	}
	if err := syscall.Kill(id.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("stop systemd-inhibit: %w", err)
	}
	return nil
}

func (a *Adapter) ReadSleepDisabled(context.Context) (bool, error) {
	return false, ErrLidUnsupported
}

func (a *Adapter) SetSleepDisabled(context.Context, bool) error {
	return ErrLidUnsupported
}
