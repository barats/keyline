package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

// settingsVersion is the schema version written to settings.json.
const settingsVersion = 2

// Settings mirrors settings.json (Tech_Design §3). Version 2 adds the
// remembered layout fields; version 1 files migrate on load.
type Settings struct {
	Version                int    `json:"version"`                  // schema version (2 from v0.2)
	Theme                  string `json:"theme"`                    // light | dark | system
	ScanCount              int    `json:"scan_count"`               // SCAN COUNT
	LargeValueBytes        int64  `json:"large_value_bytes"`        // size guard, bytes
	LargeValueElements     int64  `json:"large_value_elements"`     // size guard, elements
	LoadedWindowCap        int    `json:"loaded_window_cap"`        // browser rows
	ConsoleGateConfirm     bool   `json:"console_gate_confirm"`     // typed confirm on dangerous commands
	ConsoleBlockDangerous  bool   `json:"console_block_dangerous"`  // block them outright
	ConfirmDelete          bool   `json:"confirm_delete"`           // key deletes confirm
	ConsoleHistory         int    `json:"console_history"`          // persisted entries per profile
	ForbidPlaintextSecrets bool   `json:"forbid_plaintext_secrets"` // refuses the file fallback
	ConsoleHeight          int    `json:"console_height"`           // docked console height, px
	InspectorWidth         int    `json:"inspector_width"`          // inspector pane width, px
}

// DefaultSettings returns the defaults from Tech_Design §3.
func DefaultSettings() Settings {
	return Settings{
		Version:                settingsVersion,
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
		ConsoleHeight:          220,
		InspectorWidth:         380,
	}
}

// DefaultSettingsPath returns the settings.json path next to profiles.json.
func DefaultSettingsPath() (string, error) {
	return pathInAppDir("settings.json")
}

// LoadSettings reads settings.json, falling back to the defaults for a
// missing file and for individual fields left at zero values. A version 1
// file is backed up to settings.json.v1.bak, migrated to version 2 and
// rewritten; a newer version is refused.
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
		Version                int    `json:"version"`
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
		ConsoleHeight          int    `json:"console_height"`
		InspectorWidth         int    `json:"inspector_width"`
	}
	if err := json.Unmarshal(data, &loaded); err != nil {
		return s, fmt.Errorf("store: parse %s: %w", path, err)
	}
	if loaded.Version > settingsVersion {
		return s, fmt.Errorf("%w: %s has version %d, this build supports up to %d",
			ErrNewerVersion, path, loaded.Version, settingsVersion)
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
	if loaded.ConsoleHeight > 0 {
		s.ConsoleHeight = loaded.ConsoleHeight
	}
	if loaded.InspectorWidth > 0 {
		s.InspectorWidth = loaded.InspectorWidth
	}

	// Version 0 is a 0.1 file (written before versioning); both 0 and 1
	// are version 1 for backup naming.
	if loaded.Version < settingsVersion {
		old := max(loaded.Version, 1)
		if _, err := backupFile(path, old); err != nil {
			return s, fmt.Errorf("store: backup %s: %w", path, err)
		}
		if err := SaveSettings(path, s); err != nil {
			return s, fmt.Errorf("store: migrate %s: %w", path, err)
		}
	}
	return s, nil
}

// SaveSettings writes settings.json at 0600, atomically.
func SaveSettings(path string, s Settings) error {
	if s.Version == 0 {
		s.Version = settingsVersion
	}
	data, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return fmt.Errorf("store: encode settings: %w", err)
	}
	data = append(data, '\n')
	if err := writeFileAtomic(path, data, 0o600); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}
