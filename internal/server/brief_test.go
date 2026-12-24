package server

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"narwhal/internal/store"
)

func init() { restAfter = 100 * time.Millisecond }

func TestTeamKnowsTheSame(t *testing.T) {
	e := team(t, true, false)
	e.refused("done_when", "brief", ToolArgs{Brief: "A page for travellers."})
	e.ok("Every helper you start gets it", "brief", ToolArgs{Brief: "A page for travellers. Money is in cents.", DoneWhen: "The four balances add up to 0"})
	e.refused("keep it below", "brief", ToolArgs{Brief: strings.Repeat("x", maxBrief)})
	e.hub.note(e.lead, "", "answer", "Which currency? → USD")
	first := e.begin(ToolArgs{Task: "echo '<p>' > index.html; echo made", Name: "the page"})
	e.refused("still working", "start", ToolArgs{Agent: "codex", Task: "true", After: first})
	e.ok("did it: made", "wait", ToolArgs{})
	e.refused("merge "+first, "start", ToolArgs{Agent: "codex", Task: "true", After: first})
	e.refused("no helper", "start", ToolArgs{Agent: "codex", Task: "true", After: "nobody"})
	e.ok("see it with look", "merge", ToolArgs{Helper: first})
	second := e.begin(ToolArgs{Task: "test -e index.html && echo there; sleep 1", Name: "checks", After: first})

	argv := ""
	for end := time.Now().Add(5 * time.Second); !strings.Contains(argv, second+", checks") && time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		argv = read(t, e.data, "argv")
	}
	for _, want := range []string{"do it", "Which currency? → USD", "Money is in cents", "add up to 0", second + ", checks (codex small): this is you", first + ", the page (codex small): has finished", "did it: made"} {
		if !strings.Contains(argv, want) {
			t.Errorf("the second helper does not know %q", want)
		}
	}
	x := must(e.hub.terminal(second))
	if x.Prompt != "test -e index.html && echo there; sleep 1" || len(x.After) != 1 {
		t.Errorf("%+v", x)
	}
	// Helpers read it again, and what others have said in full, but do not write it.
	if got, err := e.hub.CallTool(t.Context(), second, "brief", ToolArgs{Brief: "mine"}); err != nil || !strings.Contains(got.Text, "Money is in cents") {
		t.Error(got, err)
	}
	if got, err := e.hub.CallTool(t.Context(), second, "brief", ToolArgs{Helper: first}); err != nil || strings.TrimSpace(got.Text) != "did it: made" {
		t.Errorf("%q %v", got, err)
	}
	e.ok("at work with the earlier one", "brief", ToolArgs{Brief: "Money is in dollars."})
	if got := must(e.hub.CallTool(t.Context(), second, "brief", ToolArgs{})); !strings.Contains(got.Text, "in dollars") || !strings.Contains(got.Text, "add up to 0") {
		t.Error(got.Text)
	}
	e.ok("did it: there", "wait", ToolArgs{})
}

func TestStopsTooEarly(t *testing.T) {
	e := team(t, true, false)
	at := time.Now()
	lead := must(e.hub.terminal(e.lead))
	id := e.begin(ToolArgs{Task: "echo x > index.html", Name: "the page"})
	e.ok("did it", "wait", ToolArgs{})
	open := func(log ...store.Event) string {
		x := lead
		x.Log = log
		return strings.Join(e.hub.missingSince(x, at), " ")
	}
	if got := open(); !strings.Contains(got, "not taken over") || !strings.Contains(got, "index.html") {
		t.Error(got)
	}
	e.ok("index.html", "merge", ToolArgs{Helper: id})
	merged, looked := store.Event{At: at.Add(time.Second), Kind: "merge", Text: "a.txt, index.html"}, store.Event{At: at.Add(2 * time.Second), Kind: "look"}
	if got := open(merged); !strings.Contains(got, "Open it with look") {
		t.Error(got)
	}
	for name, log := range map[string][]store.Event{
		"seen":         {merged, looked},
		"told already": {merged, {At: at.Add(3 * time.Second), Kind: "gate"}},
		"nothing seen": {{At: at.Add(time.Second), Kind: "merge", Text: "a.go"}},
		"long ago":     {{At: at.Add(-time.Hour), Kind: "merge", Text: "index.html"}},
	} {
		if got := open(log...); got != "" {
			t.Errorf("%s: %s", name, got)
		}
	}
	if got := open(merged, looked, store.Event{At: at.Add(4 * time.Second), Kind: "merge", Text: "index.html"}); got == "" {
		t.Error("changed after it was seen")
	}
}

func TestAsList(t *testing.T) {
	if got := asList("adds up to 0\n\n 2. fits a phone\n- -5 is a refund"); got != "- adds up to 0\n- fits a phone\n- -5 is a refund" {
		t.Errorf("%q", got)
	}
}

func TestFit(t *testing.T) {
	for want, in := range map[string][]string{
		"":             nil,
		"a|b|c":        {"a", "b", "c"},
		"aaaa|…|cc":    {"aaaa", "bbbbb", "cc"},
		"aaaa…|…|ccc…": {"aaaaaaaa", "b", "cccccccc"},
	} {
		if got := strings.Join(fit(in, 8), "|"); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestPageAddress(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	os.MkdirAll(filepath.Join(dir, "in", "sub"), 0o755)
	os.WriteFile(filepath.Join(dir, "in", "旅行 1.html"), nil, 0o644)
	os.WriteFile(filepath.Join(dir, "secret.html"), nil, 0o644)
	os.Symlink(filepath.Join(dir, "secret.html"), filepath.Join(dir, "in", "link.html"))
	for page, ok := range map[string]bool{"旅行 1.html": true, filepath.Join(dir, "in", "旅行 1.html"): true, "http://localhost:3000/x": true, "http://127.0.0.1:80": true,
		"": false, "none.html": false, "sub": false, "../secret.html": false, "link.html": false, "https://example.com": false, "http://localhost.example.com": false, "http://localhost@example.com": false, "file:///etc/passwd": false} {
		got, err := pageAddress(filepath.Join(dir, "in"), page)
		if (err == nil) != ok {
			t.Errorf("%q: %q %v", page, got, err)
		}
	}
	if got, _ := pageAddress(filepath.Join(dir, "in"), "旅行 1.html"); !strings.HasPrefix(got, "file:///") || !strings.HasSuffix(got, "%201.html") {
		t.Error(got)
	}
}
