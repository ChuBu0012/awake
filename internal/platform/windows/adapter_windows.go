//go:build windows

package windows

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"awake/internal/domain"
	"awake/internal/platform"
)

var (
	ErrLidUnsupported = errors.New("lid-closed sleep override is not supported on Windows in v1")

	kernel32                      = syscall.NewLazyDLL("kernel32.dll")
	procGetSystemPowerStatus      = kernel32.NewProc("GetSystemPowerStatus")
	procSetThreadExecutionState   = kernel32.NewProc("SetThreadExecutionState")
	procGetTickCount64            = kernel32.NewProc("GetTickCount64")
)

const (
	esContinuous     = 0x80000000
	esSystemRequired = 0x00000001
	esDisplayRequired = 0x00000002

	processQueryLimitedInformation = 0x1000
	processTerminate               = 0x0001
	stillActive                    = 259
	createNoWindow                 = 0x08000000
)

type systemPowerStatus struct {
	ACLineStatus        byte
	BatteryFlag         byte
	BatteryLifePercent  byte
	SystemStatusFlag    byte
	BatteryLifeTime     uint32
	BatteryFullLifeTime uint32
}

type Adapter struct{}

func New() *Adapter { return &Adapter{} }

func (a *Adapter) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		OS:                    "windows",
		IdleEngine:            "SetThreadExecutionState",
		LidSupportSupported:   false,
		LidSupportMethod:      "unsupported in v1 (idle prevention only)",
		BatterySupported:      true,
		DisplayAwakeSupported: true,
	}
}

func (a *Adapter) ReadPower(context.Context) (domain.PowerState, error) {
	var status systemPowerStatus
	r1, _, err := procGetSystemPowerStatus.Call(uintptr(unsafe.Pointer(&status)))
	if r1 == 0 {
		return domain.PowerState{}, fmt.Errorf("GetSystemPowerStatus: %w", err)
	}
	power := domain.PowerState{OnAC: status.ACLineStatus != 0}
	if status.BatteryLifePercent <= 100 {
		power.BatteryPercent = int(status.BatteryLifePercent)
		power.BatteryKnown = true
	}
	return power, nil
}

func (a *Adapter) Observe(context.Context) (domain.Observation, error) {
	return domain.Observation{}, nil
}

func (a *Adapter) ProcessIdentity(_ context.Context, pid int) (domain.ProcessID, string, error) {
	if pid <= 0 {
		return domain.ProcessID{}, "", fmt.Errorf("invalid process ID")
	}
	handle, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
	if err != nil {
		return domain.ProcessID{}, "", os.ErrProcessDone
	}
	defer syscall.CloseHandle(handle)

	var exitCode uint32
	if err := syscall.GetExitCodeProcess(handle, &exitCode); err != nil || exitCode != stillActive {
		return domain.ProcessID{}, "", os.ErrProcessDone
	}
	var creation, exit, kernel, user syscall.Filetime
	if err := syscall.GetProcessTimes(handle, &creation, &exit, &kernel, &user); err != nil {
		return domain.ProcessID{}, "", err
	}
	startTime := fmt.Sprintf("%d:%d", creation.HighDateTime, creation.LowDateTime)
	return domain.ProcessID{PID: pid, StartTime: startTime, BootID: "windows"}, "awake", nil
}

func (a *Adapter) ProcessAlive(id domain.ProcessID) bool {
	current, _, err := a.ProcessIdentity(context.Background(), id.PID)
	return err == nil && current.StartTime == id.StartTime && current.BootID == id.BootID
}

func (a *Adapter) StartAssertion(ctx context.Context, requestID string, owner *domain.ProcessID) (domain.ProcessID, error) {
	return a.StartAssertionWithDisplay(ctx, requestID, owner, false)
}

func (a *Adapter) StartAssertionWithDisplay(ctx context.Context, requestID string, owner *domain.ProcessID, keepDisplay bool) (domain.ProcessID, error) {
	if strings.TrimSpace(requestID) == "" {
		return domain.ProcessID{}, fmt.Errorf("assertion request ID is required")
	}
	exePath, err := os.Executable()
	if err != nil {
		return domain.ProcessID{}, fmt.Errorf("resolve awake executable: %w", err)
	}
	args := []string{"__win-hold"}
	if owner != nil && owner.PID > 0 {
		args = append(args, "--owner-pid", strconv.Itoa(owner.PID))
	}
	if keepDisplay {
		args = append(args, "--display")
	}
	cmd := exec.Command(exePath, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{CreationFlags: createNoWindow}
	cmd.Stdin = nil
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Start(); err != nil {
		return domain.ProcessID{}, fmt.Errorf("start Windows execution state worker: %w", err)
	}
	pid := cmd.Process.Pid
	for attempt := 0; attempt < 20; attempt++ {
		identity, _, idErr := a.ProcessIdentity(ctx, pid)
		if idErr == nil {
			_ = cmd.Process.Release()
			return identity, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = cmd.Process.Kill()
	_ = cmd.Process.Release()
	return domain.ProcessID{}, fmt.Errorf("Windows execution state worker did not start")
}

func (a *Adapter) StopAssertion(id domain.ProcessID) error {
	if id.PID <= 0 || id.StartTime == "" {
		return fmt.Errorf("refusing to terminate an incomplete process identity")
	}
	current, _, err := a.ProcessIdentity(context.Background(), id.PID)
	if err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return nil
		}
		return err
	}
	if current.StartTime != id.StartTime || current.BootID != id.BootID {
		return fmt.Errorf("refusing to terminate PID %d: process identity mismatch", id.PID)
	}
	handle, err := syscall.OpenProcess(processTerminate, false, uint32(id.PID))
	if err != nil {
		return nil
	}
	defer syscall.CloseHandle(handle)
	return syscall.TerminateProcess(handle, 0)
}

func (a *Adapter) ReadSleepDisabled(context.Context) (bool, error) {
	return false, ErrLidUnsupported
}

func (a *Adapter) SetSleepDisabled(context.Context, bool) error {
	return ErrLidUnsupported
}

// RunHoldWorker keeps SetThreadExecutionState active until ctx cancels or ownerPID exits.
func RunHoldWorker(ctx context.Context, ownerPID int, keepDisplay bool) error {
	flags := uintptr(esContinuous | esSystemRequired)
	if keepDisplay {
		flags |= esDisplayRequired
	}
	r1, _, err := procSetThreadExecutionState.Call(flags)
	if r1 == 0 {
		return fmt.Errorf("SetThreadExecutionState: %w", err)
	}
	defer procSetThreadExecutionState.Call(uintptr(esContinuous))

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()
	adapter := New()
	var ownerID domain.ProcessID
	if ownerPID > 0 {
		id, _, err := adapter.ProcessIdentity(ctx, ownerPID)
		if err != nil {
			return nil
		}
		ownerID = id
	}
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
			if ownerPID > 0 && !adapter.ProcessAlive(ownerID) {
				return nil
			}
		}
	}
}
