package store

// Per-profile console history (Tech_Design §3, §7). The file is kept at
// 0600 because commands can carry sensitive values; a missing or
// malformed file degrades to an empty history instead of blocking
// startup.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const consoleHistoryVersion = 1

// ConsoleHistory maps a profile id to its commands, oldest first.
type ConsoleHistory struct {
	Version  int                 `json:"version"`
	Profiles map[string][]string `json:"profiles"`
}

// NewConsoleHistory returns an empty history document.
func NewConsoleHistory() *ConsoleHistory {
	return &ConsoleHistory{
		Version:  consoleHistoryVersion,
		Profiles: map[string][]string{},
	}
}

// DefaultConsoleHistoryPath returns the console_history.json path next to
// profiles.json.
func DefaultConsoleHistoryPath() (string, error) {
	return pathInAppDir("console_history.json")
}

// LoadConsoleHistory reads console_history.json. A missing file yields an
// empty history with no error. A malformed file or a newer schema version
// yields an empty history plus the error for the caller to log; the file
// is never rewritten on load.
func LoadConsoleHistory(path string) (*ConsoleHistory, error) {
	h := NewConsoleHistory()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return h, nil
		}
		return h, fmt.Errorf("store: read console history: %w", err)
	}
	var loaded ConsoleHistory
	if err := json.Unmarshal(data, &loaded); err != nil {
		return h, fmt.Errorf("store: parse %s: %w", path, err)
	}
	if loaded.Version > consoleHistoryVersion {
		return h, fmt.Errorf("%w: %s has version %d, this build supports up to %d",
			ErrNewerVersion, path, loaded.Version, consoleHistoryVersion)
	}
	if loaded.Profiles == nil {
		loaded.Profiles = map[string][]string{}
	}
	loaded.Version = consoleHistoryVersion
	return &loaded, nil
}

// SaveConsoleHistory writes console_history.json atomically at 0600.
func SaveConsoleHistory(path string, h *ConsoleHistory) error {
	if h == nil {
		h = NewConsoleHistory()
	}
	if h.Version == 0 {
		h.Version = consoleHistoryVersion
	}
	if h.Profiles == nil {
		h.Profiles = map[string][]string{}
	}
	data, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode console history: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// Entries returns a copy of one profile's history, oldest first.
func (h *ConsoleHistory) Entries(profileID string) []string {
	if h == nil || h.Profiles == nil {
		return nil
	}
	entries := h.Profiles[profileID]
	if len(entries) == 0 {
		return nil
	}
	out := make([]string, len(entries))
	copy(out, entries)
	return out
}

// Append adds a command to a profile's history, trimming the oldest
// entries beyond limit (when limit > 0). Blank commands are ignored.
func (h *ConsoleHistory) Append(profileID, command string, limit int) {
	if strings.TrimSpace(command) == "" {
		return
	}
	if h.Profiles == nil {
		h.Profiles = map[string][]string{}
	}
	entries := append(h.Profiles[profileID], command)
	if limit > 0 && len(entries) > limit {
		entries = append([]string(nil), entries[len(entries)-limit:]...)
	}
	h.Profiles[profileID] = entries
}

// Clear drops one profile's history.
func (h *ConsoleHistory) Clear(profileID string) {
	if h == nil || h.Profiles == nil {
		return
	}
	delete(h.Profiles, profileID)
}
