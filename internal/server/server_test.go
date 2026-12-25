package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"tengen/internal/status"
	"tengen/internal/store"

	"github.com/coder/websocket"
)

const token = "0123456789abcdef0123456789abcdef"

// The fake agent speaks OSC 7501 like the real ones. It writes its task to a
// file, then answers every line it is given.
const fakeAgent = `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
[ "$1" = --resume ] && { echo "resumed $2"; say idle; exec cat; }
[ "$1" = --session-id ] && { echo "session $2"; shift 2; }
[ "$1" = -- ] && shift
say working
printf '%s\n' "$1" > task.txt
say done
while read -r line; do say working; printf '%s\n' "$line" >> inbox.txt; say done; done
`

type env struct {
	t    *testing.T
	hub  *Hub
	url  string
	home string
	repo string
}

func setup(t *testing.T) *env {
	t.Helper()
	home, _ := filepath.EvalSymlinks(t.TempDir())
	bin := filepath.Join(home, "fake")
	if err := os.WriteFile(bin, []byte(fakeAgent), 0o755); err != nil {
		t.Fatal(err)
	}
	cfg := fmt.Sprintf(`{"agents":{"fake":{"command":%q,"promptArgs":["--","{prompt}"],"sessionArgs":["--session-id","{session}"],"resumeArgs":["--resume","{session}"]}}}`, bin)
	os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0o600)
	repo := filepath.Join(home, "proj")
	os.Mkdir(repo, 0o755)
	os.WriteFile(filepath.Join(repo, "a.txt"), []byte("one\n"), 0o644)
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"config", "user.name", "T"}, {"config", "user.email", "t@example.com"}, {"add", "-A"}, {"commit", "-qm", "init"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", args, out)
		}
	}
	e := &env{t: t, home: home, repo: repo}
	e.start()
	return e
}

func (e *env) start() {
	hub, err := NewHub(e.home)
	if err != nil {
		e.t.Fatal(err)
	}
	hub.FeedToken = "reader"
	srv := httptest.NewServer(hub.Handler(token, fstest.MapFS{"index.html": {Data: []byte("ui")}}))
	e.hub, e.url = hub, srv.URL
	e.t.Cleanup(func() {
		hub.Close()
		srv.Close()
		hub.teamMu.Lock() // files may still be marked, in a folder that goes away now
		hub.teamMu.Unlock()
	})
}

func (e *env) call(method, path string, in, out any) error {
	raw, _ := json.Marshal(in)
	req, _ := http.NewRequest(method, e.url+path, bytes.NewReader(raw))
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		var m map[string]string
		json.NewDecoder(resp.Body).Decode(&m)
		return fmt.Errorf("%d %s", resp.StatusCode, m["error"])
	}
	if out != nil {
		return json.NewDecoder(resp.Body).Decode(out)
	}
	return nil
}

func (e *env) must(method, path string, in, out any) {
	e.t.Helper()
	if err := e.call(method, path, in, out); err != nil {
		e.t.Fatalf("%s %s: %v", method, path, err)
	}
}

func (e *env) until(what string, ok func(State) bool) State {
	e.t.Helper()
	var st State
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if st = e.hub.Snapshot(); ok(st) {
			return st
		}
	}
	e.t.Fatalf("timed out waiting for %s: %+v", what, st.Terminals)
	return st
}

func allDone(n int) func(State) bool {
	return func(s State) bool {
		done := 0
		for _, t := range s.Terminals {
			if t.Status.State == status.Done && t.Status.Reported && t.Unread {
				done++
			}
		}
		return done == n
	}
}

func read(t *testing.T, elem ...string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(elem...))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestHeadline(t *testing.T) {
	for in, want := range map[string]string{"# Done: `a`\n\nmore": "Done: a", "\n| a |\n- **Only** this ([index.html](file:///C:/x/index.html))": "Only this (index.html)", "a[1] (b)": "a[1] (b)", "": ""} {
		if got := headline(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

func TestFanOutReviewAndRemove(t *testing.T) {
	t.Parallel()
	e := setup(t)
	var repo store.Repo
	e.must("POST", "/api/repos", map[string]string{"path": e.repo}, &repo)
	e.must("PATCH", "/api/repos/"+repo.ID, map[string]string{"baseBranch": "main", "setup": `basename "$TENGEN_REPO_PATH" > setup.txt`}, nil)

	var made []store.Workspace
	e.must("POST", "/api/workspaces", NewTask{RepoID: repo.ID, Prompt: "Fix the 'login' bug; $(touch pwned)\nsecond line", Agents: []AgentCount{{Agent: "fake", Count: 2}}}, &made)
	if len(made) != 2 || made[0].Branch != "nw/fix-the-login-bug-touch-pwned" || made[1].Branch != made[0].Branch+"-2" {
		t.Fatalf("%+v", made)
	}
	st := e.until("both agents", allDone(2))
	for _, w := range made {
		if got := read(t, w.Path, "task.txt"); got != "Fix the 'login' bug; $(touch pwned)\nsecond line\n" {
			t.Errorf("task arrived as %q", got)
		}
		if got := read(t, w.Path, "setup.txt"); got != "proj\n" {
			t.Errorf("setup: %q", got)
		}
	}
	term := st.Terminals[0]
	news := e.hub.News()
	if len(news) != 2 || news[0].ID != term.ID || news[0].State != "done" || news[0].Name != made[0].Name {
		t.Errorf("%+v", news)
	}
	e.must("POST", "/api/terminals/"+term.ID+"/seen", struct{}{}, nil)
	if news := e.hub.News(); len(news) != 1 {
		t.Errorf("%+v", news)
	}
	if e.hub.Snapshot().Terminals[0].Unread {
		t.Error("still unread")
	}

	id := made[0].ID
	var d struct{ Files []struct{ Path string } }
	e.must("GET", "/api/workspaces/"+id+"/diff", nil, &d)
	if len(d.Files) != 2 {
		t.Errorf("diff: %+v", d)
	}
	e.must("POST", "/api/workspaces/"+id+"/notes", store.Note{File: "task.txt", Side: "new", Line: 1, Code: "x", Body: "rename this"}, nil)
	if err := e.call("POST", "/api/workspaces/"+made[1].ID+"/notes/send", map[string]string{"terminalId": term.ID}, nil); err == nil {
		t.Error("notes reached an agent of another workspace")
	}
	e.must("POST", "/api/workspaces/"+id+"/notes/send", map[string]string{"terminalId": term.ID}, nil)
	e.until("notes cleared", func(s State) bool { return len(s.Notes) == 0 })
	e.until("notes delivered", func(State) bool {
		raw, _ := os.ReadFile(filepath.Join(made[0].Path, "inbox.txt"))
		return strings.Contains(string(raw), "task.txt:1") && strings.Contains(string(raw), "rename this")
	})

	if err := e.call("DELETE", "/api/workspaces/"+id, nil, nil); err == nil {
		t.Fatal("removed a workspace with uncommitted work")
	}
	if !e.hub.Snapshot().Terminals[0].Running {
		t.Fatal("the refusal stopped the agent")
	}
	if err := e.call("DELETE", "/api/repos/"+repo.ID, nil, nil); err == nil {
		t.Fatal("removed a repository that still has workspaces")
	}
	e.must("POST", "/api/workspaces/"+id+"/commit", map[string]string{"message": "work"}, nil)
	e.must("POST", "/api/workspaces/"+id+"/accept", struct{}{}, nil)
	if read(t, e.repo, "task.txt") == "" {
		t.Fatal("not merged")
	}
	var kept map[string]bool
	e.must("DELETE", "/api/workspaces/"+id, nil, &kept)
	if _, err := os.Stat(made[0].Path); !os.IsNotExist(err) || kept["keptBranch"] {
		t.Fatalf("%v %v", err, kept)
	}
	e.must("DELETE", "/api/workspaces/"+made[1].ID+"?force=1", nil, nil)
	e.must("DELETE", "/api/repos/"+repo.ID, nil, nil)
	if s := e.hub.Snapshot(); len(s.Repos)+len(s.Workspaces)+len(s.Terminals) != 0 {
		t.Fatalf("%+v", s)
	}
}

func TestSetupFailureStopsTheAgent(t *testing.T) {
	t.Parallel()
	e := setup(t)
	repo, err := e.hub.AddRepo(e.repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.hub.EditRepo(repo.ID, RepoEdit{BaseBranch: "main", Setup: "false\necho unreachable"}); err != nil {
		t.Fatal(err)
	}
	made, err := e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: "x", Agents: []AgentCount{{Agent: "fake", Count: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	e.until("error", func(s State) bool { return len(s.Terminals) == 1 && s.Terminals[0].Status.State == status.Error })
	if _, err := os.Stat(filepath.Join(made[0].Path, "task.txt")); err == nil {
		t.Fatal("the agent ran anyway")
	}
}

func TestResumeAfterDaemonRestart(t *testing.T) {
	t.Parallel()
	e := setup(t)
	repo, err := e.hub.AddRepo(e.repo, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: "x", Agents: []AgentCount{{Agent: "fake", Count: 1}}}); err != nil {
		t.Fatal(err)
	}
	e.until("agent", allDone(1))
	e.hub.Close()
	e.start()
	x := e.hub.Snapshot().Terminals[0]
	if x.Running || x.ExitCode != nil || x.SessionID == "" {
		t.Fatalf("%+v", x)
	}
	e.must("POST", "/api/terminals/"+x.ID+"/restart", map[string]bool{"resume": true}, nil)
	e.until("resumed", func(State) bool {
		s, err := e.hub.session(x.ID)
		return err == nil && strings.Contains(s.Text(), "resumed "+x.SessionID)
	})
	e.must("POST", "/api/terminals/"+x.ID+"/restart", map[string]bool{"resume": false}, nil)
	if e.hub.Snapshot().Terminals[0].SessionID == x.SessionID {
		t.Fatal("a new conversation reused the old id")
	}
}

func TestAuthAndOrigin(t *testing.T) {
	t.Parallel()
	e := setup(t)
	for _, auth := range []string{"", "Bearer ", "Bearer wrong"} {
		req, _ := http.NewRequest("GET", e.url+"/api/state", nil)
		req.Header.Set("Authorization", auth)
		resp, err := http.DefaultClient.Do(req)
		if err != nil || resp.StatusCode != 401 {
			t.Errorf("%q: %v %v", auth, resp.StatusCode, err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	dial := func(tok, origin string) error {
		c, _, err := websocket.Dial(ctx, e.url+"/api/events", &websocket.DialOptions{
			Subprotocols: []string{"tengen", "auth." + tok}, HTTPHeader: http.Header{"Origin": {origin}}})
		if err == nil {
			c.CloseNow()
		}
		return err
	}
	if err := dial(token, e.url); err != nil {
		t.Errorf("own origin: %v", err)
	}
	if dial(token, "http://evil.example") == nil {
		t.Error("foreign origin accepted")
	}
	if dial("wrong", e.url) == nil {
		t.Error("wrong token accepted")
	}
}

func TestTerminalSocket(t *testing.T) {
	t.Parallel()
	e := setup(t)
	if _, err := e.hub.AddRepo(e.repo, false); err != nil {
		t.Fatal(err)
	}
	var x store.Terminal
	e.must("POST", "/api/workspaces/"+e.hub.Snapshot().Workspaces[0].ID+"/terminals", map[string]string{"agent": "shell"}, &x)
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, e.url+"/api/terminals/"+x.ID+"/ws", &websocket.DialOptions{Subprotocols: []string{"tengen", "auth." + token}})
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	c.Write(ctx, websocket.MessageText, []byte(`{"type":"focus","cols":77,"rows":21}`))
	c.Write(ctx, websocket.MessageBinary, []byte("stty size; exit 3\r"))
	var out strings.Builder
	exit := false
	for {
		kind, p, err := c.Read(ctx)
		if err != nil {
			break
		}
		if kind == websocket.MessageText {
			exit = exit || strings.Contains(string(p), `"exit"`)
		} else {
			out.Write(p)
		}
	}
	if !strings.Contains(out.String(), "21 77") || !exit {
		t.Fatalf("exit=%v %q", exit, out.String())
	}
	if v := e.hub.Snapshot().Terminals[0]; v.ExitCode == nil || *v.ExitCode != 3 {
		t.Fatalf("%+v", v)
	}
}

func TestResultFilesAndAccept(t *testing.T) {
	e := setup(t)
	claudeHome := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	// Stands in for Claude Code: it reports its state and keeps a transcript.
	script := `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
[ "$1" = --permission-mode ] && shift 2
id=$2; shift 2
[ "$1" = -- ] && shift
mkdir -p "$CLAUDE_CONFIG_DIR/projects/p"
log="$CLAUDE_CONFIG_DIR/projects/p/$id.jsonl"
say working
printf '{"type":"user","message":{"content":"%s"}}\n{"type":"assistant","message":{"id":"%s","content":[{"type":"text","text":"## Answer to %s"}]}}\n' "$1" "$$" "$1" >> "$log"
echo report >> report.md
ln -sf /etc/passwd leak
say done
read -r quit
`
	bin := filepath.Join(e.home, "claude-fake")
	os.WriteFile(bin, []byte(script), 0o755)
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":%q}}}`, bin)), 0o600)
	e.start()
	var repo store.Repo
	e.must("POST", "/api/repos", map[string]string{"path": e.repo}, &repo)
	var made []store.Workspace
	e.must("POST", "/api/workspaces", NewTask{RepoID: repo.ID, Prompt: "one", Agents: []AgentCount{{Agent: "claude", Count: 2}}}, &made)
	if made[0].TaskID == "" || made[0].TaskID != made[1].TaskID {
		t.Errorf("not one task: %+v", made)
	}
	st := e.until("answers", func(st State) bool {
		return len(st.Terminals) == 2 && st.Terminals[0].Answer == "Answer to one" && st.Terminals[1].Answer == "Answer to one"
	})
	id, ws := st.Terminals[0].ID, st.Terminals[0].WorkspaceID

	// A message to an agent that has quit continues its conversation.
	e.must("POST", "/api/terminals/"+id+"/send", map[string]string{"text": "quit"}, nil)
	e.until("exit", func(st State) bool { return !st.Terminals[0].Running })
	e.must("POST", "/api/terminals/"+id+"/send", map[string]string{"text": "two"}, nil)
	e.until("second answer", func(st State) bool { return st.Terminals[0].Answer == "Answer to two" })
	var turns []struct{ Ask, Answer string }
	e.must("GET", "/api/terminals/"+id+"/result", nil, &turns)
	if len(turns) != 2 || turns[0].Ask != "one" || turns[1].Answer != "## Answer to two" {
		t.Errorf("%+v", turns)
	}

	get := func(path string) (int, string, http.Header) {
		req, _ := http.NewRequest("GET", e.url+"/api/workspaces/"+ws+"/file?path="+path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var b bytes.Buffer
		b.ReadFrom(resp.Body)
		return resp.StatusCode, b.String(), resp.Header
	}
	if code, body, hd := get("report.md"); code != 200 || body != "report\nreport\n" || hd.Get("Content-Disposition") != "attachment" {
		t.Errorf("%d %q %v", code, body, hd)
	}
	for _, bad := range []string{"leak", "../../../state.json", "/etc/passwd", ".", "none"} {
		if code, body, _ := get(bad); code == 200 {
			t.Errorf("served %s: %.40q", bad, body)
		}
	}

	e.must("POST", "/api/workspaces/"+ws+"/accept", nil, nil)
	if got := read(t, e.repo, "report.md"); got != "report\nreport\n" {
		t.Errorf("not merged: %q", got)
	}
	e.until("accepted", func(st State) bool { return st.Workspaces[1].Accepted && !st.Workspaces[2].Accepted })
}

func TestDelegate(t *testing.T) {
	e := setup(t)
	data := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", data)
	t.Setenv("CODEX_HOME", data)
	// One script stands in for both. The task says how to behave.
	script := `#!/bin/sh
say() { printf '\033]7501;state=%s\033\\' "$1"; }
for task; do :; done
case "$task" in lead*) say working; exec sleep 60;; esac
say working
id=$$; now=$(date -u +%Y-%m-%dT%H:%M:%S.999Z)
case "$task" in
crash) exit 3;;
hang) echo $$ > hang.pid; exec sleep 60;;
ask) say blocked; read -r reply; say working;;
esac
mkdir -p "$CODEX_HOME/sessions"
{ printf '{"type":"session_meta","payload":{"id":"%s","timestamp":"%s","cwd":"%s"}}\n' "$id" "$now" "$PWD"
printf '{"type":"event_msg","payload":{"type":"user_message","message":"%s"}}\n' "$task"
printf '{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"did %s"}}\n' "$task"; } > "$CODEX_HOME/sessions/rollout-$id.jsonl"
say done
exec sleep 60
`
	bin := filepath.Join(e.home, "both")
	os.WriteFile(bin, []byte(script), 0o755)
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":%q},"codex":{"command":%q},"gemini":{"command":"/none"}}}`, bin, bin)), 0o600)
	e.start()
	repo, err := e.hub.AddRepo(e.repo, false)
	if err != nil {
		t.Fatal(err)
	}
	made, err := e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: "lead", Delegate: true, Agents: []AgentCount{{Agent: "claude", Count: 1}}})
	if err != nil {
		t.Fatal(err)
	}
	lead := e.until("lead", func(s State) bool { return len(s.Terminals) == 1 }).Terminals[0].ID
	path := "/api/terminals/" + lead
	var list []Tool
	e.must("GET", path+"/tools", nil, &list)
	if len(list) != 1 || list[0].Name != "delegate" || !strings.Contains(string(list[0].InputSchema), `"enum":["codex"]`) {
		t.Fatalf("delegates: %+v", list)
	}
	ask := func(agent, task string) (string, error) {
		var out struct{ Text string }
		err := e.call("POST", path+"/tools/delegate", map[string]string{"agent": agent, "task": task}, &out)
		return out.Text, err
	}

	// Two at once in one folder must not swap their answers.
	type reply struct {
		task, answer string
		err          error
	}
	replies := make(chan reply)
	for _, task := range []string{"one", "two"} {
		go func() { a, err := ask("codex", task); replies <- reply{task, a, err} }()
	}
	for range 2 {
		if r := <-replies; r.err != nil || r.answer != "did "+r.task {
			t.Errorf("%+v", r)
		}
	}
	for _, x := range e.hub.Snapshot().Terminals[1:] {
		if x.Running || x.Unread || x.Parent != lead || !strings.HasPrefix(x.Answer, "did ") || x.WorkspaceID != made[0].ID {
			t.Errorf("%+v", x)
		}
		if err := e.call("POST", "/api/terminals/"+x.ID+"/tools/delegate", map[string]string{"agent": "claude", "task": "x"}, nil); err == nil {
			t.Error("a delegated agent could delegate")
		}
	}

	if err := e.call("POST", path+"/tools/delegate", ToolArgs{Agent: "codex", Model: "GPT-6.2-Sol", Task: "three"}, nil); err != nil {
		t.Error(err)
	}
	if x := e.hub.Snapshot().Terminals; x[len(x)-1].Model != "gpt-6.2-sol" {
		t.Errorf("model: %+v", x[len(x)-1])
	}

	for _, bad := range [][2]string{{"claude", "x"}, {"gemini", "x"}, {"codex", " "}, {"codex", "crash"}} {
		if a, err := ask(bad[0], bad[1]); err == nil {
			t.Errorf("%v gave %q", bad, a)
		}
	}

	// A question goes to the user, and the caller waits for it.
	go func() { a, err := ask("codex", "ask"); replies <- reply{"ask", a, err} }()
	st := e.until("question", func(s State) bool {
		x := s.Terminals[len(s.Terminals)-1]
		return x.Status.State == status.Blocked && x.Unread
	})
	e.must("POST", "/api/terminals/"+st.Terminals[len(st.Terminals)-1].ID+"/send", map[string]string{"text": "yes"}, nil)
	if r := <-replies; r.err != nil || r.answer != "did ask" {
		t.Errorf("%+v", r)
	}

	// When the caller gives up, the work stops.
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _, err := e.hub.Delegate(ctx, lead, "codex", "", "hang"); replies <- reply{err: err} }()
	e.until("hang", func(State) bool { _, err := os.Stat(filepath.Join(made[0].Path, "hang.pid")); return err == nil })
	cancel()
	if r := <-replies; r.err == nil {
		t.Error("no error after cancel")
	}
	if x := e.hub.Snapshot().Terminals; x[len(x)-1].Running {
		t.Error("still running after cancel")
	}
}

func TestPlainFolder(t *testing.T) {
	e := setup(t)
	t.Setenv("HOME", t.TempDir()) // no Git identity
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	put := func(name, text string) {
		os.MkdirAll(filepath.Dir(filepath.Join(dir, name)), 0o755)
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	put("笔记/计划 one.md", "a\nb\nc\n")
	put("win.txt", "x\r\ny\r\n")
	put(".gitattributes", "*.txt text eol=lf\n")
	put("node_modules/big.js", "x")

	for bad, why := range map[string]string{"/": "too broad", e.home: "too broad", os.Getenv("HOME"): "too broad", filepath.Join(e.home, "worktrees-x"): "", filepath.Join(dir, "win.txt"): ""} {
		if _, err := e.hub.AddRepo(bad, false); err == nil || !strings.Contains(err.Error(), why) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	nested := t.TempDir()
	exec.Command("git", "init", "-q", filepath.Join(nested, "sub")).Run()
	if _, err := e.hub.AddRepo(nested, false); err == nil || !strings.Contains(err.Error(), "sub inside") {
		t.Errorf("nested repository: %v", err)
	}
	if left, _ := os.ReadDir(filepath.Join(e.home, "folders")); len(left) != 0 {
		t.Errorf("a refused folder left %v", left)
	}

	repo, err := e.hub.AddRepo(dir, false)
	if err != nil || !repo.Folder {
		t.Fatalf("%+v %v", repo, err)
	}
	if again, err := e.hub.AddRepo(dir, false); err != nil || again.ID != repo.ID {
		t.Errorf("added twice: %+v %v", again, err)
	}
	put("late.txt", "added after the folder\n")
	made, err := e.hub.CreateTask(NewTask{RepoID: repo.ID, Prompt: "write", Agents: []AgentCount{{Agent: "fake", Count: 3}}})
	if err != nil {
		t.Fatal(err)
	}
	e.until("agents", allDone(3))
	w := made[0]
	if read(t, w.Path, "win.txt") != "x\r\ny\r\n" || read(t, w.Path, "late.txt") == "" || read(t, w.Path, "笔记", "计划 one.md") != "a\nb\nc\n" {
		t.Error("the copy differs from the folder")
	}
	if _, err := os.Stat(filepath.Join(w.Path, "node_modules")); err == nil {
		t.Error("copied node_modules")
	}
	if same, err := e.hub.AddRepo(w.Path, false); err != nil || same.ID != repo.ID {
		t.Errorf("from a worktree: %+v %v", same, err)
	}
	if _, err := os.Stat(filepath.Join(dir, "task.txt")); err == nil {
		t.Error("the folder changed before the result was applied")
	}

	// The user goes on working in the folder while the agent does.
	os.WriteFile(filepath.Join(w.Path, "笔记", "计划 one.md"), []byte("a\nb\nC\n"), 0o644)
	os.Remove(filepath.Join(w.Path, "late.txt"))
	put("笔记/计划 one.md", "A\nb\nc\n1\n2\n3\n")
	put("mine.txt", "mine")
	var d struct{ Files []struct{ Path string } }
	e.must("GET", "/api/workspaces/"+w.ID+"/diff", nil, &d)
	if len(d.Files) != 3 {
		t.Errorf("%+v", d)
	}
	if _, err := e.hub.AcceptAll(w.ID, false); err == nil || !strings.Contains(err.Error(), "same places") {
		t.Fatalf("overlapping edits: %v", err)
	}
	if got := read(t, dir, "笔记", "计划 one.md"); got != "A\nb\nc\n1\n2\n3\n" {
		t.Fatalf("a refused result touched the folder: %q", got)
	}
	put("笔记/计划 one.md", "a\nb\nc\n") // back to what the agent saw
	e.must("POST", "/api/workspaces/"+w.ID+"/accept", struct{}{}, nil)
	if read(t, dir, "笔记", "计划 one.md") != "a\nb\nC\n" || read(t, dir, "mine.txt") != "mine" || read(t, dir, "task.txt") != "write\n" || read(t, dir, "win.txt") != "x\r\ny\r\n" || read(t, dir, "node_modules", "big.js") != "x" {
		t.Error("wrong content after applying")
	}
	if _, err := os.Stat(filepath.Join(dir, "late.txt")); err == nil {
		t.Error("a deleted file is still there")
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
		t.Error("the folder became a repository")
	}

	// A result nobody applied needs a confirmation, also when it was committed.
	e.must("DELETE", "/api/workspaces/"+w.ID, nil, nil)
	e.must("POST", "/api/workspaces/"+made[1].ID+"/commit", map[string]string{"message": "x"}, nil)
	for _, w := range made[1:] {
		if err := e.call("DELETE", "/api/workspaces/"+w.ID, nil, nil); err == nil {
			t.Error("dropped a result without asking")
		}
		var kept map[string]bool
		e.must("DELETE", "/api/workspaces/"+w.ID+"?force=1", nil, &kept)
		if kept["keptBranch"] {
			t.Error("left a branch behind")
		}
	}
	e.must("DELETE", "/api/repos/"+repo.ID, nil, nil)
	if left, _ := os.ReadDir(filepath.Join(e.home, "folders")); len(left) != 0 || read(t, dir, "mine.txt") != "mine" {
		t.Errorf("after removing: %v", left)
	}
}

func TestFolders(t *testing.T) {
	e := setup(t)
	home, _ := filepath.EvalSymlinks(t.TempDir())
	t.Setenv("HOME", home)
	for _, d := range []string{"b", "A 资料", ".hidden", "code/.git"} {
		os.MkdirAll(filepath.Join(home, d), 0o755)
	}
	os.WriteFile(filepath.Join(home, "file.txt"), nil, 0o644)
	os.Symlink(filepath.Join(home, "b"), filepath.Join(home, "link"))
	os.Symlink("/none", filepath.Join(home, "broken"))
	var l FolderList
	e.must("GET", "/api/folders", nil, &l)
	var names []string
	for _, f := range l.Folders {
		names = append(names, fmt.Sprint(f.Name, f.Git))
	}
	if got := strings.Join(names, ","); got != "A 资料false,bfalse,codetrue,linkfalse" || l.Path != home || !l.TooBroad || l.Parent != filepath.Dir(home) {
		t.Errorf("%s %+v", got, l)
	}
	l = FolderList{}
	e.must("GET", "/api/folders?path="+url.QueryEscape(filepath.Join(home, "A 资料")), nil, &l)
	if l.TooBroad || l.Name != "A 资料" || l.Folders == nil || len(l.Folders) != 0 {
		t.Errorf("%+v", l)
	}
	l = FolderList{}
	e.must("GET", "/api/folders?path=/", nil, &l)
	if l.Parent != "" || !l.TooBroad {
		t.Errorf("%+v", l)
	}
	for _, bad := range []string{"relative", "/none", home + "/file.txt"} {
		if err := e.call("GET", "/api/folders?path="+url.QueryEscape(bad), nil, nil); err == nil {
			t.Errorf("listed %s", bad)
		}
	}
}
