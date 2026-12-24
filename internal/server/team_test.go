package server

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/status"
	"tengen/internal/store"
)

// Stands in for Codex as a helper. It does what the task says, line by line in
// shell, and answers with the output. On "resume" the conversation goes on.
const fakeHelper = `#!/bin/bash
say() { printf '\033]7501;state=%s\033\\' "$1"; }
echo "$@" >> "$CODEX_HOME/argv"
while [ $# -gt 0 ]; do case "$1" in -c|--model) shift 2;; *) break;; esac; done
if [ "$1" = resume ]; then id=$2; shift 2; else id=$TENGEN_TERMINAL_ID; fi
[ "$1" = -- ] && shift
task=${1%%$'\n'*}
mkdir -p "$CODEX_HOME/sessions"; log="$CODEX_HOME/sessions/rollout-$id.jsonl"
say working
[ -e "$log" ] || printf '{"type":"session_meta","payload":{"id":"%s","timestamp":"%s","cwd":"%s"}}\n' "$id" "$(date -u +%Y-%m-%dT%H:%M:%S.%NZ)" "$PWD" > "$log"
printf '{"type":"event_msg","payload":{"type":"user_message","message":"x"}}\n' >> "$log"
out=$(eval "$task" 2>&1 | tr '\n"' ' .') || true
[ "$task" = crash ] && exit 3
printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"did it: %s"}}\n' "$out" >> "$log"
say done
exec sleep 60
`

// Stands in for Claude Code as the lead: it only reports that it rests, and
// notes what it is told.
const fakeLead = `#!/bin/bash
printf '\033]7501;state=working\033\\\033]7501;state=done\033\\'
while read -r line; do echo "$line" >> "$CODEX_HOME/told"; done
`

func init() { wakeAfter = 200 * time.Millisecond }

type teamEnv struct {
	*env
	dir, data, lead string
	ws              store.Workspace
}

func team(t *testing.T, folder, planFirst bool) *teamEnv {
	e := setup(t)
	data := t.TempDir()
	t.Setenv("CODEX_HOME", data)
	t.Setenv("CLAUDE_CONFIG_DIR", data)
	for name, text := range map[string]string{"helper": fakeHelper, "lead": fakeLead} {
		os.WriteFile(filepath.Join(e.home, name), []byte(text), 0o755)
	}
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":%q},"codex":{"command":%q}}}`,
		filepath.Join(e.home, "lead"), filepath.Join(e.home, "helper"))), 0o600)
	e.start()
	dir := e.repo
	if folder {
		dir, _ = filepath.EvalSymlinks(t.TempDir())
	}
	os.WriteFile(filepath.Join(dir, "a.txt"), []byte("1\n2\n3\n4\n5\n"), 0o644)
	if !folder {
		c := exec.Command("git", "commit", "-qam", "five")
		c.Dir = dir
		c.Run()
	}
	repo, err := e.hub.AddRepo(dir)
	if err != nil {
		t.Fatal(err)
	}
	made, err := e.hub.CreateTask(NewTask{RepoID: repo.ID, Name: "the task", Prompt: "do it", Lead: &store.Member{Agent: "claude", Model: "opus"},
		Team: []store.Member{{Agent: "codex", Model: "small"}}, PlanFirst: planFirst})
	if err != nil || len(made) != 1 {
		t.Fatal(made, err)
	}
	st := e.until("lead", func(s State) bool { return len(s.Terminals) == 1 && s.Terminals[0].Running })
	return &teamEnv{e, dir, data, st.Terminals[0].ID, made[0]}
}

func (e *teamEnv) tool(name string, a ToolArgs) (string, error) {
	var out struct{ Text string }
	err := e.call("POST", "/api/terminals/"+e.lead+"/tools/"+name, a, &out)
	return out.Text, err
}

func (e *teamEnv) ok(want, name string, a ToolArgs) string {
	e.t.Helper()
	got, err := e.tool(name, a)
	if err != nil || !strings.Contains(got, want) {
		e.t.Fatalf("%s: %q %v, want %q", name, got, err, want)
	}
	return got
}

func (e *teamEnv) refused(want, name string, a ToolArgs) {
	e.t.Helper()
	if got, err := e.tool(name, a); err == nil || !strings.Contains(err.Error(), want) {
		e.t.Errorf("%s: %q %v, want an error with %q", name, got, err, want)
	}
}

// begin starts a helper and returns its id.
func (e *teamEnv) begin(a ToolArgs) string {
	e.t.Helper()
	a.Agent = "codex"
	return strings.Fields(e.ok("Started helper", "start", a))[2]
}

func TestTeam(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Run(fmt.Sprintf("folder=%v", folder), func(t *testing.T) { testTeam(t, folder) })
	}
}

func testTeam(t *testing.T, folder bool) {
	e := team(t, folder, true)

	// Nobody starts before the user has agreed.
	e.refused("submit a plan first", "start", ToolArgs{Agent: "codex", Task: "true"})
	answers := make(chan string, 1)
	propose := func(plan string) {
		go func() { s, err := e.tool("plan", ToolArgs{Plan: plan}); answers <- fmt.Sprint(s, err) }()
		e.until("plan", func(s State) bool {
			x := s.Terminals[0]
			return x.Status.State == status.Blocked && x.Status.Kind == "plan" && x.Unread && x.Plan == plan
		})
	}
	decide := "/api/terminals/" + e.lead + "/plan"
	propose("first")
	if e.call("POST", decide, map[string]any{"approve": false}, nil) == nil {
		t.Error("asked for changes without saying which")
	}
	e.must("POST", decide, map[string]any{"approve": false, "note": "shorter"}, nil)
	if s := <-answers; !strings.Contains(s, "wants changes: shorter") {
		t.Error(s)
	}
	propose("second")
	e.must("POST", decide, map[string]any{"approve": true}, nil)
	if s := <-answers; !strings.Contains(s, "approved") {
		t.Error(s)
	}
	if e.call("POST", decide, map[string]any{"approve": true}, nil) == nil {
		t.Error("decided twice")
	}

	// Helpers work on copies and see what the lead has so far.
	os.WriteFile(filepath.Join(e.ws.Path, "draft.txt"), []byte("from lead\n"), 0o644)
	e.refused("not in your team", "start", ToolArgs{Agent: "Gemini", Task: "true"})
	e.refused("not a model name", "start", ToolArgs{Agent: "codex", Task: "true", Model: "--evil"})
	one := e.begin(ToolArgs{Task: "cat draft.txt; echo one > one.txt; sed -i s/1/one/ a.txt", Name: "first part"})
	e.ok("did it: from lead", "wait", ToolArgs{})
	two := e.begin(ToolArgs{Task: "sed -i 's/1/TWO/;s/5/five/' a.txt", Model: "big"})
	news := e.ok("Files changed in its copy: a.txt (modified)", "wait", ToolArgs{})
	if !strings.Contains(news, two) || !strings.Contains(news, "No other helper is at work") {
		t.Error(news)
	}
	if read(t, e.ws.Path, "a.txt") != "1\n2\n3\n4\n5\n" {
		t.Error("a helper changed the files of the lead")
	}
	argv := read(t, e.data, "argv")
	if !strings.Contains(argv, "--model small") || !strings.Contains(argv, "--model big") {
		t.Errorf("models: %s", argv)
	}
	for _, x := range e.hub.Snapshot().Terminals[1:] {
		if x.Running || x.Unread || x.Parent != e.lead || x.WorkspaceID == e.ws.ID || !strings.HasPrefix(x.Answer, "did it") {
			t.Errorf("%+v", x)
		}
	}

	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	e.ok("changed on both sides: a.txt", "merge", ToolArgs{Helper: two})
	e.refused("conflict markers in a.txt", "start", ToolArgs{Agent: "codex", Task: "true"})
	if _, err := e.hub.Accept(e.ws.ID, false); err == nil {
		t.Error("applied conflict markers")
	}
	os.WriteFile(filepath.Join(e.ws.Path, "a.txt"), []byte("one and two\n2\n3\n4\nfive\n"), 0o644)

	// A follow-up goes to the same helper, on the current files.
	e.ok("goes on", "message", ToolArgs{Helper: one, Message: "cat a.txt; echo more >> one.txt"})
	e.refused("still working", "merge", ToolArgs{Helper: one})
	e.ok("did it: one and two", "wait", ToolArgs{})
	e.ok("one.txt", "merge", ToolArgs{Helper: one})
	if read(t, e.ws.Path, "one.txt") != "one\nmore\n" {
		t.Error("the follow-up is missing")
	}
	if !strings.Contains(read(t, e.data, "argv"), "resume "+one) {
		t.Error("the helper did not continue its conversation")
	}
	var d struct{ Files []struct{ Path string } }
	for _, x := range e.hub.Snapshot().Terminals[1:] { // what each did stays visible
		e.must("GET", "/api/workspaces/"+x.WorkspaceID+"/diff", nil, &d)
		if len(d.Files) != 1 {
			t.Errorf("%s: %+v", x.Name, d)
		}
	}
	e.refused("no helper", "message", ToolArgs{Helper: "x", Message: "y"})
	one = e.begin(ToolArgs{Task: "crash"})
	e.ok(one+" (codex, crash) failed", "wait", ToolArgs{})
	e.ok("No helper is at work", "wait", ToolArgs{})

	var log []string
	for _, x := range must(e.hub.terminal(e.lead)).Log {
		if x.At.IsZero() || x.Helper == "" {
			t.Errorf("%+v", x)
		}
		log = append(log, x.Kind)
	}
	if got := strings.Join(log, " "); got != "start done start done merge merge more done merge start failed" {
		t.Errorf("log: %s", got)
	}

	// The user gets one commit, and may go on.
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/accept", struct{}{}, nil)
	if read(t, e.dir, "one.txt") != "one\nmore\n" || read(t, e.dir, "a.txt") != "one and two\n2\n3\n4\nfive\n" || read(t, e.dir, "draft.txt") == "" {
		t.Error("wrong files after applying")
	}
	if !folder {
		c := exec.Command("git", "log", "--format=%an %s")
		c.Dir = e.dir
		if out, _ := c.Output(); string(out) != "T the task\nT five\nT init\n" {
			t.Errorf("history: %s", out)
		}
	}
	e.ok("goes on", "message", ToolArgs{Helper: two, Message: "echo later > one.txt"})
	e.ok("did it", "wait", ToolArgs{})
	e.ok("one.txt", "merge", ToolArgs{Helper: two})
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/accept", struct{}{}, nil)
	if read(t, e.dir, "one.txt") != "later\n" {
		t.Error("the second result is missing")
	}
	e.must("DELETE", "/api/workspaces/"+e.ws.ID, nil, nil)
	if s := e.hub.Snapshot(); len(s.Terminals) != 0 || len(s.Workspaces) != 1 {
		t.Errorf("left behind: %+v", s)
	}
	if left, _ := filepath.Glob(filepath.Join(e.home, "worktrees", "*", "*")); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestTeamQuestions(t *testing.T) {
	e := team(t, true, false)
	for _, x := range e.hub.Tools(must(e.hub.terminal(e.lead))) {
		if x.Name == "plan" {
			t.Error("a plan is offered though the user wants none")
		}
	}
	// The helper asks through the API, like its tool does.
	ask := fmt.Sprintf(`curl -s -H 'Authorization: Bearer %s' -d '{"question":"red or blue?"}' %s/api/terminals/$TENGEN_TERMINAL_ID/tools/ask_lead`, token, e.url)
	id := e.begin(ToolArgs{Task: ask})
	slow := e.begin(ToolArgs{Task: "sleep 1.2; echo slow"})
	e.ok("asks: red or blue?", "wait", ToolArgs{})
	if s := e.hub.Snapshot(); s.Terminals[1].Question != "red or blue?" {
		t.Errorf("%+v", s.Terminals[1])
	}
	e.ok("goes on", "message", ToolArgs{Helper: id, Message: "blue"})
	all := e.ok("did it", "wait", ToolArgs{})
	if strings.Contains(all, "Still at work") {
		all += e.ok("did it", "wait", ToolArgs{})
	}
	if !strings.Contains(all, "The lead answers: blue") || !strings.Contains(all, "did it: slow") || !strings.Contains(all, slow) {
		t.Error(all)
	}

	// A lead that rests while a helper has news is told so.
	e.begin(ToolArgs{Task: "echo hello"})
	e.until("wake", func(State) bool {
		raw, _ := os.ReadFile(filepath.Join(e.data, "told"))
		return strings.Contains(string(raw), "news from your helpers")
	})
	e.ok("did it: hello", "wait", ToolArgs{})

	// At most four at a time.
	for range maxActive {
		e.begin(ToolArgs{Task: "sleep 30"})
	}
	e.refused("4 helpers are at work", "start", ToolArgs{Agent: "codex", Task: "true"})
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	if _, err := e.hub.CallTool(ctx, e.lead, "wait", ToolArgs{}); err == nil {
		t.Error("wait returned without news")
	}
	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if s := e.hub.Snapshot(); len(s.Terminals) != 0 {
		t.Errorf("%+v", s.Terminals)
	}
}

// The user talks to helpers, and their lead gets to know what was said.
func TestTellHelper(t *testing.T) {
	e := team(t, true, false)
	tell := func(id, text string) error {
		return e.call("POST", "/api/terminals/"+id+"/say", map[string]string{"text": text}, nil)
	}
	if tell(e.lead, "hello") == nil || tell("nobody", "hello") == nil {
		t.Error("told somebody who is no helper")
	}
	log := func() (out []string) {
		for _, x := range must(e.hub.terminal(e.lead)).Log {
			out = append(out, x.Kind+" "+x.Text)
		}
		return
	}

	// In place of the lead.
	ask := e.begin(ToolArgs{Task: fmt.Sprintf(`curl -s -H 'Authorization: Bearer %s' -d '{"question":"red or blue?"}' %s/api/terminals/$TENGEN_TERMINAL_ID/tools/ask_lead`, token, e.url)})
	e.ok("asks: red or blue?", "wait", ToolArgs{})
	if tell(ask, " ") == nil {
		t.Error("told nothing")
	}
	if err := tell(ask, "green"); err != nil {
		t.Fatal(err)
	}
	news := e.ok("", "wait", ToolArgs{})
	if !strings.Contains(news, "did it") {
		news += e.ok("did it", "wait", ToolArgs{})
	}
	if !strings.Contains(news, "answered the question of helper "+ask) || !strings.Contains(news, "The user answers: green") {
		t.Error(news)
	}

	// While it works. This one reads it only after its answer, which must not end it.
	late := e.begin(ToolArgs{Task: `(sleep 2; read -r m </dev/tty; printf '{"type":"event_msg","payload":{"type":"user_message","message":"%s"}}\n' "$m" >> "$log"; sleep 1; printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"late: %s"}}\n' "$m" >> "$log") >/dev/null 2>&1 & sleep 1; echo first`})
	e.until("work", func(s State) bool { return s.Terminals[len(s.Terminals)-1].Status.State == status.Working })
	if err := tell(late, "use blue"); err != nil {
		t.Fatal(err)
	}
	news = e.ok("told helper "+late, "wait", ToolArgs{})
	if !strings.Contains(news, "late: use blue") {
		e.ok("late: use blue", "wait", ToolArgs{})
	}

	// When it is done. The lead rests and is woken up.
	os.Remove(filepath.Join(e.data, "told"))
	if err := tell(ask, "echo more"); err != nil {
		t.Fatal(err)
	}
	e.until("wake", func(State) bool {
		raw, _ := os.ReadFile(filepath.Join(e.data, "told"))
		return strings.Contains(string(raw), "The user has talked to one of your helpers")
	})
	news = e.ok("more to do: echo more", "wait", ToolArgs{})
	if !strings.Contains(news, "did it: more") {
		e.ok("did it: more", "wait", ToolArgs{})
	}
	if got := strings.Join(log(), "\n"); !strings.Contains(got, "you-reply green") || !strings.Contains(got, "you use blue") || !strings.Contains(got, "you-more echo more") {
		t.Error(got)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

// Helpers may have helpers, up to the number of levels that was chosen.
func TestNestedHelpers(t *testing.T) {
	e := team(t, true, false)
	if err := e.hub.editTerminal(e.lead, func(t *store.Terminal) { t.Levels = 2 }); err != nil {
		t.Fatal(err)
	}
	call := fmt.Sprintf(`call() { curl -s -H 'Authorization: Bearer %s' -d "$2" %s/api/terminals/$TENGEN_TERMINAL_ID/tools/$1; }; `, token, e.url)
	inner := `call start '{\"agent\":\"codex\",\"task\":\"true\"}' | grep -c error; echo deep > deep.txt; echo inner`
	outer := call + `s=$(call start '{"agent":"codex","name":"deep","task":"` + strings.ReplaceAll(strings.ReplaceAll(call, `"`, `\"`), `'`, `'\''`) + strings.ReplaceAll(inner, `'`, `'\''`) + `"}'); id=$(echo "$s" | grep -oE 'helper [0-9a-f]+' | cut -d' ' -f2); call wait '{}'; call merge "{\"helper\":\"$id\"}"; echo outer`
	mid := e.begin(ToolArgs{Task: outer})
	got := e.ok("outer", "wait", ToolArgs{})
	if !strings.Contains(got, "did it: 1 inner") || !strings.Contains(got, "Now in your folder: deep.txt") || !strings.Contains(got, "Files changed in its copy: deep.txt") || strings.Contains(got, "Started helper") {
		t.Error(got)
	}
	st := e.hub.Snapshot()
	if len(st.Terminals) != 3 || st.Terminals[1].Levels != 1 || len(st.Terminals[1].Team) != 1 || len(st.Terminals[2].Team) != 0 || st.Terminals[2].Parent != mid {
		t.Errorf("%+v", st.Terminals)
	}
	e.ok("deep.txt", "merge", ToolArgs{Helper: mid})
	if _, err := os.Stat(filepath.Join(e.ws.Path, "deep.txt")); err != nil {
		t.Error(err)
	}

	// One that rests while its own helper works has not finished.
	early := call + `call start '{"agent":"codex","task":"sleep 1; echo late"}' >/dev/null; echo early`
	id, begun := e.begin(ToolArgs{Task: early}), time.Now()
	e.until("rest", func(s State) bool {
		x := s.Terminals[3]
		return len(s.Terminals) == 5 && x.ID == id && x.Status.State == status.Done && s.Terminals[4].Running
	})
	if !e.hub.isActive(id) {
		t.Error("taken for finished")
	}
	e.ok("early", "wait", ToolArgs{})
	if time.Since(begun) < time.Second {
		t.Error("did not wait for the helper of the helper")
	}
	e.must("DELETE", "/api/workspaces/"+e.ws.ID+"?force=1", nil, nil)
	if s := e.hub.Snapshot(); len(s.Terminals) != 0 || len(s.Workspaces) != 1 {
		t.Errorf("%+v %+v", s.Terminals, s.Workspaces)
	}
}

// The user has given parts to two models of one agent.
func TestNamedModels(t *testing.T) {
	e := team(t, true, false)
	if err := e.hub.editTerminal(e.lead, func(t *store.Terminal) {
		t.Team = []store.Member{{Agent: "codex", As: "Codex"}, {Agent: "codex", Model: "gpt-6.2-sol", As: "GPT-6.2-Sol"}}
	}); err != nil {
		t.Fatal(err)
	}
	e.refused("@Codex is default, @GPT-6.2-Sol is gpt-6.2-sol", "start", ToolArgs{Agent: "codex", Task: "true"})
	for given, want := range map[ToolArgs]string{
		{Agent: "codex", Model: "default"}:     "",
		{Agent: "codex", Model: "GPT-6.2-Sol"}: "gpt-6.2-sol",
		{Agent: "@GPT-6.2-Sol"}:                "gpt-6.2-sol",
	} {
		given.Task = "true"
		id := strings.Fields(e.ok("Started helper", "start", given))[2]
		if x := must(e.hub.terminal(id)); x.Agent != "codex" || x.Model != want {
			t.Errorf("%+v: %s %q", given, x.Agent, x.Model)
		}
	}
}
