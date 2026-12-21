//go:build darwin

package macos

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"awake/internal/domain"
	"awake/internal/platform"
)

type Runner interface {
	Run(context.Context, string, ...string) ([]byte, error)
}

type Adapter struct {
	runner          Runner
	signal          func(int, syscall.Signal) error
	useNativeBootID bool

	bootMu sync.Mutex
	bootID string
}

func New() *Adapter {
	return &Adapter{runner: execRunner{}, signal: syscall.Kill, useNativeBootID: true}
}

func (a *Adapter) Capabilities() platform.Capabilities {
	return platform.Capabilities{
		OS:                    "darwin",
		IdleEngine:            "/usr/bin/caffeinate",
		LidSupportSupported:   true,
		LidSupportMethod:      "sudo /usr/bin/pmset -a disablesleep 0|1",
		BatterySupported:      true,
		DisplayAwakeSupported: true,
	}
}

func NewWithRunner(runner Runner) *Adapter {
	return NewWithRunnerAndSignaler(runner, syscall.Kill)
}

func NewWithRunnerAndSignaler(runner Runner, signal func(int, syscall.Signal) error) *Adapter {
	return &Adapter{runner: runner, signal: signal, useNativeBootID: false}
}

func (a *Adapter) ReadPower(ctx context.Context) (domain.PowerState, error) {
	output, err := a.runner.Run(ctx, "/usr/bin/pmset", "-g", "batt")
	if err != nil {
		return domain.PowerState{}, err
	}
	text := string(output)
	state := domain.PowerState{OnAC: strings.Contains(text, "AC Power")}
	match := batteryPercentage.FindStringSubmatch(text)
	if len(match) == 2 {
		percent, err := strconv.Atoi(match[1])
		if err != nil || percent < 0 || percent > 100 {
			return domain.PowerState{}, fmt.Errorf("invalid battery percentage reported by pmset")
		}
		state.BatteryPercent = percent
		state.BatteryKnown = true
	}
	return state, nil
}

func (a *Adapter) Observe(ctx context.Context) (domain.Observation, error) {
	processes, err := a.ObserveProcesses(ctx)
	if err != nil {
		return domain.Observation{}, err
	}
	lidClosed, _ := a.ReadLidClosed(ctx)
	return domain.Observation{
		Processes: processes,
		LidClosed: lidClosed,
		LidKnown:  true,
	}, nil
}

func (a *Adapter) ObserveProcesses(ctx context.Context) ([]domain.Process, error) {
	output, err := a.runner.Run(ctx, "/bin/ps", "-axo", "%cpu=,comm=")
	if err != nil {
		return nil, err
	}
	var processes []domain.Process
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) >= 2 {
			cpuVal, _ := strconv.ParseFloat(fields[0], 64)
			fullPath := strings.Join(fields[1:], " ")
			name := filepath.Base(fullPath)
			if name != "" {
				processes = append(processes, domain.Process{
					Name:       name,
					Path:       fullPath,
					CPUPercent: cpuVal,
				})
			}
		} else if len(fields) == 1 {
			name := filepath.Base(fields[0])
			if name != "" {
				processes = append(processes, domain.Process{Name: name, Path: fields[0]})
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return processes, nil
}

func (a *Adapter) ReadLidClosed(ctx context.Context) (bool, error) {
	ioregOut, err := a.runner.Run(ctx, "/usr/sbin/ioreg", "-r", "-k", "AppleClamshellState")
	if err != nil {
		return false, err
	}
	return strings.Contains(string(ioregOut), `"AppleClamshellState" = Yes`), nil
}

func (a *Adapter) readBootID(ctx context.Context) (string, error) {
	a.bootMu.Lock()
	if a.bootID != "" {
		id := a.bootID
		a.bootMu.Unlock()
		return id, nil
	}
	a.bootMu.Unlock()

	var id string
	if a.useNativeBootID {
		if raw, err := syscall.Sysctl("kern.boottime"); err == nil && len(raw) >= 12 {
			b := []byte(raw)
			sec := int64(binary.LittleEndian.Uint64(b[0:8]))
			usec := int32(binary.LittleEndian.Uint32(b[8:12]))
			if sec > 0 {
				id = fmt.Sprintf("{ sec = %d, usec = %d }", sec, usec)
			}
		}
	}
	if id == "" {
		bootOutput, err := a.runner.Run(ctx, "/usr/sbin/sysctl", "-n", "kern.boottime")
		if err != nil {
			return "", err
		}
		id = strings.TrimSpace(string(bootOutput))
		if id == "" {
			return "", fmt.Errorf("sysctl returned empty kern.boottime")
		}
	}

	a.bootMu.Lock()
	a.bootID = id
	a.bootMu.Unlock()
	return id, nil
}

type parsedProcess struct {
	pid       int
	startTime string
	name      string
}

// parsePSIdentityLines parses output from `ps -p <pids> -o pid=,lstart=,comm=`.
// BSD lstart always consists of 5 whitespace-separated tokens: Day Mon DD HH:MM:SS YYYY.
func parsePSIdentityLines(output []byte) map[int]parsedProcess {
	result := make(map[int]parsedProcess)
	scanner := bufio.NewScanner(strings.NewReader(string(output)))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var tokens [6]string
		rest := line
		ok := true
		for i := 0; i < 6; i++ {
			rest = strings.TrimLeft(rest, " \t")
			if rest == "" {
				ok = false
				break
			}
			idx := strings.IndexAny(rest, " \t")
			if idx < 0 {
				ok = false
				break
			}
			tokens[i] = rest[:idx]
			rest = rest[idx:]
		}
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(tokens[0])
		if err != nil || pid <= 0 {
			continue
		}
		comm := strings.TrimSpace(rest)
		name := filepath.Base(comm)
		if name == "" || name == "." {
			continue
		}
		startTime := strings.Join(tokens[1:6], " ")
		result[pid] = parsedProcess{pid: pid, startTime: startTime, name: name}
	}
	return result
}

func (a *Adapter) ProcessIdentity(ctx context.Context, pid int) (domain.ProcessID, string, error) {
	if pid <= 1 {
		return domain.ProcessID{}, "", fmt.Errorf("invalid process ID")
	}
	pidText := strconv.Itoa(pid)
	output, err := a.runner.Run(ctx, "/bin/ps", "-p", pidText, "-o", "pid=,lstart=,comm=")
	if err != nil {
		if strings.TrimSpace(string(output)) == "" {
			return domain.ProcessID{}, "", os.ErrProcessDone
		}
		return domain.ProcessID{}, "", err
	}
	parsed := parsePSIdentityLines(output)
	entry, ok := parsed[pid]
	if !ok {
		return domain.ProcessID{}, "", os.ErrProcessDone
	}
	bootID, err := a.readBootID(ctx)
	if err != nil {
		return domain.ProcessID{}, "", err
	}
	return domain.ProcessID{PID: pid, StartTime: entry.startTime, BootID: bootID}, entry.name, nil
}

func (a *Adapter) ProcessesAlive(ctx context.Context, ids []domain.ProcessID) map[domain.ProcessID]bool {
	alive := make(map[domain.ProcessID]bool, len(ids))
	if len(ids) == 0 {
		return alive
	}
	bootID, err := a.readBootID(ctx)
	if err != nil {
		return alive
	}
	seen := make(map[int]struct{}, len(ids))
	pidArgs := make([]string, 0, len(ids))
	for _, id := range ids {
		if id.PID <= 1 || id.StartTime == "" || id.BootID != bootID {
			continue
		}
		if _, dup := seen[id.PID]; !dup {
			seen[id.PID] = struct{}{}
			pidArgs = append(pidArgs, strconv.Itoa(id.PID))
		}
	}
	if len(pidArgs) == 0 {
		return alive
	}
	output, err := a.runner.Run(ctx, "/bin/ps", "-p", strings.Join(pidArgs, ","), "-o", "pid=,lstart=,comm=")
	if err != nil && strings.TrimSpace(string(output)) == "" {
		return alive
	}
	parsed := parsePSIdentityLines(output)
	for _, id := range ids {
		if entry, ok := parsed[id.PID]; ok && entry.startTime == id.StartTime && id.BootID == bootID {
			alive[id] = true
		}
	}
	return alive
}

func (a *Adapter) ProcessAlive(id domain.ProcessID) bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	current, _, err := a.ProcessIdentity(ctx, id.PID)
	return err == nil && current.StartTime == id.StartTime && current.BootID == id.BootID
}

func (a *Adapter) StartAssertion(ctx context.Context, requestID string, owner *domain.ProcessID) (domain.ProcessID, error) {
	return a.StartAssertionWithDisplay(ctx, requestID, owner, false)
}

func (a *Adapter) StartAssertionWithDisplay(ctx context.Context, requestID string, owner *domain.ProcessID, keepDisplay bool) (domain.ProcessID, error) {
	if strings.TrimSpace(requestID) == "" {
		return domain.ProcessID{}, fmt.Errorf("assertion request ID is required")
	}
	args := []string{"-i"}
	if keepDisplay {
		args = append(args, "-d")
	}
	if owner != nil {
		if owner.PID <= 1 || owner.StartTime == "" || owner.BootID == "" {
			return domain.ProcessID{}, fmt.Errorf("assertion owner identity is incomplete")
		}
		current, _, err := a.ProcessIdentity(ctx, owner.PID)
		if err != nil || current.StartTime != owner.StartTime || current.BootID != owner.BootID {
			return domain.ProcessID{}, fmt.Errorf("assertion owner process identity is stale")
		}
		args = append(args, "-w", strconv.Itoa(owner.PID))
	}
	command := exec.Command("/usr/bin/caffeinate", args...)
	command.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	command.Stdin = nil
	command.Stdout = nil
	command.Stderr = nil
	if err := command.Start(); err != nil {
		return domain.ProcessID{}, fmt.Errorf("start caffeinate assertion: %w", err)
	}
	processID := command.Process.Pid
	for attempt := 0; attempt < 20; attempt++ {
		identity, name, err := a.ProcessIdentity(ctx, processID)
		if err == nil && name == "caffeinate" {
			if err := command.Process.Release(); err != nil {
				return domain.ProcessID{}, fmt.Errorf("release caffeinate process handle: %w", err)
			}
			return identity, nil
		}
		time.Sleep(25 * time.Millisecond)
	}
	_ = command.Process.Kill()
	_ = command.Process.Release()
	return domain.ProcessID{}, fmt.Errorf("caffeinate process did not become observable")
}

func (a *Adapter) StopAssertion(id domain.ProcessID) error {
	if id.PID <= 1 || id.StartTime == "" || id.BootID == "" {
		return fmt.Errorf("refusing to signal an incomplete process identity")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	current, name, err := a.ProcessIdentity(ctx, id.PID)
	if err != nil {
		if errors.Is(err, os.ErrProcessDone) {
			return nil
		}
		return err
	}
	if name != "caffeinate" || current.StartTime != id.StartTime || current.BootID != id.BootID {
		return fmt.Errorf("refusing to signal PID %d: process identity does not match caffeinate", id.PID)
	}
	if err := a.signal(id.PID, syscall.SIGTERM); err != nil && !errors.Is(err, syscall.ESRCH) {
		return fmt.Errorf("stop caffeinate assertion: %w", err)
	}
	return nil
}

func (a *Adapter) ReadSleepDisabled(ctx context.Context) (bool, error) {
	output, err := a.runner.Run(ctx, "/usr/bin/pmset", "-g")
	if err != nil {
		return false, err
	}
	match := sleepDisabled.FindStringSubmatch(string(output))
	if len(match) != 2 {
		return false, fmt.Errorf("pmset did not report SleepDisabled")
	}
	return match[1] == "1", nil
}

func (a *Adapter) SetSleepDisabled(ctx context.Context, disabled bool) error {
	value := "0"
	if disabled {
		value = "1"
	}
	_, err := a.runner.Run(ctx, "/usr/bin/sudo", "-n", "/usr/bin/pmset", "-a", "disablesleep", value)
	return err
}

type execRunner struct{}

func (execRunner) Run(ctx context.Context, path string, args ...string) ([]byte, error) {
	command := exec.CommandContext(ctx, path, args...)
	output, err := command.CombinedOutput()
	if err != nil {
		return output, fmt.Errorf("%s %s: %w: %s", path, strings.Join(args, " "), err, strings.TrimSpace(string(output)))
	}
	return output, nil
}

var (
	batteryPercentage = regexp.MustCompile(`([0-9]{1,3})%`)
	sleepDisabled     = regexp.MustCompile(`(?m)^\s*SleepDisabled\s+([01])\s*$`)
)
