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

// HistoryEvent records a state transition in ~/.config/awake/history.jsonl.
type HistoryEvent struct {
	Timestamp time.Time `json:"timestamp"`
	Event     string    `json:"event"`
	Reason    string    `json:"reason,omitempty"`
}

func (s *Store) historyPath() string {
	return filepath.Join(s.dir, "history.jsonl")
}

// AppendHistory appends a transition event and trims the file to the newest 50 entries.
func (s *Store) AppendHistory(event HistoryEvent) error {
	if strings.TrimSpace(event.Event) == "" {
		return nil
	}
	if event.Timestamp.IsZero() {
		event.Timestamp = time.Now().UTC()
	}
	existing, _ := s.ReadHistory(0)
	existing = append(existing, event)
	if len(existing) > maxHistoryEntries {
		existing = existing[len(existing)-maxHistoryEntries:]
	}

	var buf strings.Builder
	for _, entry := range existing {
		line, err := json.Marshal(entry)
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

// ReadHistory returns recent history events ordered oldest-to-newest.
// If limit > 0, at most the newest `limit` entries are returned.
func (s *Store) ReadHistory(limit int) ([]HistoryEvent, error) {
	file, err := os.Open(s.historyPath())
	if errors.Is(err, os.ErrNotExist) {
		return []HistoryEvent{}, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()

	events := make([]HistoryEvent, 0, maxHistoryEntries)
	scanner := bufio.NewScanner(file)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var entry HistoryEvent
		if err := json.Unmarshal([]byte(line), &entry); err == nil && entry.Event != "" {
			events = append(events, entry)
		}
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	if limit > 0 && len(events) > limit {
		events = events[len(events)-limit:]
	}
	return events, nil
}
