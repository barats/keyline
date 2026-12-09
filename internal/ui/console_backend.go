package ui

// The console backend: parses a command line, gates the dangerous ones
// (Product_Design §Safety; store.Settings.ConsoleBlockDangerous blocks
// outright, ConsoleGateConfirm asks), runs it against the session, and
// formats the reply redis-cli style.

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/barats/keyline/internal/redisdb"
	"github.com/egoist/mygo"
)

// parseConsoleLine splits a command line on whitespace, honoring double
// quotes around arguments.
func parseConsoleLine(line string) ([]string, error) {
	var args []string
	var cur strings.Builder
	inQuote := false
	hasArg := false
	for _, r := range line {
		switch {
		case r == '"':
			inQuote = !inQuote
			hasArg = true
		case r == ' ' && !inQuote:
			if cur.Len() > 0 || hasArg {
				args = append(args, cur.String())
				cur.Reset()
				hasArg = false
			}
		default:
			cur.WriteRune(r)
		}
	}
	if inQuote {
		return nil, errors.New("unclosed quote")
	}
	if cur.Len() > 0 || hasArg {
		args = append(args, cur.String())
	}
	if len(args) == 0 {
		return nil, errors.New("empty command")
	}
	return args, nil
}

// gateCommand reports whether the command is blocked by the console
// gates: the outright block when ConsoleBlockDangerous is set, and the
// always-on data-destroying gate otherwise (Product_Design §Safety:
// flush/shutdown/config never run silently).
func gateCommand(args []string, s *State) (string, bool) {
	verb := strings.ToUpper(args[0])
	always := map[string]bool{
		"FLUSHDB": true, "FLUSHALL": true, "SHUTDOWN": true,
		"DEBUG": true, "CONFIG": true,
	}
	if !always[verb] {
		return "", false
	}
	if s.settings.ConsoleBlockDangerous {
		return "Blocked — dangerous commands are disabled in Settings.", true
	}
	if s.settings.ConsoleGateConfirm {
		ok, err := mygoDialogConfirm(
			"Dangerous command", "Run "+strings.Join(args, " ")+"?",
			"This command can destroy data. The console asks every time; Settings can disable the ask or block these outright.",
			"Run")
		if err != nil || !ok {
			return "Canceled.", true
		}
	}
	return "", false
}

// RunConsole runs one console line on the active tab's session and
// appends the round-trip to that tab's scrollback. The network leg runs
// off-thread; the append posts back.
func (s *State) RunConsole(line string) {
	t := s.A()
	if t == nil {
		return
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	args, err := parseConsoleLine(line)
	if err != nil {
		s.appendConsole(line, err.Error(), true)
		return
	}
	if msg, blocked := gateCommand(args, s); blocked {
		s.appendConsole(line, msg, true)
		return
	}
	id := t.ProfileID
	sess := s.sessionFor(id)
	if sess == nil {
		s.appendConsole(line, "The connection is closed.", true)
		return
	}
	ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
	go func() {
		defer cancel()
		reply, err := sess.Do(ctx, toAny(args)...)
		s.Post(func() {
			if err != nil {
				s.appendConsole(line, err.Error(), true)
				return
			}
			s.appendConsole(line, formatReply(reply), false)
		})
	}()
}

// toAny widens the parsed strings for redis.Client.Do.
func toAny(args []string) []any {
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = a
	}
	return out
}

// appendConsole adds one round-trip to the active tab's scrollback.
func (s *State) appendConsole(cmd, reply string, isErr bool) {
	t := s.A()
	if t == nil {
		return
	}
	s.consoleSeq++
	lines := append(t.Lines().Get(), ConsoleLine{
		Seq: s.consoleSeq, Cmd: cmd, Reply: reply, IsErr: isErr,
	})
	if len(lines) > s.settings.ConsoleHistory {
		lines = lines[len(lines)-s.settings.ConsoleHistory:]
	}
	t.Lines().Set(lines)
}

// formatReply renders a raw reply the way redis-cli prints it.
func formatReply(v any) string {
	switch r := v.(type) {
	case nil:
		return "(nil)"
	case string:
		return "\"" + r + "\""
	case int64:
		return "(integer) " + strconv.FormatInt(r, 10)
	case []any:
		if len(r) == 0 {
			return "(empty array)"
		}
		out := make([]string, len(r))
		for i, item := range r {
			out[i] = fmt.Sprintf("%d) %s", i+1, formatReply(item))
		}
		return strings.Join(out, "\r\n")
	case map[any]any:
		if len(r) == 0 {
			return "(empty map)"
		}
		out := make([]string, 0, len(r))
		for k, item := range r {
			out = append(out, fmt.Sprintf("%s: %s", formatReply(k), formatReply(item)))
		}
		return strings.Join(out, "\r\n")
	case bool:
		if r {
			return "OK"
		}
		return "(error) false"
	case float64:
		return strconv.FormatFloat(r, 'f', -1, 64)
	case error:
		return "(error) " + r.Error()
	default:
		return fmt.Sprintf("%v", r)
	}
}

// mygoDialogConfirm shows the native confirm with destructive styling on
// the first button; it returns true when the destructive one was chosen.
func mygoDialogConfirm(title, message, detail, destructive string) (bool, error) {
	result, err := mygo.Dialog.Message(mygo.MessageOptions{
		Type:               mygo.MessageWarning,
		Title:              title,
		Message:            message,
		Detail:             detail,
		Buttons:            []string{destructive, "Cancel"},
		DefaultButton:      1,
		CancelButton:       1,
		DestructiveButtons: []int{0},
	})
	if err != nil {
		return false, err
	}
	return result.Button == 0, nil
}

var _ = redisdb.StatusDisconnected
