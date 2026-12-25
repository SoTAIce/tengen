package server

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

func TestRecordOfProject(t *testing.T) {
	for _, folder := range []bool{true, false} {
		t.Run(fmt.Sprintf("folder=%v", folder), func(t *testing.T) { testRecord(t, folder) })
	}
}

func testRecord(t *testing.T, folder bool) {
	e := team(t, folder, false)
	repo := must(e.hub.repo(e.ws.RepoID))
	path := "/api/repos/" + repo.ID + "/record"
	get := func() (r Record) { e.must("GET", path, nil, &r); return }
	ask := func(prompt string) store.Terminal {
		t.Helper()
		n := len(e.argv())
		made := must(e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: prompt, Agents: []AgentCount{{Agent: "codex", Count: 1}}}))
		x := must(e.hub.talker(made[0].ID))
		e.until("its answer", func(State) bool { v, _ := e.hub.view(x.ID); return v.Answer != "" && len(e.argv()) > n })
		return must(e.hub.terminal(x.ID))
	}

	if got := get(); got.Text != "" || got.Off {
		t.Errorf("%+v", got)
	}
	e.ok("", "brief", ToolArgs{Brief: "# For travellers\nMoney is in cents.", DoneWhen: "adds up to 0"})
	os.WriteFile(filepath.Join(e.ws.Path, "index.html"), []byte("v1"), 0o644)
	if _, err := e.hub.AcceptAll(e.ws.ID, false); err != nil {
		t.Fatal(err)
	}
	first := get().Text
	contains(t, "the entry", first, " the task\n", "Asked for: do it", "Files: index.html", "**For travellers**", "Money is in cents.", "adds up to 0")
	if strings.Contains(first, "Commit: ") == folder {
		t.Error(first)
	}
	// Nothing new, no entry.
	if _, err := e.hub.AcceptAll(e.ws.ID, false); err != nil || get().Text != first {
		t.Error(err, get().Text)
	}
	if _, err := os.Stat(filepath.Join(e.dir, "record.md")); err == nil {
		t.Error("it is in the project")
	}

	// The next conversation knows it, and the user sees only their own words.
	n := len(e.argv())
	x := ask(`echo y > b.txt; echo 'Made b.\n\n## Checked\n12 tests'`)
	said := e.argv()[n:]
	contains(t, "the command line", said, "What was done in this project before", "Money is in cents", e.home)
	if x.Recalled != 1 {
		t.Error(x.Recalled)
	}
	if _, err := e.hub.AcceptAll(x.WorkspaceID, false); err != nil {
		t.Fatal(err)
	}
	both := get().Text
	if !strings.HasPrefix(both, first+"\n\n## ") || len(entryHead.FindAllString(both, -1)) != 2 {
		t.Error(both)
	}
	contains(t, "the second entry", both, "**Checked**\n12 tests", "Full report: reports/")
	name := both[strings.Index(both, "reports/"):]
	contains(t, "the report", read(t, e.hub.recordDir(repo.ID), name[:strings.Index(name, "\n")]), "## Checked\n12 tests")

	// The user edits it, but not over a new entry, and can switch it off.
	if err := e.call("PATCH", path, Record{Text: "x", Was: first}, nil); err == nil || !strings.Contains(err.Error(), "new entry") {
		t.Error(err)
	}
	e.must("PATCH", path, Record{Text: "Always in blue.\r\n\r\n" + first, Was: both}, nil)
	n = len(e.argv())
	if x = ask("echo z"); x.Recalled != 1 {
		t.Error(x.Recalled)
	}
	if said = e.argv()[n:]; !strings.Contains(said, "Always in blue.\n\n## ") || strings.Contains(said, "12 tests") {
		t.Error(said)
	}
	e.must("PATCH", path, Record{Text: get().Text, Was: get().Text, Off: true}, nil)
	n = len(e.argv())
	x = ask("echo c > c.txt")
	if said = e.argv()[n:]; x.Recalled != 0 || strings.Contains(said, "in blue") {
		t.Error(said)
	}
	before := get()
	if _, err := e.hub.AcceptAll(x.WorkspaceID, false); err != nil || get() != before || !before.Off {
		t.Error("written though it is off", err)
	}

	// It waits for the project to come back.
	for _, w := range e.hub.Snapshot().Workspaces {
		if !w.Main && w.Parent == "" {
			e.must("DELETE", "/api/workspaces/"+w.ID+"?force=1", nil, nil)
		}
	}
	e.must("DELETE", "/api/repos/"+repo.ID, nil, nil)
	if _, err := os.Stat(e.hub.recordDir(repo.ID)); err != nil {
		t.Error("lost")
	}
}

// The lead writes the entry itself.
func TestLeadWritesRecord(t *testing.T) {
	e := team(t, true, false)
	path := "/api/repos/" + e.ws.RepoID + "/record"
	get := func() (r Record) { e.must("GET", path, nil, &r); return }
	e.ok("", "brief", ToolArgs{Brief: "not this", DoneWhen: "x"})
	e.refused("is empty", "record", ToolArgs{})
	e.refused("keep it below", "record", ToolArgs{Record: strings.Repeat("x", maxNote+1)})
	e.ok("Kept", "record", ToolArgs{Record: "too early"})
	e.ok("Kept", "record", ToolArgs{Record: "## Now\nindex.html, open it with a double click.\n\nMoney is in cents, because it has to add up."})
	os.WriteFile(filepath.Join(e.ws.Path, "index.html"), []byte("v1"), 0o644)
	if get().Text != "" {
		t.Error("written before it was applied")
	}
	if _, err := e.hub.AcceptAll(e.ws.ID, false); err != nil {
		t.Fatal(err)
	}
	first := get().Text
	contains(t, "the entry", first, " the task\n\n**Now**\nindex.html, open it", "because it has to add up.\n\n- Files: index.html")
	for _, no := range []string{"not this", "too early", "Asked for", "Done when"} {
		if strings.Contains(first, no) {
			t.Errorf("%q in %s", no, first)
		}
	}
	// What it wrote belongs to that result, and not to the next.
	os.WriteFile(filepath.Join(e.ws.Path, "b.txt"), []byte("b"), 0o644)
	if _, err := e.hub.AcceptAll(e.ws.ID, false); err != nil || strings.Count(get().Text, "double click") != 1 || strings.Count(get().Text, "\n## ") != 1 {
		t.Error(err, get().Text)
	}
	has := func(id string) bool {
		for _, x := range e.hub.Tools(must(e.hub.terminal(id))) {
			if x.Name == "record" {
				return true
			}
		}
		return false
	}
	later := time.Now()
	a := e.begin(ToolArgs{Task: "echo a > a.txt; echo ok"})
	e.ok("did it", "wait", ToolArgs{})
	if !has(e.lead) || has(a) {
		t.Error("only the lead writes it")
	}
	// It is told so together with other things that are missing.
	contains(t, "what is missing", strings.Join(e.hub.missingSince(must(e.hub.terminal(e.lead)), later), " "), "a.txt", "Write it with record")
	e.must("PATCH", path, Record{Text: get().Text, Was: get().Text, Off: true}, nil)
	if has(e.lead) {
		t.Error("it is switched off")
	}
}

func TestRecall(t *testing.T) {
	entry := func(n, size int) string {
		return fmt.Sprintf("## 2026-12-%02d task\n\n%s", n, strings.Repeat("字", size))
	}
	if s, n := recall("only my own words"); s != "only my own words" || n != 0 {
		t.Error(s, n)
	}
	var all []string
	for i := 1; i <= 8; i++ {
		all = append(all, entry(i, 100))
	}
	s, n := recall("mine\n\n" + strings.Join(all, "\n\n"))
	if n != maxEntries || s != "mine\n\n"+strings.Join(all[3:], "\n\n") {
		t.Error(n, s)
	}
	if s, n = recall(entry(1, 3000) + "\n\n" + entry(2, 2000)); n != 1 || s != entry(2, 2000) {
		t.Error(n, s)
	}
	if s, n = recall(entry(1, 9000)); n != 1 || len([]rune(s)) != maxRecall+1 {
		t.Error(n, len([]rune(s)))
	}
}

func TestEnds(t *testing.T) {
	if got := ends("abc", 2, 1); got != "abc" {
		t.Error(got)
	}
	if got := ends("first line\nsecond line\nthird line\nlast", 15, 8); got != "first line\n…\nlast" {
		t.Errorf("%q", got)
	}
}
