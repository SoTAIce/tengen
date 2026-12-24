package result

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func tokensOf(t *testing.T, q Query, want ...Tokens) {
	t.Helper()
	turns, _, err := Read(q)
	if err != nil || len(turns) != len(want) {
		t.Fatal(turns, err)
	}
	for i, w := range want {
		if got := turns[i].Tokens; got == nil && w != (Tokens{}) || got != nil && *got != w {
			t.Errorf("%s: turn %d: %+v, want %+v", q.Agent, i, got, w)
		}
	}
}

func TestClaudeTokens(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	file := filepath.Join(dir, "projects", "p", "s1.jsonl")
	write(t, file,
		`{"type":"user","timestamp":"2026-01-01T00:00:00Z","message":{"content":"one"}}`,
		// a message on two lines, and the final number only on the second
		`{"type":"assistant","timestamp":"2026-01-01T00:00:01Z","message":{"id":"m1","content":[{"type":"text","text":"a"}],"usage":{"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":2}}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:02Z","message":{"id":"m1","content":[{"type":"tool_use","id":"t","name":"Read","input":{}}],"usage":{"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":50}}}`,
		`{"type":"user","timestamp":"2026-01-01T00:01:00Z","message":{"content":"two"}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:01:01Z","message":{"id":"m2","content":[{"type":"text","text":"b"}],"usage":{"input_tokens":4,"output_tokens":5}}}`,
		`{"type":"user","timestamp":"2026-01-01T00:02:00Z","message":{"content":"three"}}`, "")
	q := Query{Agent: "claude", Session: "s1"}
	tokensOf(t, q, Tokens{21, 300, 50}, Tokens{4, 0, 5}, Tokens{})
	sub := filepath.Join(dir, "projects", "p", "s1", "subagents", "agent-1.jsonl")
	one := `{"isSidechain":true,"type":"assistant","timestamp":"2026-01-01T00:00:30Z","message":{"id":"x1","usage":{"input_tokens":100,"output_tokens":7}}}`
	write(t, sub, one, "")
	tokensOf(t, q, Tokens{121, 300, 57}, Tokens{4, 0, 5}, Tokens{})
	write(t, sub, one, `{"isSidechain":true,"type":"assistant","timestamp":"2026-01-01T00:01:30Z","message":{"id":"x2","usage":{"input_tokens":1000,"output_tokens":1}}}`, "")
	os.Chtimes(sub, time.Now(), time.Now().Add(time.Second))
	tokensOf(t, q, Tokens{121, 300, 57}, Tokens{1004, 0, 6}, Tokens{})
}

func TestCodexTokens(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	count := func(in, cached, out string) string {
		return `{"type":"event_msg","timestamp":"2026-01-01T00:00:05Z","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":` + in + `,"cached_input_tokens":` + cached + `,"output_tokens":` + out + `}}}}`
	}
	write(t, filepath.Join(dir, "sessions", "rollout-1.jsonl"),
		`{"type":"session_meta","payload":{"id":"c1","timestamp":"2026-01-01T00:00:00Z","cwd":"`+filepath.ToSlash(dir)+`"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"one"}}`,
		`{"type":"event_msg","payload":{"type":"token_count","info":null}}`,
		count("100", "60", "10"), count("100", "60", "10"), count("250", "160", "30"),
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"a"}}`,
		`{"type":"event_msg","payload":{"type":"user_message","message":"two"}}`,
		count("300", "200", "31"),
		`{"type":"event_msg","payload":{"type":"task_complete","last_agent_message":"b"}}`, "")
	tokensOf(t, Query{Agent: "codex", Session: "c1", Dir: dir}, Tokens{90, 160, 30}, Tokens{10, 40, 1})
}

func TestSpread(t *testing.T) {
	at := time.Now()
	turns := []Turn{{Start: at}, {Start: at.Add(time.Minute)}}
	Spread(turns, []Used{{at.Add(-time.Second), Tokens{1, 0, 0}}, {at.Add(time.Second), Tokens{2, 0, 0}}, {at.Add(time.Hour), Tokens{0, 0, 5}}})
	if *turns[0].Tokens != (Tokens{3, 0, 0}) || *turns[1].Tokens != (Tokens{0, 0, 5}) {
		t.Error(turns)
	}
	Spread(nil, []Used{{at, Tokens{1, 1, 1}}})
}

func TestRequests(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	file := filepath.Join(dir, "projects", "p", "s1.jsonl")
	write(t, file,
		`{"type":"user","timestamp":"2026-01-01T00:00:00Z","message":{"content":"one"}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:01Z","message":{"id":"m1","model":"big","usage":{"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":2}}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:00:02Z","message":{"id":"m1","model":"big","usage":{"input_tokens":1,"cache_creation_input_tokens":20,"cache_read_input_tokens":300,"output_tokens":50}}}`,
		`{"type":"assistant","timestamp":"2026-01-01T03:00:00Z","message":{"id":"m2","model":"big","usage":{"input_tokens":4,"output_tokens":5}}}`, "")
	write(t, filepath.Join(dir, "projects", "p", "s1", "subagents", "agent-1.jsonl"),
		`{"type":"assistant","timestamp":"2026-01-01T00:30:00Z","message":{"id":"x1","model":"small","usage":{"input_tokens":100,"output_tokens":1}}}`,
		`{"type":"assistant","timestamp":"2026-01-01T00:30:01Z","message":{"id":"x1","model":"small","usage":{"input_tokens":100,"output_tokens":7}}}`, "")
	turns, _, err := Read(Query{Agent: "claude", Session: "s1"})
	if err != nil || len(turns) != 1 {
		t.Fatal(turns, err)
	}
	at := func(s string) time.Time { x, _ := time.Parse(time.RFC3339, s); return x }
	want := []Request{
		{Used{at("2026-01-01T00:00:01Z"), Tokens{21, 300, 50}}, "big"},
		{Used{at("2026-01-01T03:00:00Z"), Tokens{4, 0, 5}}, "big"},
		{Used{at("2026-01-01T00:30:00Z"), Tokens{100, 0, 7}}, "small"},
	}
	if got := turns[0].Requests; len(got) != 3 || got[0] != want[0] || got[1] != want[1] || got[2] != want[2] {
		t.Errorf("%+v", got)
	}
}
