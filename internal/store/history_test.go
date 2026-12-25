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
			Active:    true,
			Reason:    "Manual On",
		}); err != nil {
			t.Fatalf("append %d failed: %v", i, err)
		}
	}

	all, err := s.ReadHistory(0)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != maxHistoryEntries {
		t.Fatalf("expected %d history entries, got %d", maxHistoryEntries, len(all))
	}
	wantFirst := base.Add(15 * time.Minute)
	if !all[0].Timestamp.Equal(wantFirst) {
		t.Fatalf("oldest retained timestamp = %v, want %v", all[0].Timestamp, wantFirst)
	}

	latest5, err := s.ReadHistory(5)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest5) != 5 {
		t.Fatalf("expected 5 entries with limit=5, got %d", len(latest5))
	}
}
