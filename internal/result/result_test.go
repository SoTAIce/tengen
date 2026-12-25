package result

import (
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func write(t *testing.T, path string, lines ...string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
}

func turn(ask, answer string) Turn { return Turn{Ask: ask, Answer: answer} }

// check compares what was asked and answered.
func check(t *testing.T, q Query, session string, want ...Turn) {
	t.Helper()
	got, id, err := Read(q)
	for i := range got {
		got[i] = turn(got[i].Ask, got[i].Answer)
	}
	if err != nil || id != session || !(len(got) == 0 && len(want) == 0) && !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v %q %v\nwant %+v %q", got, id, err, want, session)
	}
}

// The lines below are shortened from files written by the real CLIs.

func TestClaude(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	check(t, Query{Agent: "claude", Session: "S1"}, "S1")
	write(t, dir+"/projects/-x/S1.jsonl",
		`{"type":"mode"}`,
		`{"type":"user","message":{"role":"user","content":"fix <b> tags"}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"thinking","thinking":"hm"}]}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"Looking."}]}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","name":"Bash"}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","content":"ok"}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"id":"m9","content":[{"type":"text","text":"subagent"}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"Done."}]}}`,
		`{"type":"assistant","message":{"id":"m2","content":[{"type":"text","text":"Two files."}]}}`,
		`{"type":"user","message":{"content":"<command-name>/model</command-name>"}}`,
		`{"type":"user","isMeta":true,"message":{"content":"caveat"}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"<b> again"}]}}`,
		`{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"half writ`)
	check(t, Query{Agent: "claude", Session: "S1"}, "S1", turn("fix <b> tags", "Done.\n\nTwo files."), turn("<b> again", ""))
}

func TestGemini(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("GEMINI_CLI_HOME", home)
	start := time.Date(2026, 12, 23, 7, 21, 0, 0, time.UTC)
	chat := func(folder, id, second string, lines ...string) {
		write(t, home+"/.gemini/tmp/"+folder+"/chats/session-"+id+".jsonl",
			append([]string{`{"sessionId":"` + id + `","startTime":"2026-12-23T07:21:` + second + `.000Z","kind":"main"}`}, append(lines, "")...)...)
	}
	write(t, home+"/.gemini/tmp/proj/.project_root", dir)
	write(t, home+"/.gemini/tmp/other/.project_root", home)
	const asked = `{"id":"b","type":"user","content":[{"text":"add a limit"}]}`
	chat("other", "elsewhere", "02", asked, `{"id":"d","type":"gemini","content":"elsewhere"}`)
	// Before the sign-in Gemini fails, then restarts with a new conversation.
	chat("proj", "early", "03", asked)
	q := Query{Agent: "gemini", Dir: dir, Since: start}
	check(t, q, "", turn("add a limit", ""))
	chat("proj", "real", "09",
		`{"id":"a","type":"user","content":[{"text":"<session_context>\nsetup"}]}`, asked,
		`{"$set":{"lastUpdated":"x"}}`,
		`{"id":"c","type":"gemini","content":"Wor","toolCalls":[]}`,
		`{"id":"d","type":"gemini","content":"Done"}`,
		`{"$patch":{"updates":[{"id":"d","content":[{"text":"Done, 5 per minute."}]}]}}`,
		`{"id":"e","type":"user","content":[{"text":"wrong"}]}`,
		`{"$rewindTo":"e"}`,
		`{"id":"f","type":"user","content":[{"text":"make it 10"}]}`)
	want := []Turn{turn("add a limit", "Done, 5 per minute."), turn("make it 10", "")}
	check(t, q, "real", want...)
	check(t, Query{Agent: "gemini", Dir: dir, Session: "real"}, "real", want...)
}

func TestCodexFindsItsConversation(t *testing.T) {
	home, dir := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", home)
	start := time.Date(2026, 12, 23, 7, 20, 0, 0, time.UTC)
	session := func(id, cwd string, at time.Time, extra, answer string) {
		write(t, home+"/sessions/2026/12/23/rollout-"+id+".jsonl",
			`{"type":"session_meta","payload":{"id":"`+id+`","cwd":"`+cwd+`","timestamp":"`+at.Format(time.RFC3339Nano)+`"`+extra+`}}`,
			`{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"<environment_context>"}]}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"task"}]}}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"on it"}]}}}`,
			`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"`+answer+`"}}`, "")
	}
	session("old", dir, start.Add(-time.Hour), "", "old")
	session("sub", dir, start.Add(time.Second), `,"thread_source":"subagent"`, "sub")
	session("elsewhere", home, start.Add(time.Second), "", "elsewhere")
	session("second", dir, start.Add(9*time.Second), "", "second")
	session("first", dir, start.Add(2*time.Second), `,"thread_source":"user"`, "first")
	q := Query{Agent: "codex", Dir: dir, Since: start}
	check(t, q, "first", turn("task", "first"))
	q.Taken = map[string]bool{"first": true}
	check(t, q, "second", turn("task", "second"))
	check(t, Query{Agent: "codex", Dir: dir, Session: "old"}, "old", turn("task", "old"))
	check(t, Query{Agent: "codex", Dir: dir, Since: start.Add(time.Hour)}, "")
}

func TestSteps(t *testing.T) {
	dir := t.TempDir()
	for _, env := range []string{"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GEMINI_CLI_HOME"} {
		t.Setenv(env, dir)
	}
	at := time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)
	write(t, dir+"/projects/p/s.jsonl",
		`{"type":"user","timestamp":"2026-12-23T07:00:01Z","message":{"content":"go"}}`,
		`{"type":"assistant","timestamp":"2026-12-23T07:00:02Z","message":{"id":"1","model":"claude-opus-5-6","content":[{"type":"text","text":"Let me look."}]}}`,
		`{"type":"assistant","timestamp":"2026-12-23T07:00:03Z","message":{"id":"1","model":"claude-opus-5-6","content":[{"type":"tool_use","name":"Read","input":{"file_path":"C:\\a\\b.txt"}}]}}`,
		`{"type":"assistant","timestamp":"2026-12-23T07:00:04Z","message":{"id":"2","model":"claude-opus-5-6","content":[{"type":"tool_use","name":"Bash","input":{"command":"go   test"}}]}}`,
		`{"type":"assistant","timestamp":"2026-12-23T07:00:09Z","message":{"id":"3","model":"claude-opus-5-6","content":[{"type":"text","text":"Done."}]}}`, "")
	write(t, dir+"/sessions/x.jsonl",
		`{"type":"session_meta","timestamp":"2026-12-23T07:00:01Z","payload":{"id":"s","cwd":"`+dir+`","timestamp":"2026-12-23T07:00:01Z"}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:01Z","payload":{"type":"thread_settings_applied","thread_settings":{"model":"gpt-6"}}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:01Z","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"go"}]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:02Z","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"Let me look."}]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:03Z","payload":{"type":"item_completed","item":{"type":"FileChange","changes":{"/x/b.txt":{}}}}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:04Z","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["/bin/bash","-lc","go test"]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:08Z","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"Text","text":"Done."}]}}}`,
		`{"type":"event_msg","timestamp":"2026-12-23T07:00:09Z","payload":{"type":"task_complete","last_agent_message":"Done."}}`, "")
	write(t, dir+"/.gemini/tmp/p/.project_root", dir)
	write(t, dir+"/.gemini/tmp/p/chats/session-s.jsonl",
		`{"sessionId":"s","startTime":"2026-12-23T07:00:01Z","kind":"main"}`,
		`{"id":"a","type":"user","timestamp":"2026-12-23T07:00:01Z","content":[{"text":"go"}]}`,
		`{"id":"b","type":"gemini","timestamp":"2026-12-23T07:00:03Z","model":"gemini-3","content":"Let me look.","toolCalls":[{"name":"write_file","args":{"file_path":"b.txt"}},{"name":"run_shell_command","args":{"command":"go test"}}]}`,
		`{"id":"c","type":"gemini","timestamp":"2026-12-23T07:00:09Z","model":"gemini-3","content":"Done."}`, "")
	for agent, want := range map[string]Turn{
		"claude": {Model: "claude-opus-5-6", Steps: []Step{{Kind: "say", Text: "Let me look."}, {Kind: "read", Text: "b.txt"}, {Kind: "run", Text: "go test"}}},
		"codex":  {Model: "gpt-6", Steps: []Step{{Kind: "say", Text: "Let me look."}, {Kind: "edit", Text: "b.txt"}, {Kind: "run", Text: "go test"}}},
		"gemini": {Model: "gemini-3", Steps: []Step{{Kind: "say", Text: "Let me look."}, {Kind: "edit", Text: "b.txt"}, {Kind: "run", Text: "go test"}}},
	} {
		want.Ask, want.Answer, want.Start, want.End = "go", "Done.", at.Add(time.Second), at.Add(9*time.Second)
		got, _, err := Read(Query{Agent: agent, Dir: dir, Session: "s"})
		timeless(t, got)
		if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Errorf("%s: %+v %v\nwant %+v", agent, got, err, want)
		}
	}
}

func TestAntigravity(t *testing.T) {
	home := t.TempDir()
	t.Setenv("GEMINI_CLI_HOME", home)
	const id = "9620c2d1-595e-4f2c-809b-6e9bcfb6bb1b"
	logs := home + "/.gemini/antigravity-cli/brain/" + id + "/.system_generated/logs/"
	first := []string{
		`{"step_index":0,"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"2026-12-23T07:00:01Z","content":"<USER_REQUEST>\ngo\n</USER_REQUEST>\n<ADDITIONAL_METADATA>\nx\n</ADDITIONAL_METADATA>"}`,
		`{"step_index":1,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-23T07:00:02Z","model":"gemini-4-neon-high","content":"","tool_calls":[{"name":"run_command","args":{"CommandLine":"\"go test\"","WaitMsBeforeAsync":"500"}},{"name":"write_file","args":{"Path":"\"C:\\\\a\\\\b.txt\""}},{"name":"update_steps","args":{}}]}`,
		`{"step_index":2,"source":"MODEL","type":"GENERIC","created_at":"2026-12-23T07:00:03Z","content":"output"}`,
	}
	second := []string{
		`{"step_index":3,"source":"SYSTEM","type":"SYSTEM_MESSAGE","created_at":"2026-12-23T07:00:03Z","content":"not the user"}`,
		`{"step_index":4,"source":"MODEL","type":"PLANNER_RESPONSE","created_at":"2026-12-23T07:00:09Z","model":"gemini-4-neon-high","content":"Done."}`, "",
	}
	at := time.Date(2026, 12, 23, 7, 0, 0, 0, time.UTC)
	want := []Turn{{ID: "0", Last: "0", Ask: "go", Answer: "Done.", Model: "gemini-4-neon-high", Steps: []Step{{Kind: "run", Text: "go test"}, {Kind: "edit", Text: "b.txt"}}, Start: at.Add(time.Second), End: at.Add(9 * time.Second)}}
	read := func(what string) {
		t.Helper()
		got, session, err := Read(Query{Agent: "antigravity", Session: id})
		timeless(t, got)
		if err != nil || session != id || !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %+v %v", what, got, err)
		}
	}
	write(t, logs+"chunks/transcript_full/chunk_2.jsonl", append([]string{first[2]}, second[:2]...)...)
	write(t, logs+"chunks/transcript_full/chunk_10.jsonl", "")
	write(t, logs+"chunks/transcript_full/chunk_1.jsonl", first[0], first[1], "")
	f, _ := os.OpenFile(logs+"chunks/transcript_full/chunk_2.jsonl", os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("\n")
	f.Close()
	read("in parts")
	write(t, logs+"transcript.jsonl", first[0], "")
	write(t, logs+"transcript_full.jsonl", append(first, second...)...)
	read("whole")
	for _, bad := range []string{"", "../../x", "none-0000"} {
		if got, _, err := Read(Query{Agent: "antigravity", Session: bad}); err != nil || len(got) != 0 {
			t.Errorf("%q: %v %v", bad, got, err)
		}
	}
}

// timeless checks that steps have times within their turn, and removes them.
func timeless(t *testing.T, turns []Turn) {
	t.Helper()
	for _, turn := range turns {
		for i := range turn.Steps {
			if at := turn.Steps[i].At; at.Before(turn.Start) || at.After(turn.End) {
				t.Errorf("%v is outside of %v to %v", at, turn.Start, turn.End)
			}
			turn.Steps[i].At = time.Time{}
		}
	}
}

// What the user says while an agent works belongs to that work.
func TestHeard(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CODEX_HOME", dir)
	write(t, dir+"/projects/p/s.jsonl",
		`{"type":"user","message":{"content":"go"}}`,
		`{"type":"assistant","message":{"id":"1","content":[{"type":"tool_use","name":"Bash","input":{"command":"ls"}}]}}`,
		`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"prompt","prompt":"use\n  blue"}}`,
		`{"type":"attachment","attachment":{"type":"queued_command","commandMode":"task-notification","prompt":"<task-notification>x"}}`,
		`{"type":"assistant","message":{"id":"2","content":[{"type":"text","text":"Done."}]}}`, "")
	user := func(s string) string {
		return `{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"` + s + `"}]}}}`
	}
	write(t, dir+"/sessions/x.jsonl",
		`{"type":"session_meta","payload":{"id":"s","cwd":"`+dir+`","timestamp":"2026-12-23T07:00:01Z"}}`,
		`{"type":"event_msg","payload":{"type":"task_started"}}`, user("go"),
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"CommandExecution","command":["ls"]}}}`, user(`use\n  blue`),
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"Done."}}`,
		`{"type":"event_msg","payload":{"type":"task_started"}}`, user("again"), "")
	for _, agent := range []string{"claude", "codex"} {
		got, _, err := Read(Query{Agent: agent, Dir: dir, Session: "s"})
		if err != nil || len(got) == 0 || got[0].Answer != "Done." || len(got[0].Steps) != 2 || got[0].Steps[1].Kind != "you" || got[0].Steps[1].Text != "use\n  blue" {
			t.Errorf("%s: %+v %v", agent, got, err)
		}
		if !Heard(got, "use blue") || !Heard(got, "go") || Heard(got, "blue") {
			t.Errorf("%s: %+v", agent, got)
		}
		if want := map[string]int{"claude": 1, "codex": 2}[agent]; len(got) != want {
			t.Errorf("%s: %d turns", agent, len(got))
		}
	}
}

func TestOpen(t *testing.T) {
	line := func(kind, id, content string) string {
		return `{"type":"` + kind + `","message":{"id":"` + id + `","content":` + content + `}}` + "\n"
	}
	text := line("user", "", `"go"`) + line("assistant", "m1", `[{"type":"text","text":"First this."}]`) +
		line("assistant", "m1", `[{"type":"tool_use","id":"a","name":"Bash","input":{"command":"ls -l","description":"List files"}}]`) +
		line("assistant", "m1", `[{"type":"tool_use","id":"b","name":"AskUserQuestion","input":{}}]`)
	for _, c := range []struct {
		more string
		want []string
	}{
		{"", []string{"ls -l List files", "AskUserQuestion"}},
		{line("user", "", `[{"type":"tool_result","tool_use_id":"a","content":"x"}]`), []string{"AskUserQuestion"}},
		{line("assistant", "m2", `[{"type":"text","text":"Done."}]`), nil},
		{line("user", "", `"something else"`), nil},
	} {
		turns, err := parseReader(strings.NewReader(text+c.more), claude)
		var got []string
		for _, o := range turns[len(turns)-1].Open {
			got = append(got, strings.TrimSpace(o.What+" "+o.Why))
		}
		if err != nil || !slices.Equal(got, c.want) {
			t.Errorf("%q: %q %v, want %q", c.more, got, err, c.want)
		}
	}
}

// Why a CLI gave up is no answer, and neither is what it said before that.
func TestFailed(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CODEX_HOME", dir)
	last := func(agent string) Turn {
		t.Helper()
		turns, _, err := Read(Query{Agent: agent, Session: "S1", Dir: dir})
		if err != nil || len(turns) == 0 {
			t.Fatal(turns, err)
		}
		return turns[len(turns)-1]
	}
	claude := []string{`{"type":"user","message":{"content":"go"}}`,
		`{"type":"assistant","message":{"id":"m1","content":[{"type":"text","text":"Looking."}]}}`,
		`{"type":"assistant","message":{"id":"m2","model":"<synthetic>","content":[{"type":"text","text":"You've hit your 5-hour limit · resets 6:39am (UTC)"}]},"apiError":"usage_limit_reached","error":"rate_limit","isApiErrorMessage":true}`, ""}
	write(t, dir+"/projects/-x/S1.jsonl", claude...)
	if x := last("claude"); !strings.HasPrefix(x.Failed, "You've hit") || !x.Limit || x.Answer != "Looking." {
		t.Errorf("%+v", x)
	}
	claude[2] = `{"type":"assistant","message":{"id":"m2","model":"<synthetic>","content":[{"type":"text","text":"API Error: 400 bad"}]},"error":"unknown","isApiErrorMessage":true}`
	write(t, dir+"/projects/-x/S1.jsonl", claude...)
	if x := last("claude"); x.Failed != "API Error: 400 bad" || x.Limit {
		t.Errorf("%+v", x)
	}
	write(t, dir+"/projects/-x/S1.jsonl", append(claude[:3:3], `{"type":"assistant","message":{"id":"m3","content":[{"type":"text","text":"Done."}]}}`, "")...)
	if x := last("claude"); x.Failed != "" || x.Answer != "Done." {
		t.Errorf("it went on: %+v", x)
	}
	write(t, dir+"/projects/-x/S1.jsonl", append(claude[:2:2], `{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`, "")...)
	if x := last("claude"); !x.Unfinished {
		t.Errorf("%+v", x)
	}
	// Between two commands nothing is open, but it goes on.
	for _, c := range []struct {
		between bool
		more    []string
	}{
		{true, []string{`{"type":"assistant","message":{"id":"m1","stop_reason":"tool_use","content":[{"type":"text","text":"Now the page."}]}}`}},
		{true, []string{`{"type":"assistant","message":{"id":"m1","content":[{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"ls"}}]}}`, `{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"t1","content":"a"}]}}`}},
		{false, []string{`{"type":"assistant","message":{"id":"m2","stop_reason":"end_turn","content":[{"type":"text","text":"Done."}]}}`}},
		{false, nil},
	} {
		write(t, dir+"/projects/-x/S1.jsonl", append(append(claude[:2:2], c.more...), "")...)
		if x := last("claude"); x.Between != c.between || x.Unfinished {
			t.Errorf("%q: %+v", c.more, x)
		}
	}
	codex := func(end ...string) Turn {
		t.Helper()
		write(t, dir+"/sessions/r.jsonl", append([]string{`{"type":"session_meta","payload":{"id":"S1","cwd":"` + dir + `"}}`,
			`{"type":"event_msg","payload":{"type":"task_started"}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"go"}]}}}`,
			`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"Looking."}]}}}`}, append(end, "")...)...)
		return last("codex")
	}
	if x := codex(`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null,"error":{"message":"You’ve hit your usage limit. Try again at 6:38 AM.","codex_error_info":"usage_limit_exceeded"}}}`); !x.Limit || !strings.HasPrefix(x.Failed, "You’ve hit") {
		t.Errorf("%+v", x)
	}
	if x := codex(`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":null,"error":{"message":"{\"error\":{\"type\":\"x\",\"message\":\"bad request\"}}","codex_error_info":"other"}}}`); x.Limit || x.Failed != "bad request" {
		t.Errorf("%+v", x)
	}
	if x := codex(`{"type":"event_msg","payload":{"type":"turn_aborted","reason":"interrupted"}}`); !x.Unfinished {
		t.Errorf("%+v", x)
	}
	if x := codex(); !x.Unfinished {
		t.Errorf("%+v", x)
	}
	if x := codex(`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"Looking."}}`); x.Unfinished || x.Failed != "" {
		t.Errorf("%+v", x)
	}
}

func TestHolds(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CODEX_HOME", dir)
	check := func(agent string, holds, room, compacted int, unfinished bool) {
		t.Helper()
		turns, _, err := Read(Query{Agent: agent, Session: "S1", Dir: dir})
		if err != nil || len(turns) == 0 {
			t.Fatal(turns, err)
		}
		x := turns[len(turns)-1]
		if x.Holds != holds || x.Room != room || x.Compacted != compacted || x.Unfinished != unfinished || x.Ask != "go" {
			t.Errorf("%s: %+v", agent, x)
		}
	}
	claude := []string{`{"type":"user","message":{"content":"go"}}`,
		`{"type":"assistant","message":{"id":"m1","usage":{"input_tokens":10,"cache_creation_input_tokens":1000,"cache_read_input_tokens":60000,"output_tokens":5},"content":[{"type":"text","text":"Looking."}]}}`,
		`{"type":"assistant","isSidechain":true,"message":{"id":"m2","usage":{"input_tokens":7},"content":[{"type":"text","text":"beside"}]}}`,
		`{"type":"user","message":{"content":[{"type":"text","text":"[Request interrupted by user]"}]}}`}
	write(t, dir+"/projects/-x/S1.jsonl", append(claude, "")...)
	check("claude", 61015, 0, 0, true)
	claude = append(claude, `{"type":"system","subtype":"compact_boundary","content":"Conversation compacted","compactMetadata":{"trigger":"manual","preTokens":61577,"postTokens":3118}}`,
		`{"type":"user","isCompactSummary":true,"message":{"content":"This session is being continued"}}`,
		`{"type":"user","message":{"content":"<command-name>/compact</command-name>"}}`)
	write(t, dir+"/projects/-x/S1.jsonl", append(claude, "")...)
	check("claude", 3118, 0, 1, true)
	size := func(n string) string {
		return `{"type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":90000},"last_token_usage":{"total_tokens":` + n + `},"model_context_window":258400}}}`
	}
	codex := []string{`{"type":"session_meta","payload":{"id":"S1","cwd":"` + dir + `"}}`,
		`{"type":"event_msg","payload":{"type":"task_started"}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"UserMessage","content":[{"type":"text","text":"go"}]}}}`,
		`{"type":"event_msg","payload":{"type":"item_completed","item":{"type":"AgentMessage","content":[{"type":"text","text":"Looking."}]}}}`,
		size("90321"), `{"type":"event_msg","payload":{"type":"turn_aborted"}}`}
	write(t, dir+"/sessions/r.jsonl", append(codex, "")...)
	check("codex", 90321, 258400, 0, true)
	codex = append(codex, `{"type":"event_msg","payload":{"type":"task_started"}}`, `{"type":"compacted","payload":{"message":"x"}}`, size("6768"), `{"type":"event_msg","payload":{"type":"task_complete"}}`)
	write(t, dir+"/sessions/r.jsonl", append(codex, "")...)
	check("codex", 6768, 258400, 1, true) // which is no reason to take the work for done
}

// Commands that the model works on begin a turn like anything the user says.
func TestClaudeCommands(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	line := func(s string) string {
		return `{"type":"user","message":{"content":` + strconv.Quote(s) + `}}`
	}
	answer := func(id string) string {
		return `{"type":"assistant","message":{"id":"` + id + `","content":[{"type":"text","text":"` + id + `"}]}}`
	}
	write(t, dir+"/projects/-x/S1.jsonl", line("go"), answer("m1"),
		line("<command-message>simplify</command-message>\n<command-name>/simplify</command-name>\n<command-args>only a.txt</command-args>"),
		`{"type":"user","isMeta":true,"message":{"content":[{"type":"text","text":"You are improving"}]}}`, answer("m2"),
		line("<command-message>verify</command-message>\n<command-name>/verify</command-name>"), answer("m3"),
		line("<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args>all tests pass</command-args>"),
		line("<local-command-stdout>Goal set: all tests pass</local-command-stdout>"), answer("m4"),
		line("<command-name>/goal</command-name>\n            <command-message>goal</command-message>\n            <command-args>clear</command-args>"),
		line("<command-name>/effort</command-name>\n            <command-message>effort</command-message>\n            <command-args>high</command-args>"), "")
	check(t, Query{Agent: "claude", Session: "S1"}, "S1", turn("go", "m1"), turn("/simplify only a.txt", "m2"), turn("/verify", "m3"), turn("/goal all tests pass", "m4"))
}

// A review of Codex is one turn of the conversation, though the work on it has
// an id of its own.
func TestCodexReview(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	event := func(s string) string { return `{"type":"event_msg","payload":` + s + `}` }
	item := func(turn, s string) string {
		return event(`{"type":"item_completed","turn_id":"` + turn + `","item":` + s + `}`)
	}
	write(t, dir+"/sessions/r.jsonl", `{"type":"session_meta","payload":{"id":"S1","cwd":"`+dir+`"}}`,
		item("t1", `{"type":"EnteredReviewMode","target":{"type":"custom","instructions":"all of it"}}`),
		event(`{"type":"task_started","turn_id":"t2"}`),
		item("t2", `{"type":"UserMessage","content":[{"type":"text","text":"all of it"}]}`),
		item("t1", `{"type":"ExitedReviewMode"}`),
		item("t1", `{"type":"AgentMessage","content":[{"type":"Text","text":"No bugs."}]}`),
		event(`{"type":"task_complete","turn_id":"t1","last_agent_message":null}`),
		event(`{"type":"task_started","turn_id":"t3"}`),
		item("t3", `{"type":"UserMessage","content":[{"type":"text","text":"go on"}]}`), "")
	turns, _, err := Read(Query{Agent: "codex", Session: "S1", Dir: dir})
	if err != nil || len(turns) != 2 || turns[0].ID != "t1" || turns[0].Ask != "/review all of it" || turns[0].Answer != "No bugs." || turns[0].Unfinished || turns[1].Ask != "go on" {
		t.Errorf("%+v %v", turns, err)
	}
}
