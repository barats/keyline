package ui

// The console's unit and tester coverage: line parsing, reply
// formatting, the dangerous-command gates (ADR 0005), and the up/down
// input history (Tech_Design §7).

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/alicebob/miniredis/v2"
	"github.com/barats/keyline/internal/redisdb"
	"github.com/barats/keyline/internal/store"
	"github.com/egoist/mygo/ui"
)

func TestParseConsoleLine(t *testing.T) {
	cases := []struct {
		in   string
		want []string
	}{
		{"GET user:42", []string{"GET", "user:42"}},
		{"  SET   k  v  ", []string{"SET", "k", "v"}},
		{`SET k "hello world"`, []string{"SET", "k", "hello world"}},
		{`SET k ""`, []string{"SET", "k", ""}},
	}
	for _, tc := range cases {
		got, err := parseConsoleLine(tc.in)
		if err != nil {
			t.Fatalf("parse(%q): %v", tc.in, err)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("parse(%q) = %q, want %q", tc.in, got, tc.want)
		}
		for i := range got {
			if got[i] != tc.want[i] {
				t.Fatalf("parse(%q) = %q, want %q", tc.in, got, tc.want)
			}
		}
	}
	for _, bad := range []string{`SET k "unclosed`, "   "} {
		if _, err := parseConsoleLine(bad); err == nil {
			t.Fatalf("parse(%q) = nil error, want one", bad)
		}
	}
}

func TestFormatReply(t *testing.T) {
	cases := []struct {
		in   any
		want string
	}{
		{nil, "(nil)"},
		{"hello", "\"hello\""},
		{int64(42), "(integer) 42"},
		{[]any{}, "(empty array)"},
		{[]any{int64(1), "a"}, "1) (integer) 1\r\n2) \"a\""},
		{int64(-7), "(integer) -7"},
	}
	for _, tc := range cases {
		if got := formatReply(tc.in); got != tc.want {
			t.Fatalf("formatReply(%#v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	if got := formatReply(errors.New("boom")); got != "(error) boom" {
		t.Fatalf("formatReply(error) = %q", got)
	}
}

func TestDangerOf(t *testing.T) {
	cases := []struct {
		cmd  string
		want dangerClass
	}{
		{"FLUSHALL", dangerFlush},
		{"flushdb", dangerFlush},
		{"SHUTDOWN", dangerFlush},
		{"DEBUG SLEEP 0", dangerConfirm},
		{"CONFIG SET maxmemory 0", dangerConfirm},
		{"GET k", dangerNone},
		{"SET k v", dangerNone},
	}
	for _, tc := range cases {
		args, err := parseConsoleLine(tc.cmd)
		if err != nil {
			t.Fatal(err)
		}
		class, _ := dangerOf(args)
		if class != tc.want {
			t.Fatalf("dangerOf(%q) = %d, want %d", tc.cmd, class, tc.want)
		}
	}
}

func TestTabPushHistoryAndWalk(t *testing.T) {
	tm := &TabMemory{}

	tm.PushHistory("SET a 1", 500)
	tm.PushHistory("GET a", 500)
	tm.PushHistory("GET a", 500) // consecutive duplicate collapses

	if got := strings.Join(tm.history, "|"); got != "SET a 1|GET a" {
		t.Fatalf("history = %q", got)
	}

	// Up from an empty input remembers the draft.
	if line, ok := tm.HistoryUp("draft"); !ok || line != "GET a" {
		t.Fatalf("HistoryUp = %q, %v", line, ok)
	}
	if line, ok := tm.HistoryUp(""); !ok || line != "SET a 1" {
		t.Fatalf("HistoryUp = %q, %v", line, ok)
	}
	if _, ok := tm.HistoryUp(""); ok {
		t.Fatal("HistoryUp walked past the oldest entry")
	}
	// Down restores the intermediate entries, then the draft.
	if line, ok := tm.HistoryDown(); !ok || line != "GET a" {
		t.Fatalf("HistoryDown = %q, %v", line, ok)
	}
	if line, ok := tm.HistoryDown(); !ok || line != "draft" {
		t.Fatalf("HistoryDown past newest = %q, %v", line, ok)
	}
	if _, ok := tm.HistoryDown(); ok {
		t.Fatal("HistoryDown walked past the draft")
	}

	// The cap bounds the kept entries.
	tm2 := &TabMemory{}
	for i := range 6 {
		tm2.PushHistory(fmt.Sprintf("cmd-%d", i), 4)
	}
	if len(tm2.history) != 4 || tm2.history[0] != "cmd-2" {
		t.Fatalf("capped history = %v", tm2.history)
	}

	// Cap 0 keeps nothing.
	tm3 := &TabMemory{}
	tm3.PushHistory("x", 0)
	if len(tm3.history) != 0 {
		t.Fatalf("cap 0 kept %v", tm3.history)
	}
}

// consoleTest connects a profile and opens the console drawer.
func consoleTest(t *testing.T) (*State, *ui.Tester, string, *miniredis.Miniredis) {
	t.Helper()
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	t.Cleanup(tr.Close)

	p := store.NewProfile("local")
	p.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, p)
	st.ToggleConsole()
	return st, tr, p.ID, mr
}

func TestConsoleRunsCommands(t *testing.T) {
	st, tr, id, _ := consoleTest(t)

	st.RunConsole("SET greeting hello")
	st.RunConsole("GET greeting")
	eventually(t, tr, func() bool {
		lines := st.Tab(id).Lines().Get()
		return len(lines) == 2 && lines[1].Reply == "\"hello\"" && !lines[1].IsErr
	}, "GET reply missing")

	// Parse errors land in the scrollback.
	st.RunConsole("SET k \"unclosed")
	eventually(t, tr, func() bool {
		lines := st.Tab(id).Lines().Get()
		return len(lines) == 3 && lines[2].IsErr
	}, "parse error missing")

	// Submitted lines join the in-session history.
	tm := st.Tab(id)
	if line, ok := tm.HistoryUp(""); !ok || line != "SET k \"unclosed" {
		t.Fatalf("history top = %q, %v", line, ok)
	}
}

func TestConsoleGateBlocksFlushUntilTyped(t *testing.T) {
	st, tr, id, mr := consoleTest(t)
	if err := mr.Set("doomed", "v"); err != nil {
		t.Fatal(err)
	}

	st.RunConsole("FLUSHALL")
	tr.Frame()
	if !st.gateOpen.Get() {
		t.Fatal("typed-confirmation gate did not open")
	}
	if keys := mr.Keys(); len(keys) != 1 {
		t.Fatalf("FLUSHALL ran without confirmation: %v", keys)
	}

	// Unarmed clicks are no-ops: wrong text, then the right text.
	st.gateDraft.Set("flusall")
	if st.gateArmed() {
		t.Fatal("gate armed on a typo")
	}
	if err := tr.Click("Run FLUSHALL"); err != nil {
		t.Fatalf("click run unarmed: %v", err)
	}
	tr.Frame()
	if !st.gateOpen.Get() {
		t.Fatal("unarmed click closed the gate")
	}
	st.gateDraft.Set("flushall")
	if !st.gateArmed() {
		t.Fatal("gate did not arm on the command name")
	}
	if err := tr.Click("Run FLUSHALL"); err != nil {
		t.Fatal(err)
	}
	eventually(t, tr, func() bool {
		if st.gateOpen.Get() {
			return false
		}
		lines := st.Tab(id).Lines().Get()
		return len(lines) == 1 && !lines[0].IsErr && strings.Contains(lines[0].Reply, "OK")
	}, "confirmed FLUSHALL did not run")
	if keys := mr.Keys(); len(keys) != 0 {
		t.Fatalf("confirmed FLUSHALL left keys behind: %v", keys)
	}
}

func TestConsoleGateCancelRecordsCanceled(t *testing.T) {
	st, tr, id, _ := consoleTest(t)

	st.RunConsole("FLUSHDB")
	tr.Frame()
	if !st.gateOpen.Get() {
		t.Fatal("gate did not open")
	}
	tr.Key(0, ui.KeyEscape)
	eventually(t, tr, func() bool {
		if st.gateOpen.Get() {
			return false
		}
		lines := st.Tab(id).Lines().Get()
		return len(lines) == 1 && lines[0].IsErr && lines[0].Reply == "Canceled."
	}, "cancellation missing from the scrollback")
}

func TestConsoleBlockSettingStopsFlush(t *testing.T) {
	st, tr, id, mr := consoleTest(t)
	if err := mr.Set("survivor", "v"); err != nil {
		t.Fatal(err)
	}
	st.SaveSettingsFields(func(set *store.Settings) { set.ConsoleBlockDangerous = true })

	st.RunConsole("FLUSHALL")
	eventually(t, tr, func() bool {
		lines := st.Tab(id).Lines().Get()
		return len(lines) == 1 && lines[0].IsErr &&
			strings.Contains(lines[0].Reply, "Blocked")
	}, "block message missing")
	if st.gateOpen.Get() {
		t.Fatal("the block setting opened the gate")
	}
	if keys := mr.Keys(); len(keys) != 1 {
		t.Fatalf("blocked FLUSHALL destroyed data: %v", keys)
	}
}

func TestConsoleReplyGoesToOriginatingTab(t *testing.T) {
	mr := miniredis.RunT(t)
	st, _ := newTestState(t)
	tr := newTester(st)
	defer tr.Close()

	pa := store.NewProfile("alpha")
	pa.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, pa)

	st.RunConsole("GET nothing")
	// Switch away before the reply lands.
	pb := store.NewProfile("beta")
	pb.Addrs = []string{mr.Addr()}
	connectTestProfile(t, st, tr, pb)

	eventually(t, tr, func() bool {
		ta, tb := st.Tab(pa.ID), st.Tab(pb.ID)
		return ta != nil && len(ta.Lines().Get()) == 1 && len(tb.Lines().Get()) == 0
	}, "reply landed on the wrong tab")
	if st.ConnState(pa.ID).Status != redisdb.StatusConnected {
		t.Fatalf("alpha state = %s", st.ConnState(pa.ID).Status)
	}
}
