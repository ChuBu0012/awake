package store

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const maxHistoryEntries = 50

// HistoryEvent records a state transition in Awake's local ring buffer.
type HistoryEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Event     string    `json:"event"`
	Active    bool      `json:"active"`
	Reason    string    `json:"reason,omitempty"`
}

func (s *Store) historyPath() string {
	return filepath.Join(s.dir, "history.jsonl")
}

// AppendHistory appends a transition event and trims the log to the latest 50 entries.
func (s *Store) AppendHistory(event HistoryEvent) error {
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now()
	}
	existing, err := s.ReadHistory(0)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		existing = nil
	}
	existing = append(existing, event)
	if len(existing) > maxHistoryEntries {
		existing = existing[len(existing)-maxHistoryEntries:]
	}

	var buf strings.Builder
	for _, item := range existing {
		line, err := json.Marshal(item)
		if err != nil {
			continue
		}
		buf.Write(line)
		buf.WriteByte('\n')
	}

	tmp, err := os.CreateTemp(s.dir, ".history-*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.WriteString(buf.String()); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpPath, s.historyPath())
}

// ReadHistory returns recorded events in chronological order. If limit > 0, returns at most the latest limit entries.
func (s *Store) ReadHistory(limit int) ([]HistoryEvent, error) {
	file, err := os.Open(s.historyPath())
	if errors.Is(err, os.ErrNotExist) {
		return []HistoryEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()

	var events []HistoryEvent
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var ev HistoryEvent
		if err := json.Unmarshal([]byte(line), &ev); err == nil {
			events = append(events, ev)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	if events == nil {
		return []HistoryEvent{}, nil
	}
	return events, nil
}
