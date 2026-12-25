package result

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// told shows a conversation as "ask=answer", what was gone back behind in brackets.
func told(turns []Turn) string {
	var out []string
	for _, t := range turns {
		s := t.Ask + "=" + t.Answer
		if t.Gone {
			s = "(" + s + ")"
		}
		out = append(out, s)
	}
	return strings.Join(out, " ")
}

func line(n int, id, before, role, content string) string {
	return fmt.Sprintf(`{"type":%q,"uuid":%q,"parentUuid":%q,"sessionId":"s","timestamp":"2026-12-25T05:00:%02dZ","message":{"id":"m%d","role":%q,"content":%s}}`, role, id, before, n, n, role, content)
}

func say(s string) string { return fmt.Sprintf(`[{"type":"text","text":%q}]`, s) }

func TestClaudeBack(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	file := dir + "/projects/p/s.jsonl"
	lines := []string{
		`{"type":"mode","sessionId":"s"}`,
		line(1, "a", "", "user", `"one"`),
		// two tools at once: the next message follows only one of the results
		line(2, "a1", "a", "assistant", `[{"type":"tool_use","id":"t1","name":"Read","input":{"file_path":"x"}}]`),
		line(2, "a2", "a1", "assistant", `[{"type":"tool_use","id":"t2","name":"Read","input":{"file_path":"y"}}]`),
		line(3, "a3", "a1", "user", `[{"type":"tool_result","tool_use_id":"t1","content":"X"}]`),
		line(3, "a4", "a2", "user", `[{"type":"tool_result","tool_use_id":"t2","content":"Y"}]`),
		line(4, "a5", "a4", "assistant", say("1")),
		line(5, "b", "a5", "user", `"two <b>"`),
		line(6, "b1", "b", "assistant", say("2")),
		`{"type":"system","subtype":"compact_boundary","uuid":"c0","parentUuid":null,"logicalParentUuid":"b1","sessionId":"s","timestamp":"2026-12-25T05:00:06Z"}`,
		`{"type":"user","isCompactSummary":true,"uuid":"c1","parentUuid":"c0","sessionId":"s","timestamp":"2026-12-25T05:00:06Z","message":{"role":"user","content":"summary"}}`,
		line(7, "c", "c1", "user", `"two <b>"`),
		line(8, "c2", "c", "assistant", say("3")),
	}
	write(t, file, append(lines, "")...)
	write(t, dir+"/projects/p/s/subagents/agent-1.jsonl", `{"timestamp":"2026-12-25T05:00:02Z","message":{"id":"z","usage":{"input_tokens":5,"output_tokens":7}}}`, "")
	read := func(session string) string {
		t.Helper()
		turns, _, err := Read(Query{Agent: "claude", Session: session})
		if err != nil {
			t.Fatal(err)
		}
		return told(turns)
	}
	if got := read("s"); got != "one=1 two <b>=2 two <b>=3" {
		t.Error(got)
	}
	for before, want := range map[string]string{"c": "one=1 two <b>=2", "b": "one=1"} {
		if err := ForkClaude("s", before, "new"); err != nil {
			t.Fatal(err)
		}
		if got := read("new"); got != want {
			t.Errorf("before %s: %s", before, got)
		}
		raw, _ := os.ReadFile(dir + "/projects/p/new.jsonl")
		if text := string(raw); !strings.Contains(text, `"X"`) || !strings.Contains(text, `"Y"`) || strings.Contains(text, `"sessionId":"s"`) || strings.Contains(text, "summary") != (before == "c") {
			t.Errorf("before %s: %s", before, text)
		}
		if turns, _, _ := Read(Query{Agent: "claude", Session: "new"}); turns[0].Tokens == nil || turns[0].Tokens.Out != 7 {
			t.Error("the subagents are gone")
		}
		Forget("new")
		if left, _ := filepath.Glob(dir + "/projects/p/new*"); len(left) > 0 {
			t.Error(left)
		}
	}
	for _, bad := range [][2]string{{"s", "a"}, {"s", "nothing"}, {"other", "b"}, {"", "b"}} {
		if ForkClaude(bad[0], bad[1], "new") == nil {
			t.Error("forked", bad)
		}
	}
	// The user goes back in the terminal: what follows is attached further up.
	write(t, file, append(lines, line(9, "d", "a5", "user", `"other"`), line(10, "d1", "d", "assistant", say("4")), "")...)
	if got := read("s"); got != "one=1 (two <b>=2) (two <b>=3) other=4" {
		t.Error(got)
	}
	// Without a known beginning nothing is taken for gone.
	write(t, file, line(1, "a", "", "user", `"one"`), line(5, "b", "lost", "user", `"two"`), line(6, "b1", "b", "assistant", say("2")), "")
	if got := read("s"); got != "one= two=2" {
		t.Error(got)
	}
}

func codexTurn(n int, id, ask, answer string, sum int) string {
	at := time.Date(2026, 12, 25, 5, 0, n, 0, time.UTC).Format(time.RFC3339)
	ev := func(p string) string {
		return fmt.Sprintf(`{"type":"event_msg","timestamp":%q,"payload":%s}`+"\n", at, p)
	}
	return ev(fmt.Sprintf(`{"type":"task_started","turn_id":%q}`, id)) +
		ev(fmt.Sprintf(`{"type":"item_completed","turn_id":%q,"item":{"type":"UserMessage","content":[{"type":"text","text":%q}]}}`, id, ask)) +
		ev(fmt.Sprintf(`{"type":"item_completed","turn_id":%q,"item":{"type":"AgentMessage","content":[{"type":"Text","text":%q}]}}`, id, answer)) +
		ev(fmt.Sprintf(`{"type":"token_count","info":{"total_token_usage":{"input_tokens":%d,"output_tokens":1}}}`, sum)) +
		ev(fmt.Sprintf(`{"type":"task_complete","turn_id":%q,"last_agent_message":%q}`, id, answer))
}

func TestCodexBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	head := func(id string, n int, base string) string {
		return fmt.Sprintf(`{"type":"session_meta","payload":{"id":%q,"timestamp":"2026-12-25T05:00:%02dZ","cwd":"/w"%s}}`+"\n", id, n, base)
	}
	put := func(name, text string) {
		os.MkdirAll(home+"/sessions/2026", 0o755)
		os.WriteFile(home+"/sessions/2026/rollout-"+name+".jsonl", []byte(text), 0o644)
	}
	read := func(session string) []Turn {
		t.Helper()
		turns, _, err := Read(Query{Agent: "codex", Session: session, Dir: "/w"})
		if err != nil {
			t.Fatal(err)
		}
		return turns
	}
	first := head("s", 0, "") + codexTurn(1, "t1", "one", "1", 100)
	put("x-s", first+codexTurn(2, "t2", "two", "2", 250)+codexTurn(3, "t3", "three", "3", 400))
	base := fmt.Sprintf(`,"history_base":{"thread_id":"s","end_byte_offset":%d}`, len(first))
	if got := read("s"); told(got) != "one=1 two=2 three=3" || got[1].ID != "t2" {
		t.Errorf("%+v", got)
	}
	put("x-f", head("f", 5, base)) // nothing was said yet
	if got := told(read("f")); got != "one=1" {
		t.Error(got)
	}
	second := head("f", 5, base) + codexTurn(6, "u1", "other", "4", 170)
	put("x-f", second+codexTurn(7, "u2", "more", "5", 200))
	got := read("f")
	if told(got) != "one=1 other=4 more=5" || got[1].Tokens.In != 70 {
		t.Errorf("%s %+v", told(got), got[1].Tokens)
	}
	// From a conversation that is a fork itself, and back inside of that.
	put("x-f_g", head("f", 8, fmt.Sprintf(`,"history_base":{"thread_id":"f","end_byte_offset":%d}`, len(second)))+codexTurn(9, "u3", "again", "6", 230))
	if got := read("f"); told(got) != "one=1 other=4 (more=5) again=6" || got[2].Tokens.In != 30 {
		t.Errorf("%s", told(got))
	}
	// Back to the first request of all.
	put("x-s_h", head("s", 9, "")+codexTurn(10, "v1", "anew", "7", 50))
	if got := told(read("s")); got != "(one=1) (two=2) (three=3) anew=7" {
		t.Error(got)
	}
	put("x-l", head("l", 9, `,"history_base":{"thread_id":"lost","end_byte_offset":9}`)+codexTurn(10, "v1", "anew", "7", 50))
	if got := told(read("l")); got != "anew=7" {
		t.Error(got)
	}
}

func TestAntigravityBack(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEMINI_CLI_HOME", home)
	const s, f, g = "aaaaaaaa-0000", "bbbbbbbb-0000", "cccccccc-0000"
	put := func(id string, turns ...any) {
		var out []string
		for i := 0; i < len(turns); i += 3 {
			n := turns[i].(int)
			out = append(out, fmt.Sprintf(`{"step_index":%d,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-25T05:00:%02dZ","content":"<USER_REQUEST>\n%s\n</USER_REQUEST>"}`, n, i, turns[i+1]),
				fmt.Sprintf(`{"step_index":%d,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-25T05:00:%02dZ","content":%q}`, n+1, i+1, turns[i+2]))
		}
		write(t, home+"/.gemini/antigravity-cli/brain/"+id+"/.system_generated/logs/transcript_full.jsonl", append(out, "")...)
	}
	read := func(id string, forks ...Fork) string {
		t.Helper()
		turns, _, err := Read(Query{Agent: "antigravity", Session: id, Forks: forks})
		if err != nil {
			t.Fatal(err)
		}
		return told(turns)
	}
	put(s, 0, "one", "1", 2, "two", "2", 4, "three", "3")
	if got := read(s); got != "one=1 two=2 three=3" {
		t.Error(got)
	}
	from := Fork{f, s, 4}
	if got := read(f, from); got != "one=1 two=2" { // nothing was said yet
		t.Error(got)
	}
	if got := read(f, Fork{f, s, 0}); got != "one=1 two=2 three=3" {
		t.Error(got)
	}
	put(f, 4, "other", "4", 6, "more", "5")
	for _, x := range []Fork{from, {f, s, 0}} {
		if got := read(f, x); got != "one=1 two=2 other=4 more=5" {
			t.Error(got)
		}
	}
	if got := read(g, Fork{g, f, 2}, from); got != "one=1" { // further back than it began itself
		t.Error(got)
	}
	if got := read(g, Fork{g, f, 6}, from, Fork{s, g, 0}); got != "one=1 two=2 other=4" {
		t.Error(got)
	}
	put(f, 0, "new", "9")
	if got := read(f, from); got != "new=9" { // another conversation, not a fork
		t.Error(got)
	}
	put(s, 0, "one", "1", 2, "two", "2", 4, "three", "3", 2, "other", "4") // back in the terminal
	if got := read(s); got != "one=1 (two=2) (three=3) other=4" {
		t.Error(got)
	}
	if got := read(g, Fork{g, s, 0}); got != "one=1 other=4" {
		t.Error(got)
	}
}
