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
	"github.com/barats/keyline/internal/store"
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
		case (r == ' ' || r == '\t' || r == '\r' || r == '\n') && !inQuote:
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

// dangerClass sorts the gated commands (Product_Design §Safety; ADR
// 0005): flush-class commands are confirmed by typing the command name
// and always ask; the rest ask behind the settings toggle with a
// destructive button.
type dangerClass int

const (
	dangerNone dangerClass = iota
	dangerFlush
	dangerConfirm
)

// dangerOf classifies a parsed command line. CONFIG counts as a whole —
// its SET subcommand is the dangerous one, and the gate keeps to verbs.
func dangerOf(args []string) (dangerClass, string) {
	verb := strings.ToUpper(args[0])
	switch verb {
	case "FLUSHDB", "FLUSHALL", "SHUTDOWN":
		return dangerFlush, verb
	case "DEBUG", "CONFIG":
		return dangerConfirm, verb
	}
	return dangerNone, ""
}

// RunConsole runs one console line on the active tab's session and
// appends the round-trip to that tab's scrollback. The network leg runs
// off-thread; the append posts back. Flush-class commands open the
// typed-confirmation gate (ADR 0005) instead of running.
func (s *State) RunConsole(line string) {
	t := s.A()
	if t == nil {
		return
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return
	}
	s.recordConsoleHistory(t.ProfileID, line)
	args, err := parseConsoleLine(line)
	if err != nil {
		s.appendTab(t.ProfileID, line, err.Error(), true)
		return
	}
	class, _ := dangerOf(args)
	if class != dangerNone && s.settings.ConsoleBlockDangerous {
		s.appendTab(t.ProfileID, line, "Blocked — dangerous commands are disabled in Settings.", true)
		return
	}
	switch class {
	case dangerFlush:
		// Flush-class confirms can never be disabled (ADR 0005).
		s.openConsoleGate(t.ProfileID, line, args)
		return
	case dangerConfirm:
		if s.settings.ConsoleGateConfirm {
			id := t.ProfileID
			s.AskConfirm(confirmRequest{
				Title:   "Dangerous command",
				Message: "Run " + strings.Join(args, " ") + "?",
				Detail:  "This command can destroy data. The console asks every time; Settings can disable the ask or block these outright.",
				Action:  "Run",
			}, func() {
				s.runConsoleArgs(id, line, args)
			}, func() {
				s.appendTab(id, line, "Canceled.", true)
			})
			return
		}
	}
	s.runConsoleArgs(t.ProfileID, line, args)
}

// recordConsoleHistory appends a submitted line to the tab's in-session
// history and persists it per profile (v0.2).
func (s *State) recordConsoleHistory(id, line string) {
	capN := s.settings.ConsoleHistory
	if t := s.Tab(id); t != nil {
		t.PushHistory(line, capN)
	}
	if s.consoleHist == nil {
		return
	}
	s.consoleHist.Append(id, line, capN)
	if s.cfg.ConsoleHistoryPath == "" {
		return
	}
	if err := store.SaveConsoleHistory(s.cfg.ConsoleHistoryPath, s.consoleHist); err != nil {
		s.logf("saving console history failed: %v", err)
	}
}

// consoleJob is one queued console command.
type consoleJob struct {
	id   string
	line string
	args []string
}

// runConsoleArgs queues an already-gated command on the profile's
// command worker and posts the round-trip to that tab's scrollback.
// The worker runs commands one at a time, so a submitted SET lands
// before the GET typed after it — the console behaves like redis-cli,
// and replies append in submission order.
func (s *State) runConsoleArgs(id, line string, args []string) {
	q := s.consoleQueue(id)
	q <- consoleJob{id: id, line: line, args: args}
}

// consoleQueue returns the profile's command queue, starting its worker
// on first use.
func (s *State) consoleQueue(id string) chan consoleJob {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, ok := s.consoleQueues[id]
	if !ok {
		q = make(chan consoleJob, 64)
		s.consoleQueues[id] = q
		go s.consoleWorker(id, q)
	}
	return q
}

// consoleWorker executes queued commands in order against the
// profile's current session; a closed session fails its leftover jobs.
func (s *State) consoleWorker(id string, q chan consoleJob) {
	for job := range q {
		sess := s.sessionFor(id)
		if sess == nil {
			s.appendTab(id, job.line, "The connection is closed.", true)
			continue
		}
		ctx, cancel := context.WithTimeout(sess.Context(), 10*time.Second)
		reply, err := sess.Do(ctx, toAny(job.args)...)
		cancel()
		s.Post(func() {
			if err != nil {
				s.appendTab(id, job.line, err.Error(), true)
				return
			}
			s.appendTab(id, job.line, formatReply(reply), false)
		})
	}
}

// closeConsoleQueues ends the profile's command worker (disconnect).
func (s *State) closeConsoleQueues(id string) {
	s.mu.Lock()
	if q, ok := s.consoleQueues[id]; ok {
		close(q)
		delete(s.consoleQueues, id)
	}
	s.mu.Unlock()
}

// toAny widens the parsed strings for redis.Client.Do.
func toAny(args []string) []any {
	out := make([]any, len(args))
	for i, a := range args {
		out[i] = a
	}
	return out
}

// appendTab adds one round-trip to a tab's scrollback.
func (s *State) appendTab(id, cmd, reply string, isErr bool) {
	t := s.Tab(id)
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

// --- typed-confirmation gate (ADR 0005) -----------------------------------

// openConsoleGate parks a flush-class command behind the typed-confirm
// modal. The pending fields live on the main thread: RunConsole and the
// modal's handlers all run there, and confirming must survive a tab
// switch between opening and confirming.
func (s *State) openConsoleGate(tabID, line string, args []string) {
	s.gateTabID = tabID
	s.gateLine = line
	s.gatePending = args
	s.gateVerb = strings.ToUpper(args[0])
	s.gateDraft.Set("")
	s.gateOpen.Set(true)
}

// gateArmed reports whether the typed draft matches the command name,
// case-insensitively — Redis verbs read in any case.
func (s *State) gateArmed() bool {
	return strings.EqualFold(strings.TrimSpace(s.gateDraft.Get()), s.gateVerb)
}

// CancelConsoleGate closes the modal and records the cancellation in the
// originating tab's scrollback.
func (s *State) CancelConsoleGate() {
	if !s.gateOpen.Get() {
		return
	}
	s.gateOpen.Set(false)
	if s.gateLine != "" {
		s.appendTab(s.gateTabID, s.gateLine, "Canceled.", true)
	}
	s.gateTabID, s.gateLine, s.gatePending, s.gateVerb = "", "", nil, ""
}

// ConfirmConsoleGate runs the parked command once the user typed its
// name. Clicks before the text matches are no-ops.
func (s *State) ConfirmConsoleGate() {
	if !s.gateOpen.Get() || !s.gateArmed() {
		return
	}
	id, line, args := s.gateTabID, s.gateLine, s.gatePending
	s.gateOpen.Set(false)
	s.gateTabID, s.gateLine, s.gatePending, s.gateVerb = "", "", nil, ""
	s.runConsoleArgs(id, line, args)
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

var _ = redisdb.StatusDisconnected
