package ui

// The native confirms the value editors own: the large-value guard
// (ADR 0005) and the mode-switch discard.

import (
	"fmt"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/egoist/mygo"
)

// confirmLoadAnyway is the size guard's dialog: over the threshold,
// loading is the user's call.
func confirmLoadAnyway(name string, meta redisdb.ValueMeta) bool {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:          mygo.MessageWarning,
		Title:         "Large value",
		Message:       "Load " + name + " anyway?",
		Detail:        fmt.Sprintf("This %s reports %d bytes / %d elements, over the large-value threshold. Loading it may take a while.", meta.Type, meta.MemoryUsage, meta.Total),
		Buttons:       []string{"Load anyway", "Cancel"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && result.Button == 0
}

// confirmDiscardStringEdits guards the mode switch, which reloads the
// saved value and drops edits.
func confirmDiscardStringEdits(mode string) bool {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:          mygo.MessageWarning,
		Title:         "Switch view",
		Message:       "Switch to the " + mode + " view?",
		Detail:        "Switching views reloads the saved value; unsaved edits are discarded.",
		Buttons:       []string{"Switch", "Cancel"},
		DefaultButton: 1,
		CancelButton:  1,
	})
	return err == nil && result.Button == 0
}
