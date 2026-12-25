package agent

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"tengen/internal/store"
)

func TestConfigOverridesAndArgv(t *testing.T) {
	home := t.TempDir()
	cfg := `{"agents":{"claude":{"command":"true","args":["--model","x"]},"mine":{"command":"true"}}}`
	if err := os.WriteFile(filepath.Join(home, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	got, err := r.Argv(Start{Agent: "claude", Prompt: "--help; rm -rf /", Session: "S"})
	if want := []string{"true", "--model", "x", "--session-id", "S", "--", "--help; rm -rf /"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("%q %v", got, err)
	}
	got, _ = r.Argv(Start{Agent: "claude", Prompt: "more", Session: "S", Resume: true, Worktree: true})
	if want := []string{"true", "--model", "x", "--permission-mode", "acceptEdits", "--resume", "S", "--", "more"}; !reflect.DeepEqual(got, want) {
		t.Errorf("%q", got)
	}
	got, _ = r.Argv(Start{Agent: "claude", Prompt: "do it", Session: "S", Worktree: true, Planning: true})
	if p := strings.Join(got, " "); !strings.Contains(p, "--permission-mode plan") || strings.Contains(p, "acceptEdits") || WithoutNote(got[len(got)-1]) != "do it" {
		t.Errorf("%q", got)
	}
	for _, task := range []string{"add a limit", "加上限流"} {
		got, _ = r.Argv(Start{Agent: "claude", Prompt: task, Session: "S", Subagents: true})
		if p := got[len(got)-1]; p == task || WithoutNote(p) != task {
			t.Errorf("%q", p)
		}
	}
	if _, err := r.Argv(Start{Agent: "mine", Prompt: "task"}); err == nil {
		t.Error("a task was silently dropped")
	}
	if _, err := r.Argv(Start{Agent: "nope"}); err == nil {
		t.Error("unknown agent accepted")
	}
	t.Setenv("PATH", home) // nothing is installed here
	got, err = r.Argv(Start{Agent: "antigravity", Prompt: "p"})
	if want := []string{r.self, RunCommand, "antigravity", "--no-server", "--prompt-interactive", "p"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("missing agent: %q %v", got, err)
	}
	if err := r.Check("claude"); err == nil {
		t.Error("offered to install a command the user replaced")
	}
	if builtin["claude"].Command != "claude" {
		t.Error("config leaked into the built-in table")
	}
}

func TestConnect(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"agents":{"claude":{"command":"true"},"codex":{"command":"true"},"antigravity":{"command":"true"},"mine":{"command":"true"}}}`), 0o600)
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	if got := r.Delegates("claude"); len(got) != 2 || got[0].ID != "antigravity" || got[1].ID != "codex" {
		t.Errorf("%+v", got)
	}
	if len(r.Delegates("mine"))+len(r.Delegates(Shell)) != 0 {
		t.Error("an agent without the tool may delegate")
	}
	env := map[string]string{"TENGEN_HOME": `/a "b"`, "TENGEN_TERMINAL_ID": "T"}
	for _, id := range []string{"claude", "codex", "antigravity"} {
		args := r.Connect(id, env, home, true, false)
		if len(args) == 0 {
			t.Errorf("%s cannot delegate", id)
		}
		argv, _ := r.Argv(Start{Agent: id, Prompt: "做这个", Session: "S", Subagents: true, Delegate: true, Extra: args})
		if p := argv[len(argv)-1]; WithoutNote(p) != "做这个" || p == "做这个" {
			t.Errorf("%q", p)
		}
	}
}

func TestTeamNotes(t *testing.T) {
	home := t.TempDir()
	os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"agents":{"claude":{"command":"true"},"codex":{"command":"true"},"antigravity":{"command":"true"},"mine":{"command":"true"}}}`), 0o600)
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	team := []store.Member{{Agent: "codex", Model: "small"}, {Agent: "claude"}}
	for _, id := range []string{"claude", "codex", "antigravity"} {
		for _, role := range []string{Lead, Helper} {
			for _, task := range []string{"check it\n\nwell", "检查一下"} {
				argv, err := r.Argv(Start{Agent: id, Prompt: task, Session: "S", Role: role, Team: team, PlanFirst: true, Model: "m-1"})
				if err != nil {
					t.Fatal(err)
				}
				p := argv[len(argv)-1]
				if p == task || WithoutNote(p) != task || role == Lead && !strings.Contains(p, "codex (OpenAI GPT) small, claude") {
					t.Errorf("%s %s: %q", id, role, p)
				}
				if line := strings.Join(argv, " "); !strings.Contains(line, "--model m-1") {
					t.Error(line)
				}
			}
		}
	}
	for _, bad := range []store.Member{{Agent: "mine"}, {Agent: "shell"}, {Agent: "none"}, {Agent: "codex", Model: "-x"}, {Agent: "codex", Model: "a b"}} {
		if r.CheckMember(bad) == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

func TestAntigravitySettings(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	r.self = "/opt/tengen"
	dir := filepath.Join(home, ".gemini", "antigravity-cli")
	os.MkdirAll(dir, 0o755)
	planning := false
	get := func(user string, tools bool) string {
		os.WriteFile(filepath.Join(dir, "settings.json"), []byte(user), 0o600)
		args := r.Connect("antigravity", map[string]string{"TENGEN_REPO_PATH": "/w/repo"}, "/n/worktrees/repo-1/new", tools, planning)
		if len(args) != 2 || args[0] != "--settings" {
			t.Fatalf("%q", args)
		}
		return args[1]
	}
	if got := get("", false); got != `{"agentViewOnStart":false,"altScreenMode":"never","title":{"command":"tengen agy-state"}}` {
		t.Error(got)
	}
	// The user's own rules stay in force, and only our two commands are added.
	got := get(`{"permissions":{"allow":["command(ls)"],"deny":["command(rm)"]},"trustedWorkspaces":["/elsewhere"]}`, true)
	if !strings.Contains(got, `"allow":["command(ls)","command(tengen delegate)","command(tengen team)","read_file(`+filepath.ToSlash(home)+`/looks)"],"deny":["command(rm)"]`) || strings.Contains(got, "trusted") {
		t.Error(got)
	}
	// While it plans, a rule that comes before the user's own keeps it from writing.
	planning = true
	if got := get(`{"permissions":{"allow":["write_file(*)"],"deny":["command(rm)"]}}`, false); !strings.Contains(got, `"deny":["command(rm)","write_file(/n/worktrees/repo-1/new)"]`) || !strings.Contains(got, `"agentMode":""`) {
		t.Error(got)
	}
	planning = false
	// A folder is trusted once the user has said so for it or an earlier copy.
	for _, before := range []string{"/w/repo", "/n/worktrees/repo-1/old"} {
		if got := get(`{"trustedWorkspaces":["`+before+`"]}`, false); !strings.Contains(got, `"trustedWorkspaces":["`+before+`","/n/worktrees/repo-1/new"]`) {
			t.Error(got)
		}
	}
	if got := get(`{"trustedWorkspaces":["/n/worktrees/other-2/old","/w"]}`, false); strings.Contains(got, "trusted") {
		t.Error(got)
	}
}

func TestModels(t *testing.T) {
	home := t.TempDir()
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	for id := range listers {
		if len(r.Models(id)) < 4 {
			t.Errorf("%s: %v", id, r.Models(id))
		}
	}
	got := claudeModels([]byte(`{"type":"control_response","response":{"response":{"models":[{"value":"default","resolvedModel":"claude-opus-5-6","displayName":"Default","description":"x"},{"value":"opus","resolvedModel":"claude-opus-5-6","displayName":"Opus","description":"Opus 5.6 · For complex work"},{"value":"new","displayName":"New","description":"something"}]}}}` + "\n"))
	if want := []Model{{ID: "claude-opus-5-6", Name: "Opus 5.6", About: "For complex work"}, {ID: "new", Name: "New"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	got = codexModels([]byte(`{"models":[{"slug":"gpt-6","display_name":"GPT-6","visibility":"list"},{"slug":"x","display_name":"X","visibility":"hide"}]}`))
	if want := []Model{{ID: "gpt-6", Name: "GPT-6"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}
	got = antigravityModels([]byte("Fetching available models...\r\ngemini-4-neon-high\tGemini 4 Neon (High)\r\n\tx\r\nError: no\r\n"))
	if want := []Model{{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"}}; !reflect.DeepEqual(got, want) {
		t.Errorf("%v", got)
	}

	// What a CLI lists replaces the built-in list and survives a restart.
	bin := t.TempDir()
	os.WriteFile(filepath.Join(bin, "agy"), []byte("#!/bin/sh\nprintf 'one\\tOne\\ntwo\\tTwo\\n'\n"), 0o755)
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	t.Setenv("HOME", home)
	if !r.RefreshModels(t.Context()) || r.RefreshModels(t.Context()) {
		t.Error("asked never, or too often")
	}
	again, _ := Load(home)
	if want := []Model{{ID: "one", Name: "One"}, {ID: "two", Name: "Two"}}; !reflect.DeepEqual(again.Models("antigravity"), want) {
		t.Errorf("%v", again.Models("antigravity"))
	}
}

func TestDefaultModels(t *testing.T) {
	home, bin := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", bin+":/bin:/usr/bin")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("ANTHROPIC_MODEL", "")
	put := func(path, text string) {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(text), 0o755)
	}
	codex := func(chosen string) {
		put(bin+"/codex", `#!/bin/sh
[ "$1" = debug ] && { echo '{"models":[{"slug":"g-1","display_name":"G 1","visibility":"list"},{"slug":"g-2","display_name":"G 2","visibility":"list"}]}'; exit; }
[ "$1" = app-server ] || exit 1
echo '{"id":1,"result":{}}'
echo '{"id":2,"result":{"data":[{"id":"g-1","model":"g-1","isDefault":false},{"id":"g-2","model":"g-2","isDefault":true}]}}'
echo '{"id":3,"result":{"config":{"model":`+chosen+`}}}'
cat > /dev/null
`)
	}
	codex("null")
	put(bin+"/claude", `#!/bin/sh
echo '{"response":{"response":{"models":[{"value":"default","resolvedModel":"c-big","description":"Big 1"},{"value":"small","resolvedModel":"c-small","description":"Small 1"}]}}}'
`)
	put(bin+"/agy", "#!/bin/sh\nprintf 'one\\tOne (High)\\n'\n")
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	check := func(claude, codex, antigravity string) {
		t.Helper()
		r.AskAgain()
		r.RefreshModels(t.Context())
		if a, b, c := r.Default("claude"), r.Default("codex"), r.Default("antigravity"); a != claude || b != codex || c != antigravity {
			t.Errorf("%q %q %q, want %q %q %q", a, b, c, claude, codex, antigravity)
		}
	}
	check("c-big", "g-2", "")
	put(home+"/.claude/settings.json", `{"model":"small"}`)
	put(home+"/.gemini/antigravity-cli/settings.json", `{"model":"One (High)"}`)
	codex(`"g-1"`)
	check("c-small", "g-1", "one")
	t.Setenv("ANTHROPIC_MODEL", "c-own")
	check("c-own", "g-1", "one")

	// Agents write names in many ways.
	for _, c := range [][4]string{{"codex", "G-1", "codex", "g-1"}, {"gpt", "g 2", "codex", "g-2"}, {"codex", "", "codex", ""}, {"codex", "new", "codex", "new"},
		{"@G-1", "", "codex", "g-1"}, {"One (High)", "", "antigravity", "one"}, {"nobody", "", "nobody", ""}} {
		if a, m := r.Named(c[0], c[1]); a != c[2] || m != c[3] {
			t.Errorf("%q: %q %q", c, a, m)
		}
	}
}

func TestCodexKeepsNothing(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	path := filepath.Join(home, "codex")
	write := func(help string) {
		os.WriteFile(path, []byte("#!/bin/sh\necho run >> "+home+"/runs\necho '"+help+"'\n"), 0o755)
	}
	write("--no-daemon")
	t.Setenv("PATH", home+":/bin:/usr/bin")
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	o := Start{Agent: "codex", Prompt: "go", Session: "S", Resume: true, Planned: true}
	for range 2 {
		if got, _ := r.Argv(o); strings.Join(got[1:], " ") != "--no-daemon -c disable_paste_burst=true --sandbox workspace-write --ask-for-approval on-request resume S -- go" {
			t.Errorf("%q", got)
		}
	}
	if raw, _ := os.ReadFile(home + "/runs"); string(raw) != "run\n" {
		t.Errorf("asked again: %q", raw)
	}
	write("an older version")
	os.Chtimes(path, time.Now(), time.Now().Add(time.Hour))
	o.Planned = false
	if got, _ := r.Argv(o); strings.Join(got[1:], " ") != "resume S -- go" {
		t.Errorf("%q", got)
	}
}

func TestOtherFolders(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	os.WriteFile(filepath.Join(home, "config.toml"), []byte("[sandbox_workspace_write]\nnetwork_access = true\nwritable_roots = [\"/a \\\"b\\\"\", 'C:\\x']\n[other]\nwritable_roots = [\"/no\"]\n"), 0o600)
	r, err := Load(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		agent  string
		resume bool
		want   string
	}{
		{"claude", false, "--add-dir=/w/two"}, {"claude", true, "--add-dir=/w/two"}, {"codex", false, "--add-dir=/w/two"}, {"antigravity", true, "--add-dir=/w/two"},
		{"codex", true, `-c sandbox_workspace_write.writable_roots=["/a \"b\"","C:\\x","/w/two"]`},
	} {
		argv, err := r.Argv(Start{Agent: c.agent, Prompt: "x", Session: "s", Resume: c.resume, Worktree: true, Dirs: []string{"/w/two"}})
		if got := strings.Join(argv, " "); err != nil || !strings.Contains(got, c.want) || c.agent == "codex" && c.resume && strings.Contains(got, "--add-dir") {
			t.Errorf("%s %v: %s %v", c.agent, c.resume, got, err)
		}
	}
}
