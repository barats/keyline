package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Settings mirrors settings.json (Tech_Design §3). The 0.1 editor only
// reads them; the settings screen arrives at the shell milestone, but the
// plaintext-secrets toggle is live from milestone 1 because it guards the
// secret fallback.
type Settings struct {
	Theme                  string `json:"theme"`                    // light | dark | system
	ScanCount              int    `json:"scan_count"`               // SCAN COUNT
	LargeValueBytes        int64  `json:"large_value_bytes"`        // size guard, bytes
	LargeValueElements     int64  `json:"large_value_elements"`     // size guard, elements
	LoadedWindowCap        int    `json:"loaded_window_cap"`        // browser rows
	ConsoleGateConfirm     bool   `json:"console_gate_confirm"`     // typed confirm on dangerous commands
	ConsoleBlockDangerous  bool   `json:"console_block_dangerous"`  // block them outright
	ConfirmDelete          bool   `json:"confirm_delete"`           // key deletes confirm
	ConsoleHistory         int    `json:"console_history"`          // in-session entries
	ForbidPlaintextSecrets bool   `json:"forbid_plaintext_secrets"` // refuses the file fallback
}

// DefaultSettings returns the defaults from Tech_Design §3.
func DefaultSettings() Settings {
	return Settings{
		Theme:                  "system",
		ScanCount:              300,
		LargeValueBytes:        1 << 20,
		LargeValueElements:     10000,
		LoadedWindowCap:        200000,
		ConsoleGateConfirm:     true,
		ConsoleBlockDangerous:  false,
		ConfirmDelete:          true,
		ConsoleHistory:         500,
		ForbidPlaintextSecrets: false,
	}
}

// DefaultSettingsPath returns the settings.json path next to profiles.json.
func DefaultSettingsPath() (string, error) {
	return pathInAppDir("settings.json")
}

// LoadSettings reads settings.json, falling back to the defaults for a
// missing file and for individual fields left at zero values.
func LoadSettings(path string) (Settings, error) {
	s := DefaultSettings()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return s, nil
		}
		return s, fmt.Errorf("store: read settings: %w", err)
	}
	var loaded struct {
		Theme                  string `json:"theme"`
		ScanCount              int    `json:"scan_count"`
		LargeValueBytes        int64  `json:"large_value_bytes"`
		LargeValueElements     int64  `json:"large_value_elements"`
		LoadedWindowCap        int    `json:"loaded_window_cap"`
		ConsoleGateConfirm     *bool  `json:"console_gate_confirm"`
		ConsoleBlockDangerous  *bool  `json:"console_block_dangerous"`
		ConfirmDelete          *bool  `json:"confirm_delete"`
		ConsoleHistory         int    `json:"console_history"`
		ForbidPlaintextSecrets *bool  `json:"forbid_plaintext_secrets"`
	}
	if err := json.Unmarshal(data, &loaded); err != nil {
		return s, fmt.Errorf("store: parse %s: %w", path, err)
	}
	if loaded.Theme != "" {
		s.Theme = loaded.Theme
	}
	if loaded.ScanCount > 0 {
		s.ScanCount = loaded.ScanCount
	}
	if loaded.LargeValueBytes > 0 {
		s.LargeValueBytes = loaded.LargeValueBytes
	}
	if loaded.LargeValueElements > 0 {
		s.LargeValueElements = loaded.LargeValueElements
	}
	if loaded.LoadedWindowCap > 0 {
		s.LoadedWindowCap = loaded.LoadedWindowCap
	}
	if loaded.ConsoleHistory > 0 {
		s.ConsoleHistory = loaded.ConsoleHistory
	}
	if loaded.ConsoleGateConfirm != nil {
		s.ConsoleGateConfirm = *loaded.ConsoleGateConfirm
	}
	if loaded.ConsoleBlockDangerous != nil {
		s.ConsoleBlockDangerous = *loaded.ConsoleBlockDangerous
	}
	if loaded.ConfirmDelete != nil {
		s.ConfirmDelete = *loaded.ConfirmDelete
	}
	if loaded.ForbidPlaintextSecrets != nil {
		s.ForbidPlaintextSecrets = *loaded.ForbidPlaintextSecrets
	}
	return s, nil
}

// SaveSettings writes settings.json at 0600, atomically.
func SaveSettings(path string, s Settings) error {
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode settings: %w", err)
	}
	data = append(data, '\n')

	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("store: create %s: %w", dir, err)
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("store: write %s: %w", tmp, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("store: replace %s: %w", path, err)
	}
	return nil
}
