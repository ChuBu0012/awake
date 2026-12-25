package linux

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParsePowerSupplyDirACAndBattery(t *testing.T) {
	dir := t.TempDir()
	acDir := filepath.Join(dir, "AC0")
	batDir := filepath.Join(dir, "BAT0")
	if err := os.MkdirAll(acDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(batDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(acDir, "type"), []byte("Mains\n"), 0o644)
	_ = os.WriteFile(filepath.Join(acDir, "online"), []byte("0\n"), 0o644)
	_ = os.WriteFile(filepath.Join(batDir, "type"), []byte("Battery\n"), 0o644)
	_ = os.WriteFile(filepath.Join(batDir, "capacity"), []byte("42\n"), 0o644)
	_ = os.WriteFile(filepath.Join(batDir, "status"), []byte("Discharging\n"), 0o644)

	power, err := parsePowerSupplyDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if power.OnAC || !power.BatteryKnown || power.BatteryPercent != 42 {
		t.Fatalf("unexpected Linux power state: %+v", power)
	}
}

func TestParseLidStateText(t *testing.T) {
	if !parseLidStateText("state:      closed\n") {
		t.Fatal("expected closed lid to return true")
	}
	if parseLidStateText("state:      open\n") {
		t.Fatal("expected open lid to return false")
	}
}

func TestParseProcStatHandlesSpacesAndParensInComm(t *testing.T) {
	line := "1234 (Code Helper (1)) S 1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16 17 18 987654321 20 21"
	comm, start, ok := parseProcStat(line)
	if !ok || comm != "Code Helper (1)" || start != "987654321" {
		t.Fatalf("parseProcStat = (%q, %q, %v)", comm, start, ok)
	}
}
