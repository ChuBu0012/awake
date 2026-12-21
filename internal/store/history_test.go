package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestHistoryRingBufferCapsAtFiftyEntries(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "awake"))
	if err != nil {
		t.Fatal(err)
	}
	base := time.Date(2026, time.December, 21, 10, 0, 0, 0, time.UTC)
	for i := 0; i < 65; i++ {
		if err := s.AppendHistory(HistoryEvent{
			Timestamp: base.Add(time.Duration(i) * time.Minute),
			Event:     "activated",
			Reason:    "test",
		}); err != nil {
			t.Fatalf("AppendHistory %d: %v", i, err)
		}
	}
	all, err := s.ReadHistory(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != maxHistoryEntries {
		t.Fatalf("expected %d capped history entries, got %d", maxHistoryEntries, len(all))
	}
	if !all[0].Timestamp.Equal(base.Add(15 * time.Minute)) {
		t.Fatalf("expected oldest kept entry to be #15, got %v", all[0].Timestamp)
	}

	recent, err := s.ReadHistory(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(recent) != 5 || !recent[4].Timestamp.Equal(base.Add(64*time.Minute)) {
		t.Fatalf("unexpected ReadHistory(5): %+v", recent)
	}
}
