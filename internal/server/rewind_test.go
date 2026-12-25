package server

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// Stands in for Claude Code and Codex. It runs what it is told in a shell and
// answers with the output and with all it was asked in its conversation, as a
// model would see it. Codex can fork.
const fakeRewinder = `#!/bin/bash
say() { printf '\033]7501;state=%s\033\\' "$1"; }
me=${0##*/}; id=; now() { date -u +%Y-%m-%dT%H:%M:%S.%NZ; }
if [ "$1" = app-server ]; then
  [ -e "$DATA/nofork" ] && { while read -r l; do case "$l" in *thread/fork*) echo '{"id":2,"error":{"message":"no such thing"}}';; *'"id":1'*) echo '{"id":1,"result":{}}';; esac; done; exit; }
  while read -r l; do case "$l" in
  *'"id":1'*) echo '{"id":1,"result":{}}';;
  *thread/fork*) from=$(sed 's/.*"threadId":"\([^"]*\)".*/\1/' <<< "$l"); at=$(sed 's/.*"beforeTurnId":"\([^"]*\)".*/\1/' <<< "$l"); new="fork-$RANDOM$RANDOM"
    old="$DATA/sessions/rollout-$from.jsonl"; n=$(grep -n "task_started.*\"$at\"" "$old" | cut -d: -f1)
    head -$((n-1)) "$old" | sed "1s/\"id\":\"$from\"/\"id\":\"$new\"/" > "$DATA/sessions/rollout-$new.jsonl"
    echo "{\"id\":2,\"result\":{\"thread\":{\"id\":\"$new\"}}}";;
  esac; done; exit
fi
while [ $# -gt 0 ]; do case "$1" in
--session-id|--resume|resume) id=$2; shift 2;; -c|--model|--mcp-config|--allowedTools|--disallowedTools|--ask-for-approval|--permission-mode|--sandbox) shift 2;; --add-dir=*) shift;; --) shift; break;; *) break;; esac; done
[ -n "$id" ] || id=new-$RANDOM$RANDOM
if [ $me = claude ]; then log="$DATA/projects/p/$id.jsonl"; else log="$DATA/sessions/rollout-$id.jsonl"; fi
mkdir -p "${log%/*}"
j() { printf '%s' "$1" | sed 's/\\/\\\\/g; s/"/\\"/g' | sed ':a;N;$!ba;s/\n/\\n/g'; }
[ $me = claude ] || [ -e "$log" ] || printf '{"type":"session_meta","payload":{"id":"%s","timestamp":"%s","cwd":"%s"}}\n' "$id" "$(now)" "$PWD" > "$log"
[ $me = claude ] && [ -e "$log" ] && last=$(tail -1 "$log" | sed 's/.*"uuid":"\([^"]*\)".*/\1/')
turn() {
  say working; u=u$RANDOM$RANDOM; q=$(j "$1"); task=${1%%$'\n'*}; task=${task%% \[*}
  if [ $me = claude ]; then printf '{"type":"user","parentUuid":"%s","sessionId":"%s","timestamp":"%s","message":{"content":"%s"},"uuid":"%s"}\n' "$last" "$id" "$(now)" "$q" "$u" >> "$log"; last=$u
  else printf '{"type":"event_msg","timestamp":"%s","payload":{"type":"task_started","turn_id":"%s"}}\n{"type":"event_msg","timestamp":"%s","payload":{"type":"user_message","message":"%s"}}\n' "$(now)" "$u" "$(now)" "$q" >> "$log"; fi
  case "$task" in slow*) if IFS= read -rsn1 -t 30 k && [ "$k" = $'\e' ]; then say idle; return; fi;; esac
  a=$(j "$(eval "$task" 2>&1)")
  if [ $me = claude ]; then v=v$RANDOM$RANDOM; printf '{"type":"assistant","parentUuid":"%s","sessionId":"%s","timestamp":"%s","message":{"id":"%s","content":[{"type":"text","text":"%s"}],"usage":{"input_tokens":100,"output_tokens":1}},"uuid":"%s"}\n' "$last" "$id" "$(now)" "$v" "$a" "$v" >> "$log"; last=$v
  else sum=$(( $(grep -c token_count "$log") * 100 + 100 )); printf '{"type":"event_msg","timestamp":"%s","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":%s}}}}\n{"type":"event_msg","timestamp":"%s","payload":{"type":"task_complete","turn_id":"%s","last_agent_message":"%s"}}\n' "$(now)" $sum "$(now)" "$u" "$a" >> "$log"; fi
  say done
}
[ -n "$1" ] && turn "$1"
while IFS= read -r line; do turn "$line"; done
`

type backEnv struct {
	*env
	ws   store.Workspace
	data string
}

func rewindable(t *testing.T, folder bool, task NewTask) *backEnv {
	t.Helper()
	e := setup(t)
	data := t.TempDir()
	for _, k := range []string{"DATA", "CODEX_HOME", "CLAUDE_CONFIG_DIR"} {
		t.Setenv(k, data)
	}
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		os.WriteFile(filepath.Join(bin, name), []byte(fakeRewinder), 0o755)
	}
	e.hub.Close()
	os.WriteFile(filepath.Join(e.home, "config.json"), []byte(fmt.Sprintf(`{"agents":{"claude":{"command":"%s/claude"},"codex":{"command":"%s/codex"}}}`, bin, bin)), 0o600)
	e.start()
	if folder {
		e.repo, _ = filepath.EvalSymlinks(t.TempDir())
		put(t, "one\n", e.repo, "a.txt")
	}
	task.RepoID = must(e.hub.AddRepo(e.repo, false)).ID
	x := &backEnv{e, must(e.hub.CreateTask(task))[0], data}
	x.answered(1)
	return x
}

func (e *backEnv) chat() []ChatTurn {
	e.t.Helper()
	var out []ChatTurn
	e.must("GET", "/api/workspaces/"+e.ws.ID+"/chat", nil, &out)
	return out
}

func (e *backEnv) asks() string {
	var out []string
	for _, x := range e.chat() {
		out = append(out, x.Ask)
	}
	return strings.Join(out, "|")
}

// answered waits until so many requests have an answer and all rests.
func (e *backEnv) answered(n int) {
	e.t.Helper()
	e.until(fmt.Sprint(n, " answers"), func(s State) bool {
		talk := e.chat()
		all := h1(e.hub.talkers(e.ws.ID))
		v, _ := e.hub.view(all.ID)
		return len(talk) == n && talk[n-1].Answer != "" && v.Status.State != status.Working
	})
}

func h1(all []store.Terminal) store.Terminal { return all[len(all)-1] }

func (e *backEnv) say(text, agent string) {
	e.t.Helper()
	n := len(e.chat())
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/chat", store.Message{Text: text, Agent: agent}, nil)
	e.answered(n + 1)
}

func (e *backEnv) back(i int, to BackTo) error {
	e.t.Helper()
	if i >= 0 {
		x := e.chat()[i]
		to.Terminal, to.Turn = x.Terminal, x.ID
	}
	return e.call("POST", "/api/workspaces/"+e.ws.ID+"/back", to, nil)
}

func (e *backEnv) view(i int) (v BackView) {
	e.t.Helper()
	q := ""
	if i >= 0 {
		x := e.chat()[i]
		q = "?terminal=" + x.Terminal + "&turn=" + x.ID
	}
	e.must("GET", "/api/workspaces/"+e.ws.ID+"/back"+q, nil, &v)
	return
}

// files tells what is in the copy, and in it where the branch is.
func (e *backEnv) files() string {
	e.t.Helper()
	all, _ := os.ReadDir(e.ws.Path)
	var out []string
	for _, f := range all {
		if f.Name() != ".git" {
			out = append(out, f.Name()+"="+strings.TrimSpace(read(e.t, e.ws.Path, f.Name())))
		}
	}
	return strings.Join(out, " ") + " @" + gitIn(e.t, e.ws.Path, "log", "-1", "--format=%s", e.ws.Branch)
}

func (e *backEnv) want(asks, files string) {
	e.t.Helper()
	if got := e.asks(); got != asks {
		e.t.Errorf("said %q\nwant %q", got, asks)
	}
	if got := e.files(); got != files {
		e.t.Errorf("files %q\nwant  %q", got, files)
	}
}

func (e *backEnv) refs() int {
	return len(strings.Fields(gitIn(e.t, e.ws.Path, "for-each-ref", "--format=%(refname)", "refs/tengen/marks")))
}

func (e *backEnv) spent() (n int) {
	for _, t := range e.hub.talkers(e.ws.ID) {
		e.hub.Result(t.ID)
		e.hub.feed.mu.Lock()
		for _, u := range e.hub.feed.used[t.ID] {
			n += u.In
		}
		e.hub.feed.mu.Unlock()
	}
	return
}

func TestGoBack(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		for _, folder := range []bool{false, true} {
			t.Run(fmt.Sprint(agent, folder), func(t *testing.T) {
				e := rewindable(t, folder, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: agent, Count: 1}}})
				base := strings.Split(e.files(), "@")[1]
				e.say("echo 2 > two; rm a.txt; echo ok", "")
				e.say("git add -A; git -c user.name=x -c user.email=x commit -qm mine; echo 3 > two; echo ok", "")
				e.say("echo 3 > two; echo ok", "")
				for i, x := range e.chat() {
					if x.Back != "files" {
						t.Error(i, x.Back)
					}
				}
				whole, files := e.asks(), e.files()
				if files != "one=1 two=3 @mine" {
					t.Fatal(files)
				}
				if v := e.view(1); v.Turns != 3 || v.Files != 2 || v.NoFiles != "" || v.Applied || v.Working || !strings.HasPrefix(v.Ask, "echo 2") {
					t.Errorf("%+v", v)
				}
				if err := e.back(1, BackTo{Files: true}); err != nil {
					t.Fatal(err)
				}
				first := "echo 1 > one; echo ok"
				e.want(first, "a.txt=one one=1 @"+base)
				if n := e.spent(); n != 400 {
					t.Error("spent", n)
				}
				w, _, _ := e.hub.workspace(e.ws.ID)
				if w.Rewound == nil || w.Rewound.Turns != 3 || !w.Rewound.Files {
					t.Errorf("%+v", w.Rewound)
				}
				if v, _ := e.hub.view(e.chat()[0].Terminal); v.Spent == nil || v.Spent.In != 300 {
					t.Errorf("%+v", v.Spent)
				}

				// It goes on from there, and knows nothing of the rest.
				e.say("cat "+e.data+"/projects/p/*.jsonl > /dev/null; echo 9 > nine; echo ok", "")
				if n := e.spent(); n != 500 {
					t.Error("spent", n)
				}
				branch := e.asks()

				// And back again, also after a restart, and once more.
				e.hub.Close()
				e.start()
				if v := e.view(-1); v.Turns != 1 || v.Files != 3 {
					t.Errorf("%+v", v)
				}
				if err := e.back(-1, BackTo{}); err != nil {
					t.Fatal(err)
				}
				e.want(whole, files)
				if n := e.spent(); n != 500 {
					t.Error("spent", n)
				}
				if e.chat()[3].Back != "files" {
					t.Error("the marks have not come back")
				}
				if err := e.back(-1, BackTo{}); err != nil {
					t.Fatal(err)
				}
				e.want(branch, "a.txt=one nine=9 one=1 @"+base)
				if err := e.back(-1, BackTo{}); err != nil {
					t.Fatal(err)
				}
				e.say("echo 5 > five; echo ok", "")
				e.want(whole+"|echo 5 > five; echo ok", "five=5 one=1 two=3 @mine")

				// To the very beginning. The next message begins anew.
				if err := e.back(0, BackTo{Files: true}); err != nil {
					t.Fatal(err)
				}
				e.want("", "a.txt=one @"+base)
				id := e.hub.talkers(e.ws.ID)[0].ID
				if e.call("POST", "/api/terminals/"+id+"/restart", map[string]bool{"resume": true}, nil) == nil {
					t.Error("a conversation was opened that is not there")
				}
				if n := e.spent(); n != 600 {
					t.Error("spent", n)
				}
				e.must("POST", "/api/workspaces/"+e.ws.ID+"/chat", store.Message{Text: "echo 7 > seven; echo ok", Agent: "claude"}, nil)
				e.answered(1)
				e.want("echo 7 > seven; echo ok", "a.txt=one seven=7 @"+base)
				if x := e.hub.talkers(e.ws.ID); len(x) != 1 || x[0].ID != id || x[0].Agent != "claude" || x[0].Fresh {
					t.Errorf("%+v", x)
				}
				if n := e.spent(); n != 700 {
					t.Error("spent", n)
				}
				if e.chat()[0].Back != "files" {
					t.Error("no way back to the new beginning")
				}
				if err := e.back(-1, BackTo{}); err != nil {
					t.Fatal(err)
				}
				e.want(whole+"|echo 5 > five; echo ok", "five=5 one=1 two=3 @mine")
				if x := e.hub.talkers(e.ws.ID)[0]; x.Agent != agent {
					t.Error(x.Agent)
				}

				// Nothing stays behind.
				if e.refs() == 0 {
					t.Error("no marks")
				}
				if _, err := e.hub.RemoveWorkspace(e.ws.ID, true); err != nil {
					t.Fatal(err)
				}
				if left, _ := filepath.Glob(filepath.Join(e.home, "marks", "*")); len(left) > 0 {
					t.Error(left)
				}
				dir := e.repo
				if folder {
					dir = e.hub.gitDir(must(e.hub.repo(e.ws.RepoID)))
				}
				if out := gitIn(t, dir, "for-each-ref", "refs/tengen/marks"); out != "" {
					t.Error(out)
				}
			})
		}
	}
}

// The user changes their mind at once, and nothing of it is left.
func TestGoBackAndForth(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "claude", Count: 1}}})
	e.say("echo 2 > two; echo ok", "")
	refs, files := e.refs(), e.files()
	for range 2 {
		if err := e.back(1, BackTo{Files: true}); err != nil {
			t.Fatal(err)
		}
		if err := e.back(-1, BackTo{}); err != nil {
			t.Fatal(err)
		}
		e.want("echo 1 > one; echo ok|echo 2 > two; echo ok", files)
		if w, _, _ := e.hub.workspace(e.ws.ID); w.Rewound != nil || e.refs() != refs || e.spent() != 200 {
			t.Errorf("%+v %d %d", w.Rewound, e.refs(), e.spent())
		}
	}
	if err := e.back(-1, BackTo{}); err == nil {
		t.Error("something came back")
	}
	// What the user changed by hand in between is kept.
	if err := e.back(1, BackTo{Files: true}); err != nil {
		t.Fatal(err)
	}
	put(t, "by hand", e.ws.Path, "mine")
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	if w, _, _ := e.hub.workspace(e.ws.ID); w.Rewound == nil || w.Rewound.Turns != 0 {
		t.Errorf("%+v", w.Rewound)
	}
	if err := e.back(-1, BackTo{}); err != nil || read(t, e.ws.Path, "mine") != "by hand" {
		t.Error(err)
	}
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}

	// Only the conversation.
	if err := e.back(1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok", files)
	if v := e.view(-1); v.NoFiles == "" || v.Files != 0 {
		t.Errorf("%+v", v)
	}
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok|echo 2 > two; echo ok", files)
}

func TestGoBackRefused(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "codex", Count: 1}}})
	e.say("echo 2 > two; echo ok", "")
	files, all := e.files(), e.asks()
	refused := func(want string, i int, to BackTo) {
		t.Helper()
		refs := e.refs()
		if err := e.back(i, to); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%v, want %s", err, want)
		}
		if got := e.asks(); got != all || e.files() != files || e.refs() != refs {
			t.Error("something has changed:", got, e.files())
		}
		if left, _ := filepath.Glob(filepath.Join(e.home, "marks", "*.going")); len(left) > 0 {
			t.Error(left)
		}
	}
	id := e.chat()[0].Terminal
	if err := e.call("POST", "/api/workspaces/"+e.ws.ID+"/back", BackTo{Terminal: id, Turn: "none"}, nil); err == nil {
		t.Error("went back to nowhere")
	}

	// Its CLI cannot do it.
	put(t, "", e.data, "nofork")
	refused("Codex could not go back", 1, BackTo{Files: true})

	// A file is in the way. Going back has begun by then.
	os.Remove(filepath.Join(e.data, "nofork"))
	turn := e.chat()[1].ID
	x := e.hub.marks.of(e.ws.ID)
	bad := *x.Marks[1]
	good := bad.Places
	bad.Places = map[string]place{e.ws.ID: {Commit: strings.Repeat("0", 40)}}
	e.hub.marks.edit(e.ws.ID, func(x *history) { x.Marks = []*Mark{x.Marks[0], &bad} })
	if err := e.call("POST", "/api/workspaces/"+e.ws.ID+"/back", BackTo{Terminal: id, Turn: turn, Files: true}, nil); err == nil {
		t.Error("went back to files that are not there")
	}
	if e.asks() != all || e.files() != files {
		t.Error("something has changed")
	}
	bad2 := bad
	bad2.Places = good
	e.hub.marks.edit(e.ws.ID, func(x *history) { x.Marks = []*Mark{x.Marks[0], &bad2} })

	// It is at work.
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/chat", store.Message{Text: "slow"}, nil)
	e.until("work", func(s State) bool { return len(e.chat()) == 3 && e.view(1).Working })
	all += "|slow"
	refused("still at work", 1, BackTo{Files: true})
	if err := e.back(1, BackTo{Files: true, Stop: true}); err != nil {
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok", "a.txt=one one=1 @init")
	e.say("echo ok", "")

	// The other way: a new conversation that is told the old one.
	put(t, "", e.data, "nofork")
	e.say("echo 4 > four; echo ok", "")
	if err := e.back(2, BackTo{Files: true, Text: true}); err != nil {
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok|echo ok", "a.txt=one one=1 @init")
	spent := e.spent()
	if e.call("POST", "/api/terminals/"+id+"/restart", map[string]bool{"resume": true}, nil) == nil {
		t.Error("the old conversation was opened")
	}
	e.say("echo new; echo ok", "")
	now := e.hub.talkers(e.ws.ID)
	if len(now) != 2 || !strings.Contains(now[1].Prompt, "echo 1 > one") || strings.Contains(now[1].Prompt, "echo 4 > four") || e.spent() != spent+100 {
		t.Errorf("%+v %d %d", now, e.spent(), spent)
	}
	if err := e.back(2, BackTo{Files: true}); err != nil { // the one before goes on, and still has to be told in words
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok|echo ok", "a.txt=one one=1 @init")
	if now := e.hub.talkers(e.ws.ID); len(now) != 1 || now[0].Until == "" || e.spent() != spent+100 {
		t.Errorf("%+v %d", now, e.spent())
	}
}

// Another agent has gone on in the meantime.
func TestGoBackToAnotherAgent(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "claude", Count: 1}}})
	e.say("echo 2 > two; echo ok", "")
	e.say("echo 3 > three; echo ok", "codex")
	e.say("echo 4 > four; echo ok", "")
	all, files := e.asks(), e.files()
	if v := e.view(1); v.Turns != 3 || v.Files != 3 {
		t.Errorf("%+v", v)
	}
	if err := e.back(2, BackTo{Files: true}); err != nil {
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok|echo 2 > two; echo ok", "a.txt=one one=1 two=2 @init")
	if now := e.hub.talkers(e.ws.ID); len(now) != 1 || now[0].Agent != "claude" || e.spent() != 400 {
		t.Errorf("%+v %d", now, e.spent())
	}
	feed := e.hub.FeedState(true)
	sums := map[string]int{}
	for _, x := range feed.Tokens {
		sums[x.Agent] += x.In
	}
	if sums["claude"] != 200 || sums["codex"] != 200 {
		t.Error(sums)
	}
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	e.want(all, files)
	if err := e.back(1, BackTo{Files: true}); err != nil {
		t.Fatal(err)
	}
	e.want("echo 1 > one; echo ok", "a.txt=one one=1 @init")
	e.say("echo ok", "")
	if e.spent() != 500 {
		t.Error(e.spent())
	}
}

func TestGoBackBehindApplied(t *testing.T) {
	for _, folder := range []bool{false, true} {
		t.Run(fmt.Sprint(folder), func(t *testing.T) {
			e := rewindable(t, folder, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "claude", Count: 1}}})
			e.say("echo 2 > two; echo ok", "")
			accept := func() {
				t.Helper()
				var out AcceptResult
				e.must("POST", "/api/workspaces/"+e.ws.ID+"/accept", map[string]bool{}, &out)
				if !out.Accepted {
					t.Fatal("not accepted")
				}
			}
			accept()
			e.say("echo 3 > three; echo ok", "")
			if v := e.view(1); !v.Applied {
				t.Errorf("%+v", v)
			}
			if err := e.back(1, BackTo{Files: true}); err == nil || !strings.Contains(err.Error(), "applied") {
				t.Error(err)
			}
			if v := e.view(2); v.Applied { // it was before that
				t.Errorf("%+v", v)
			}
			if err := e.back(1, BackTo{Files: true, Undo: true}); err != nil {
				t.Fatal(err)
			}
			if exists(e.repo, "two") || exists(e.repo, "one") {
				t.Error("still in the project")
			}
			// What was gone back behind does not come back with the next one.
			e.say("echo 4 > four; echo ok", "")
			accept()
			if exists(e.repo, "two") || exists(e.repo, "three") || !exists(e.repo, "one") || !exists(e.repo, "four") {
				t.Error("the project has the wrong files")
			}
			// Forth to where something was applied that is not any more.
			if err := e.back(-1, BackTo{Undo: true}); err != nil {
				t.Fatal(err)
			}
			if !exists(e.ws.Path, "one") || !exists(e.ws.Path, "two") || !exists(e.ws.Path, "three") || exists(e.ws.Path, "four") {
				t.Error(e.files())
			}
			if exists(e.repo, "one") || exists(e.repo, "four") {
				t.Error("still in the project")
			}
			// Behind the undo of it: the copy keeps what the project gave back.
			if err := e.back(2, BackTo{Files: true}); err != nil {
				t.Fatal(err)
			}
			if !exists(e.ws.Path, "one") || !exists(e.ws.Path, "two") || exists(e.ws.Path, "three") {
				t.Error(e.files())
			}
			accept()
			if !exists(e.repo, "one") || !exists(e.repo, "two") || exists(e.repo, "three") {
				t.Error("the project has the wrong files")
			}
		})
	}
}

// Tengen ends in the middle.
func TestGoBackInterrupted(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "claude", Count: 1}}})
	e.say("echo 2 > two; echo ok", "")
	all, files := e.asks(), e.files()
	h := e.hub
	x := h.marks.of(e.ws.ID)
	places := must(h.markPlaces(e.ws.ID, "s", time.Minute))
	if err := h.marks.begin(e.ws.ID, going{ID: "s", Before: places}); err != nil {
		t.Fatal(err)
	}
	if err := h.turnBack(x.Marks[1].Places, nil); err != nil || e.files() == files {
		t.Fatal(err)
	}
	h.Close()
	e.start()
	if e.hub.marks.mended == nil {
		t.Fatal("nobody saw it")
	}
	<-e.hub.marks.mended
	e.want(all, files)
	if err := e.back(1, BackTo{Files: true}); err != nil {
		t.Fatal(err)
	}
	// All was done but the last bit.
	h = e.hub
	w, _, _ := h.workspace(e.ws.ID)
	next := h.marks.of(e.ws.ID)
	h.marks.edit(e.ws.ID, func(y *history) { *y = x })
	h.marks.begin(e.ws.ID, going{ID: w.Back, Before: next.Shelf.Places, Next: next})
	h.Close()
	e.start()
	<-e.hub.marks.mended
	e.want("echo 1 > one; echo ok", "a.txt=one one=1 @init")
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	e.want(all, files)
}

func TestGoBackInSeveralRepos(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "claude", Count: 1}}})
	other, _ := filepath.EvalSymlinks(t.TempDir())
	put(t, "b\n", other, "b.txt")
	r := must(e.hub.AddRepo(other, false))
	side := must(e.hub.AddSide(e.ws.ID, r.ID))
	e.say("echo 2 > two; echo 2 > "+side.Path+"/two; echo ok", "")
	e.say("echo 3 > "+side.Path+"/b.txt; echo ok", "")
	if v := e.view(2); v.Files != 1 {
		t.Errorf("%+v", v)
	}
	if err := e.back(0, BackTo{Files: true}); err != nil { // from before it was there
		t.Fatal(err)
	}
	if exists(side.Path, "two") || read(t, side.Path, "b.txt") != "b\n" || exists(e.ws.Path, "one") {
		t.Error("files are still there")
	}
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	if !exists(side.Path, "two") || read(t, side.Path, "b.txt") != "3\n" || !exists(e.ws.Path, "one") {
		t.Error("files did not come back")
	}
}

// What a lead has agreed on goes back with the rest. A helper of which nobody
// knows how it was then is in the way.
func TestGoBackOfLead(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Lead: &store.Member{Agent: "claude"}, Team: []store.Member{{Agent: "codex"}}})
	lead := e.chat()[0].Terminal
	brief := func(s string) {
		if err := e.hub.editTerminal(lead, func(t *store.Terminal) {
			t.Brief = s
			t.Log = append(t.Log, store.Event{At: time.Now(), Kind: "allow", Text: s})
		}); err != nil {
			t.Fatal(err)
		}
	}
	brief("first")
	e.say("echo 2 > two; echo ok", "")
	brief("second")
	if err := e.back(1, BackTo{Files: true}); err != nil {
		t.Fatal(err)
	}
	if x := must(e.hub.terminal(lead)); x.Brief != "first" || len(x.Log) != 1 || len(x.Team) != 1 {
		t.Errorf("%+v", x)
	}
	if err := e.back(-1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	if x := must(e.hub.terminal(lead)); x.Brief != "second" || len(x.Log) != 2 {
		t.Errorf("%+v", x)
	}
	e.hub.store.Update(func(d *store.Data) error {
		d.Terminals = append(d.Terminals, &store.Terminal{ID: "h", WorkspaceID: e.ws.ID, Parent: lead, Agent: "codex"})
		return nil
	})
	if err := e.back(1, BackTo{}); err == nil || !strings.Contains(err.Error(), "how the team was") {
		t.Error(err)
	}
}

func TestMarkOf(t *testing.T) {
	at := func(s int) time.Time { return time.Date(2026, 12, 25, 5, 0, s, 0, time.UTC) }
	turns := []result.Turn{{ID: "a", Last: "a2", Start: at(1)}, {ID: "b", Last: "b", Start: at(10)}, {ID: "c", Last: "c", Start: at(20)}}
	m := func(id, after string, s int) *Mark { return &Mark{ID: id, Terminal: "t", After: after, At: at(s)} }
	x := history{Marks: []*Mark{m("0", "", 0), m("old", "a2", 0), m("1", "a2", 9), m("2", "b", 30), m("other", "", 5)}}
	for i, want := range []string{"0", "1", ""} {
		got := ""
		if m := x.markOf("t", turns[:i+1], i); m != nil {
			got = m.ID
		}
		if got != want {
			t.Errorf("%d: %q, want %q", i, got, want)
		}
	}
	if x.markOf("u", turns, 0) != nil {
		t.Error("the mark of another terminal")
	}
	var y history
	raw, _ := json.Marshal(x)
	if json.Unmarshal(raw, &y) != nil || len(y.Marks) != 5 {
		t.Error(string(raw))
	}
}

func TestMarkTakesTooLong(t *testing.T) {
	e := rewindable(t, false, NewTask{Prompt: "echo 1 > one; echo ok", Agents: []AgentCount{{Agent: "claude", Count: 1}}})
	was := markLimit
	markLimit = time.Nanosecond
	defer func() { markLimit = was }()
	e.say("echo 2 > two; echo ok", "")
	if x := e.chat(); x[0].Back != "files" || x[1].Back != "talk" {
		t.Error(x[0].Back, x[1].Back)
	}
	if v := e.view(1); v.NoFiles == "" {
		t.Errorf("%+v", v)
	}
	if err := e.back(1, BackTo{Files: true}); err == nil || len(e.chat()) != 2 {
		t.Error("only the conversation went back, but the files were asked for as well: ", err)
	}
	if err := e.back(1, BackTo{}); err != nil {
		t.Fatal(err)
	}
	if !exists(e.ws.Path, "two") || e.asks() != "echo 1 > one; echo ok" {
		t.Error("files went back, or the conversation did not")
	}
	if gitx.CurrentBranch(e.ws.Path) != e.ws.Branch {
		t.Error("another branch")
	}
}
