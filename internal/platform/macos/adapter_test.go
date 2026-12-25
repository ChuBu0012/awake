package macos

import (
	"context"
	"reflect"
	"strings"
	"syscall"
	"testing"

	"awake/internal/domain"
)

func TestReadPowerParsesACAndBatteryPercentage(t *testing.T) {
	runner := &fakeRunner{output: []byte("Now drawing from 'AC Power'\n -InternalBattery-0 (id=123)\t92%; charged; 0:00 remaining\n")}
	adapter := NewWithRunner(runner)

	got, err := adapter.ReadPower(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !got.OnAC || got.BatteryPercent != 92 {
		t.Fatalf("power state = %#v, want AC at 92%%", got)
	}
	if runner.path != "/usr/bin/pmset" || !reflect.DeepEqual(runner.args, []string{"-g", "batt"}) {
		t.Fatalf("power command = %s %#v", runner.path, runner.args)
	}
}

func TestReadPowerMarksUnknownBatteryPercentage(t *testing.T) {
	runner := &fakeRunner{output: []byte("Now drawing from 'Battery Power'\n")}
	adapter := NewWithRunner(runner)

	got, err := adapter.ReadPower(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.OnAC || got.BatteryKnown {
		t.Fatalf("unknown battery percentage = %#v, want battery source and unknown percentage", got)
	}
}

func TestSetSleepDisabledUsesOnlyAllowedSudoCommand(t *testing.T) {
	runner := &fakeRunner{}
	adapter := NewWithRunner(runner)
	if err := adapter.SetSleepDisabled(context.Background(), true); err != nil {
		t.Fatal(err)
	}
	want := []string{"-n", "/usr/bin/pmset", "-a", "disablesleep", "1"}
	if runner.path != "/usr/bin/sudo" || !reflect.DeepEqual(runner.args, want) {
		t.Fatalf("privileged command = %s %#v, want sudo with narrow pmset args", runner.path, runner.args)
	}
}

func TestSetSleepDisabledUsesZeroForRestore(t *testing.T) {
	runner := &fakeRunner{}
	adapter := NewWithRunner(runner)
	if err := adapter.SetSleepDisabled(context.Background(), false); err != nil {
		t.Fatal(err)
	}
	want := []string{"-n", "/usr/bin/pmset", "-a", "disablesleep", "0"}
	if !reflect.DeepEqual(runner.args, want) {
		t.Fatalf("restore command args = %#v, want %#v", runner.args, want)
	}
}

func TestStopAssertionSignalsOnlyVerifiedCaffeinateProcess(t *testing.T) {
	runner := &fakeRunner{responses: map[string][]byte{
		"/bin/ps -p 812 -o pid=,lstart=,comm=": []byte("  812 Fri Nov 20 10:00:00 2026 /usr/bin/caffeinate\n"),
		"/usr/sbin/sysctl -n kern.boottime":    []byte("{ sec = 1763650800, usec = 0 }\n"),
	}}
	var signaledPID int
	var signaled syscall.Signal
	adapter := NewWithRunnerAndSignaler(runner, func(pid int, signal syscall.Signal) error {
		signaledPID, signaled = pid, signal
		return nil
	})
	err := adapter.StopAssertion(domain.ProcessID{PID: 812, StartTime: "Fri Nov 20 10:00:00 2026", BootID: "{ sec = 1763650800, usec = 0 }"})
	if err != nil {
		t.Fatal(err)
	}
	if signaledPID != 812 || signaled != syscall.SIGTERM {
		t.Fatalf("signal target = %d %v, want validated caffeinate PID 812", signaledPID, signaled)
	}
}

func TestStopAssertionNeverSignalsAnUnrelatedPID(t *testing.T) {
	runner := &fakeRunner{responses: map[string][]byte{
		"/bin/ps -p 812 -o pid=,lstart=,comm=": []byte("  812 Fri Nov 20 10:00:00 2026 /Applications/Other.app/Contents/MacOS/Other\n"),
		"/usr/sbin/sysctl -n kern.boottime":    []byte("boot\n"),
	}}
	signaled := false
	adapter := NewWithRunnerAndSignaler(runner, func(int, syscall.Signal) error { signaled = true; return nil })
	err := adapter.StopAssertion(domain.ProcessID{PID: 812, StartTime: "Fri Nov 20 10:00:00 2026", BootID: "boot"})
	if err == nil || signaled {
		t.Fatalf("unrelated PID stop error = %v; signaled = %v", err, signaled)
	}
}

func TestProcessIdentityCachesBootIDAndParsesSpacesInPath(t *testing.T) {
	runner := &fakeRunner{responses: map[string][]byte{
		"/bin/ps -p 501 -o pid=,lstart=,comm=": []byte("  501 Mon Dec  5 09:05:01 2026 /Applications/Visual Studio Code.app/Contents/MacOS/Code Helper (Renderer)\n"),
		"/usr/sbin/sysctl -n kern.boottime":    []byte("{ sec = 1763650800, usec = 0 }\n"),
	}}
	adapter := NewWithRunner(runner)

	id1, name1, err := adapter.ProcessIdentity(context.Background(), 501)
	if err != nil {
		t.Fatal(err)
	}
	if name1 != "Code Helper (Renderer)" || id1.StartTime != "Mon Dec 5 09:05:01 2026" {
		t.Fatalf("unexpected identity: id=%+v name=%q", id1, name1)
	}

	if _, _, err := adapter.ProcessIdentity(context.Background(), 501); err != nil {
		t.Fatal(err)
	}
	if runner.callCounts["/usr/sbin/sysctl -n kern.boottime"] != 1 {
		t.Fatalf("expected sysctl boottime to be cached after 1 call, got %d", runner.callCounts["/usr/sbin/sysctl -n kern.boottime"])
	}
}

func TestProcessesAliveBatchesMultiplePIDsInSinglePSCall(t *testing.T) {
	runner := &fakeRunner{responses: map[string][]byte{
		"/bin/ps -p 101,102,103 -o pid=,lstart=,comm=": []byte(
			"  101 Fri Nov 20 10:00:00 2026 /usr/bin/caffeinate\n" +
				"  102 Mon Dec  5 09:05:01 2026 /Applications/Visual Studio Code.app/Contents/MacOS/Code Helper\n",
		),
		"/usr/sbin/sysctl -n kern.boottime": []byte("boot-1\n"),
	}}
	adapter := NewWithRunner(runner)
	ids := []domain.ProcessID{
		{PID: 101, StartTime: "Fri Nov 20 10:00:00 2026", BootID: "boot-1"},
		{PID: 102, StartTime: "Mon Dec 5 09:05:01 2026", BootID: "boot-1"},
		{PID: 103, StartTime: "Fri Nov 20 10:00:00 2026", BootID: "boot-1"}, // dead
	}

	got := adapter.ProcessesAlive(context.Background(), ids)
	if !got[ids[0]] || !got[ids[1]] || got[ids[2]] {
		t.Fatalf("unexpected batched liveness result: %#v", got)
	}
	if runner.callCounts["/bin/ps -p 101,102,103 -o pid=,lstart=,comm="] != 1 {
		t.Fatalf("expected exactly 1 batched ps call, got %#v", runner.callCounts)
	}
}

func TestNativeBootIDReadsWithoutSubprocess(t *testing.T) {
	runner := &fakeRunner{}
	adapter := &Adapter{runner: runner, signal: syscall.Kill, useNativeBootID: true}
	bootID, err := adapter.readBootID(context.Background())
	if err != nil {
		t.Fatalf("native readBootID failed: %v", err)
	}
	if !strings.HasPrefix(bootID, "{ sec = ") || !strings.HasSuffix(bootID, " }") {
		t.Fatalf("unexpected native bootID format: %q", bootID)
	}
	if len(runner.callCounts) != 0 {
		t.Fatalf("native readBootID unexpectedly invoked subprocesses: %#v", runner.callCounts)
	}
}

type fakeRunner struct {
	path       string
	args       []string
	output     []byte
	err        error
	responses  map[string][]byte
	callCounts map[string]int
}

func (f *fakeRunner) Run(_ context.Context, path string, args ...string) ([]byte, error) {
	f.path = path
	f.args = append([]string(nil), args...)
	key := path + " " + strings.Join(args, " ")
	if f.callCounts == nil {
		f.callCounts = make(map[string]int)
	}
	f.callCounts[key]++
	if output, ok := f.responses[key]; ok {
		return output, f.err
	}
	return f.output, f.err
}
