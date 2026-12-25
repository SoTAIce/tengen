package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

func (e *teamEnv) argv() string {
	raw, _ := os.ReadFile(filepath.Join(e.data, "argv"))
	return string(raw)
}

func contains(t *testing.T, what, text string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(text, w) {
			t.Errorf("%s has no %q:\n%s", what, w, text)
		}
	}
}

// Whoever builds on a part gets all that was handed over, not its first line.
func TestWholeHandover(t *testing.T) {
	e := team(t, true, false)
	e.ok("", "brief", ToolArgs{Brief: "b", DoneWhen: "x"})
	long := strings.Repeat("detail ", 200) // more than others are told, but not more than this one
	a := e.begin(ToolArgs{Task: `echo x > api.js; echo 'Made api.js.\n\nField name: amount_cents.\n` + long + `\nOPEN: rounding'`, Name: "api"})
	e.ok("amount_cents", "wait", ToolArgs{})
	e.ok("", "merge", ToolArgs{Helper: a})
	b := e.begin(ToolArgs{Task: "echo ok", Name: "page", After: a})
	e.ok("did it: ok", "wait", ToolArgs{})
	said := e.argv()
	said = said[strings.LastIndex(said, "What the whole team knows"):]
	contains(t, "the command line", said, "What you build on", "amount_cents", "OPEN: rounding", "has taken its files over")

	c := e.begin(ToolArgs{Task: "echo ok", Name: "other"})
	e.ok("did it: ok", "wait", ToolArgs{})
	said = e.hub.teamContext(must(e.hub.terminal(c)), false)
	contains(t, "what others know", said, "amount_cents", "…", "with brief and its id")
	if strings.Contains(said, "OPEN: rounding") {
		t.Error("nothing was left out")
	}
	if got := must(e.hub.CallTool(t.Context(), c, "brief", ToolArgs{})).Text; !strings.Contains(got, "OPEN: rounding") {
		t.Error(got)
	}
	_ = b

	// The lead reads back what it has written, and what it was given.
	contains(t, "the lead's own state", e.ok("", "brief", ToolArgs{}), "do it", "Done when", "- x", a+", api", "OPEN: rounding", "has taken its files over")
	contains(t, "the handover", e.ok("", "brief", ToolArgs{Helper: a}), "amount_cents", "OPEN: rounding")
	e.refused("is empty", "brief", ToolArgs{DoneWhen: "y"})
	e.ok("brief with its id gives you all of it", "wait", ToolArgs{})
}

func TestPaged(t *testing.T) {
	line := strings.Repeat("字", 99) + "\n"
	text := strings.Repeat(line, 200)
	first := must(paged(text, ""))
	if !strings.HasSuffix(first, "[Part 1 of 3. Go on reading with part 2]") || !strings.Contains(first, line+"\n\n[Part") {
		t.Error(first[len(first)-100:])
	}
	all := ""
	for _, p := range []string{"1", "2", "3"} {
		s := must(paged(text, p))
		all += s[:strings.LastIndex(s, "\n\n[Part")]
	}
	if all != text {
		t.Error("the parts are not the whole")
	}
	for _, p := range []string{"0", "4", "x"} {
		if _, err := paged(text, p); err == nil {
			t.Error(p)
		}
	}
	if got := must(paged("short", "")); got != "short" {
		t.Error(got)
	}
}

// What a helper changes after its files were merged is missing until it is
// merged as well.
func TestReworkIsMissed(t *testing.T) {
	e := team(t, true, false)
	at := time.Now()
	e.ok("", "brief", ToolArgs{Brief: "b", DoneWhen: "x"})
	a := e.begin(ToolArgs{Task: "echo v1 > page.txt; echo done", Name: "page"})
	e.ok("did it", "wait", ToolArgs{})
	e.ok("page.txt", "merge", ToolArgs{Helper: a})
	left := func() []string { return e.hub.unmerged(must(e.hub.terminal(a))) }
	missing := func(since time.Time) string {
		return strings.Join(e.hub.missingSince(must(e.hub.terminal(e.lead)), since), " ")
	}
	if len(left()) != 0 || missing(at) != "" {
		t.Error(left(), missing(at))
	}
	os.WriteFile(filepath.Join(e.ws.Path, "own.txt"), []byte("of the lead\n"), 0o644)
	again := time.Now()
	e.ok("goes on", "message", ToolArgs{Helper: a, Message: "echo v2 > page.txt; echo fixed"})
	e.ok("fixed", "wait", ToolArgs{})
	if got := strings.Join(left(), " "); got != "page.txt" {
		t.Errorf("%q, and not what only the lead has", got)
	}
	// Also if the helper is older than the request.
	contains(t, "what is missing", missing(again), "page.txt")
	if got := missing(time.Now()); got != "" {
		t.Error("asked about again:", got)
	}
	e.refused("merge "+a, "start", ToolArgs{Agent: "codex", Task: "true", After: a})
	contains(t, "the state", e.ok("", "brief", ToolArgs{}), "not yet the latest changes to: page.txt")
	e.ok("page.txt", "merge", ToolArgs{Helper: a})
	if len(left()) != 0 || read(t, e.ws.Path, "page.txt") != "v2\n" {
		t.Error(left(), read(t, e.ws.Path, "page.txt"))
	}

	// Applying puts all into one commit. That does not make it look unmerged.
	if _, err := e.hub.AcceptAll(e.ws.ID, false); err != nil {
		t.Fatal(err)
	}
	if len(left()) != 0 {
		t.Error("after it was applied:", left())
	}
	e.ok("goes on", "message", ToolArgs{Helper: a, Message: "echo v3 > page.txt; echo again"})
	e.ok("again", "wait", ToolArgs{})
	if got := strings.Join(left(), " "); got != "page.txt" {
		t.Errorf("%q", got)
	}
}

// All that the user says reaches the team, however long it is.
func TestUserWordsAreWhole(t *testing.T) {
	e := team(t, true, false)
	a := e.begin(ToolArgs{Task: "echo one", Name: "a"})
	e.ok("did it", "wait", ToolArgs{})
	long := "echo two; true " + strings.Repeat("so it is ", 100) + "\n\nLAST WORD"
	e.must("POST", "/api/terminals/"+a+"/say", map[string]string{"text": long}, nil)
	if got := e.ok("more to do", "wait", ToolArgs{}); !strings.Contains(got, "did it: two") {
		e.ok("did it: two", "wait", ToolArgs{})
	}
	contains(t, "what the user said", e.ok("", "brief", ToolArgs{}), "\n\nLAST WORD")
	contains(t, "what a helper is told", e.hub.teamContext(must(e.hub.terminal(a)), false), "\n\nLAST WORD")
}

func TestBriefOfAnEarlierRequest(t *testing.T) {
	e := team(t, true, false)
	lead := must(e.hub.terminal(e.lead))
	dir := filepath.Join(e.data, "projects", "p")
	os.MkdirAll(dir, 0o755)
	ask := func(at time.Time, text string) {
		f, _ := os.OpenFile(filepath.Join(dir, lead.SessionID+".jsonl"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		defer f.Close()
		f.WriteString(`{"type":"user","timestamp":"` + at.UTC().Format(time.RFC3339Nano) + `","message":{"content":"` + text + `"}}` + "\n")
	}
	ask(time.Now(), "do it")
	e.ok("", "brief", ToolArgs{Brief: "red", DoneWhen: "it is red"})
	e.ok("kept", "brief", ToolArgs{Brief: "dark red"})
	a := e.begin(ToolArgs{Task: "echo one", Name: "a"})
	e.ok("did it", "wait", ToolArgs{})
	ask(time.Now(), "[Tengen] There is something")
	e.ok("kept", "brief", ToolArgs{Brief: "very dark red"})
	ask(time.Now(), "now in blue")
	e.refused("- it is red", "brief", ToolArgs{Brief: "blue"})
	e.ok("from before the latest request", "start", ToolArgs{Agent: "codex", Task: "true"})
	e.ok("did it", "wait", ToolArgs{})
	e.ok("kept", "brief", ToolArgs{Brief: "blue", DoneWhen: "it is blue"})

	// One that goes on is told, once.
	e.ok("goes on", "message", ToolArgs{Helper: a, Message: "echo two"})
	e.ok("did it: two", "wait", ToolArgs{})
	contains(t, "the new task", e.argv(), "The brief of your team has changed", "it is blue")
	n := len(e.argv())
	e.ok("goes on", "message", ToolArgs{Helper: a, Message: "echo three"})
	e.ok("did it: three", "wait", ToolArgs{})
	if strings.Contains(e.argv()[n:], "has changed") {
		t.Error("told again")
	}
}

// What a lead has not read, and who was at work, outlives Tengen.
func TestNewsAfterRestart(t *testing.T) {
	e := team(t, true, false)
	a := e.begin(ToolArgs{Task: "echo fine", Name: "a"})
	b := e.begin(ToolArgs{Task: "sleep 30; echo late", Name: "b"})
	e.until("news", func(State) bool { return len(must(e.hub.terminal(e.lead)).News) == 1 })
	e.hub.Close()
	e.start()
	got := e.ok("Helper "+a, "wait", ToolArgs{})
	contains(t, "the news", got, "did it: fine", "Helper "+b, "was interrupted", "No other helper is at work")
	if strings.Contains(got, "failed") {
		t.Error("taken for a failure:", got)
	}
	x := must(e.hub.terminal(e.lead))
	if last := x.Log[len(x.Log)-1]; len(x.News) != 0 || last.Kind != "failed" || last.Text != interrupted || last.Helper != b {
		t.Errorf("%+v", x)
	}
	e.hub.Close()
	e.start()
	e.ok("there is no news", "wait", ToolArgs{})
}

// Another agent becomes the lead: what was agreed and who belongs to the team
// goes over to it.
func TestLeadHandsOver(t *testing.T) {
	e := team(t, true, false)
	e.ok("", "brief", ToolArgs{Brief: "Money is in cents.", DoneWhen: "adds up to 0"})
	e.hub.note(e.lead, "", "answer", "Which currency? → USD")
	a := e.begin(ToolArgs{Task: `echo x > api.js; echo 'Made it.\nField: amount_cents'`, Name: "api"})
	e.ok("did it", "wait", ToolArgs{})
	slow := e.begin(ToolArgs{Task: "sleep 2; echo slow", Name: "slow"})
	if err := e.hub.Say(e.ws.ID, store.Message{Text: "echo took over", Agent: "codex", Model: "small"}); err != nil {
		t.Fatal(err)
	}
	next := must(e.hub.talker(e.ws.ID))
	if next.ID == e.lead || next.Agent != "codex" || len(next.Team) != 1 || next.DoneWhen != "- adds up to 0" || next.Log[0].Text != "Which currency? → USD" {
		t.Errorf("%+v", next)
	}
	if got := len(e.hub.helpers(next.ID)); got != 2 || len(e.hub.helpers(e.lead)) != 0 {
		t.Error(got)
	}
	e.until("its command line", func(State) bool { return strings.Contains(e.argv(), "echo took over") })
	said := e.argv()
	said = said[strings.Index(said, "echo took over"):]
	contains(t, "the new lead", said, "You take over from another agent", "You lead a team", "Where this task stands", "Money is in cents", "adds up to 0", a+", api", "amount_cents", "has not taken over its files yet: api.js", slow+", slow (codex small): at work")
	old := e.lead
	if e.lead = next.ID; must(e.hub.terminal(old)).Brief != "" {
		t.Error("the old one still leads")
	}
	e.ok("did it: slow", "wait", ToolArgs{})
	e.ok("api.js", "merge", ToolArgs{Helper: a})
	contains(t, "the words of the user", e.ok("", "brief", ToolArgs{}), "do it", "→ USD")
}
