// Package result finds what an agent finally answered. Every supported CLI
// keeps a transcript of its conversation; reading that is exact, while the
// terminal only shows a drawing of it.
package result

import (
	"bufio"
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strings"
	"time"
)

// Turn is one request and the last thing the agent said about it.
type Turn struct {
	// ID is what the CLI calls the request. Last is that of the last request in
	// it: more than one if some that Tengen has made are not shown as such.
	ID   string `json:"id,omitempty"`
	Last string `json:"-"`
	// Gone is true for what the user has gone back behind. The model does not
	// have it before it any more, but it was paid for.
	Gone   bool      `json:"-"`
	Ask    string    `json:"ask"`
	Answer string    `json:"answer"`
	Steps  []Step    `json:"steps,omitempty"` // what it did on the way
	Model  string    `json:"model,omitempty"`
	Start  time.Time `json:"start,omitzero"`
	End    time.Time `json:"end,omitzero"` // of the last thing it did
	// Open is what it has begun to do and has no result of yet: a command, or
	// the name of another tool.
	Open []Call `json:"-"`
	// Unfinished is true if it had said something, but was still in the middle
	// of the work: that is no answer yet.
	Unfinished bool `json:"unfinished,omitempty"`
	// Between is true if it was about to go on, though it has said something and
	// nothing is open. Only Claude Code has that beside Unfinished: a turn of it
	// can also end there, if somebody ends the program.
	Between bool `json:"-"`
	// Failed is why the CLI could not go on, in its own words. It is no answer
	// either, though some CLIs write it down as one.
	Failed string  `json:"failed,omitempty"`
	Limit  bool    `json:"limit,omitempty"`  // it failed because its plan is used up
	Tokens *Tokens `json:"tokens,omitempty"` // nil if that is not known
	// Holds is how many tokens of the conversation the model had before it at the
	// end of the turn, out of Room if the CLI says that. Compacted counts how often
	// the conversation was replaced by a summary until then.
	Holds     int `json:"holds,omitempty"`
	Room      int `json:"room,omitempty"`
	Compacted int `json:"compacted,omitempty"`
	// Requests are what Tokens is the sum of.
	Requests []Request `json:"-"`
}

// Call is something an agent has begun to do, and what it says that is for.
type Call struct{ What, Why string }

// Step is one thing an agent did: "run", "edit", "read", "search", "web",
// "tool", "team"
// for the means Tengen gives it, "say" for a remark between two others, or
// "you" for what the user said to it while it was working.
type Step struct {
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	At   time.Time `json:"at,omitzero"`
}

type Query struct {
	Agent   string
	Dir     string          // where the agent runs
	Session string          // conversation id, if known
	Since   time.Time       // when the agent was started
	Now     bool            // it has ended, so what it was asked in is its conversation, also without an answer
	Taken   map[string]bool // conversations that belong to other terminals
	Ask     string          // if set, only a conversation that began with this
	Forks   []Fork          // which conversations go on from another one
}

// Fork tells where a conversation of Antigravity came from. It writes down only
// what is new in it.
type Fork struct {
	Session string `json:"session"`
	From    string `json:"from"`
	Before  int    `json:"before,omitempty"` // the first step that was left out, 0 if that is not known
}

// Supported tells whether transcripts of this agent can be read.
func Supported(agent string) bool {
	switch agent {
	case "claude", "codex", "antigravity", "gemini": // the last only for conversations from before
		return true
	}
	return false
}

// Read returns the turns so far, and the conversation id.
func Read(q Query) ([]Turn, string, error) {
	switch q.Agent {
	case "claude":
		paths, err := filepath.Glob(filepath.Join(configDir("CLAUDE_CONFIG_DIR", ".claude"), "projects", "*", q.Session+".jsonl"))
		if err != nil || len(paths) == 0 || q.Session == "" {
			return nil, q.Session, err
		}
		turns, err := parseFile(paths[0], claude)
		spread(turns, claudeSubagents(paths[0]))
		return turns, q.Session, err
	case "antigravity":
		turns, _, err := readAntigravity(q.Session, q.Forks)
		return turns, q.Session, err
	case "gemini":
		dirs, _ := filepath.Glob(filepath.Join(geminiDir(), "tmp", "*"))
		for _, dir := range dirs {
			if root, err := os.ReadFile(filepath.Join(dir, ".project_root")); err == nil && realPath(strings.TrimSpace(string(root))) == realPath(q.Dir) {
				return discover(q, filepath.Join(dir, "chats"), gemini, geminiStart)
			}
		}
		return nil, q.Session, nil
	case "codex":
		return discover(q, filepath.Join(configDir("CODEX_HOME", ".codex"), "sessions"), codex, codexStart)
	}
	return nil, "", nil
}

func configDir(env, name string) string {
	if dir := os.Getenv(env); dir != "" {
		return dir
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, name)
}

func geminiDir() string {
	if dir := os.Getenv("GEMINI_CLI_HOME"); dir != "" {
		return filepath.Join(dir, ".gemini")
	}
	return configDir("", ".gemini")
}

type lines func() ([]byte, error)

type parser func(next lines) ([]Turn, error)

func parseFile(path string, parse parser) ([]Turn, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return parseReader(f, parse)
}

func parseReader(r io.Reader, parse parser) ([]Turn, error) {
	in := bufio.NewReaderSize(r, 1<<16)
	// The last line may still be half written, so one without an end is left for next time.
	return parse(func() ([]byte, error) { return in.ReadBytes('\n') })
}

// each calls f for every line it understands.
func each[T any](next lines, f func(T)) error {
	for {
		line, err := next()
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
		var v T
		if json.Unmarshal(line, &v) == nil {
			f(v)
		}
	}
}

// text reads content that is either a string or a list of parts.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct{ Type, Text string }
	json.Unmarshal(raw, &parts)
	var out []string
	for _, p := range parts {
		if p.Text != "" && p.Type != "thinking" {
			out = append(out, p.Text)
		}
	}
	return strings.Join(out, "\n")
}

type talk struct {
	turns []Turn
	now   time.Time         // of the line that is being read
	known map[string][2]int // where a message is in Requests: the turn, and the place there
}

func (t *talk) ask(id, s string, at time.Time) {
	if s = strings.TrimSpace(s); s != "" {
		next := Turn{ID: id, Last: id, Ask: s, Start: at, End: at}
		if n := len(t.turns); n > 0 {
			next.Holds, next.Room, next.Compacted = t.turns[n-1].Holds, t.turns[n-1].Room, t.turns[n-1].Compacted
		}
		t.turns = append(t.turns, next)
	}
}

// holds notes how full the context is. A size of 0 is not known.
func (t *talk) holds(n, room int) {
	if len(t.turns) == 0 {
		return
	}
	last := t.last()
	last.Holds, last.Room = cmp.Or(n, last.Holds), cmp.Or(room, last.Room)
}

func (t *talk) compacted(holds int) {
	if len(t.turns) > 0 {
		t.last().Compacted++
		t.last().Holds = holds
	}
}

func (t *talk) last() *Turn {
	if len(t.turns) == 0 {
		t.turns = append(t.turns, Turn{})
	}
	return &t.turns[len(t.turns)-1]
}

// seen notes when and with which model the agent was active.
func (t *talk) seen(at time.Time, model string) {
	if len(t.turns) == 0 {
		return
	}
	last := t.last()
	if at.After(last.End) {
		last.End = at
	}
	if model != "" && !strings.HasPrefix(model, "<") { // Claude Code calls its own messages <synthetic>
		last.Model = model
	}
}

// took counts tokens for the present turn. One request can be told in several
// lines, which have the same id then.
func (t *talk) took(n Tokens, id, model string, at time.Time) {
	if len(t.turns) == 0 || n == (Tokens{}) {
		return
	}
	last := t.last()
	last.Tokens = last.Tokens.Add(&n)
	if i, ok := t.known[id]; ok && id != "" {
		r := &t.turns[i[0]].Requests[i[1]]
		r.Tokens = r.plus(n)
		return
	}
	if t.known == nil {
		t.known = map[string][2]int{}
	}
	t.known[id] = [2]int{len(t.turns) - 1, len(last.Requests)}
	last.Requests = append(last.Requests, Request{Used{at, n}, model})
}

// fail notes that the CLI gave up. Whatever comes after that shows that it did not.
func (t *talk) fail(why string, limit bool) {
	if why = strings.TrimSpace(why); len(t.turns) > 0 {
		last := t.last()
		last.Failed, last.Limit = cmp.Or(why, "it failed"), limit || UsedUp(why)
	}
}

var usedUp = regexp.MustCompile(`(?i)\bhit your .{0,40}limit|usage limit (has been )?reached|exhausted your (quota|capacity)`)

// UsedUp tells whether a CLI says with this that nothing of its plan is left.
func UsedUp(why string) bool { return usedUp.MatchString(why) }

func (t *talk) step(kind, text string) {
	if len(t.turns) > 0 {
		t.last().Failed, t.last().Limit = "", false
	}
	text = strings.Join(strings.Fields(text), " ")
	if r := []rune(text); len(r) > 200 {
		text = string(r[:199]) + "…"
	}
	if text != "" && len(t.turns) > 0 {
		last := t.last()
		last.Steps = append(last.Steps, Step{kind, text, t.now})
	}
}

// heard notes what the user said in the middle of the work.
func (t *talk) heard(s string) {
	if s = strings.TrimSpace(s); s != "" && len(t.turns) > 0 {
		last := t.last()
		last.Steps = append(last.Steps, Step{"you", s, t.now})
	}
}

// Heard tells whether an agent has read what the user said to it.
func Heard(turns []Turn, said string) bool {
	return slices.ContainsFunc(turns, func(t Turn) bool {
		return same(t.Ask, said) || slices.ContainsFunc(t.Steps, func(s Step) bool { return s.Kind == "you" && same(s.Text, said) })
	})
}

// end is called when all is read. The answer itself is no step.
func (t *talk) end() []Turn {
	for i := range t.turns {
		s := t.turns[i].Steps
		if n := len(s) - 1; n >= 0 && s[n].Kind == "say" && t.turns[i].Answer != "" {
			t.turns[i].Steps = s[:n]
		}
	}
	return t.turns
}

// describe tells what a tool of any of the agents does with its arguments.
func describe(name string, raw json.RawMessage) (kind, text string) {
	var a map[string]any
	json.Unmarshal(raw, &a)
	first := func(keys ...string) string {
		for _, k := range keys {
			if s, ok := a[k].(string); ok && s != "" {
				return s
			}
		}
		return ""
	}
	file := func() string {
		return filepath.Base(filepath.ToSlash(strings.ReplaceAll(first("file_path", "path", "absolute_path", "notebook_path", "Path"), `\`, "/")))
	}
	switch name {
	case "Bash", "PowerShell", "run_shell_command", "exec_command", "shell", "run_command":
		if s := first("command", "cmd", "CommandLine"); s != "" {
			if strings.HasPrefix(s, "tengen ") || strings.HasPrefix(s, "narwhal ") {
				kind = "team"
			} else {
				kind = "run"
			}
			return kind, s
		}
	case "Edit", "Write", "MultiEdit", "NotebookEdit", "write_file", "replace", "edit", "edit_file":
		return "edit", file()
	case "Read", "read_file", "view_image":
		return "read", file()
	case "Grep", "Glob", "grep_search", "search_file_content", "glob", "list_directory", "LS":
		return "search", first("pattern", "query", "path", "dir_path")
	case "WebFetch", "WebSearch", "web_fetch", "google_web_search", "search_web":
		return "web", first("query", "url", "prompt")
	}
	kind = "tool"
	for _, server := range []string{"tengen__", "narwhal__"} { // the second in older conversations
		if _, tool, ok := strings.Cut(name, server); ok {
			name, kind = tool, "team"
		}
	}
	detail := first("toolSummary", "Role", "description", "task", "message", "question", "helper", "prompt")
	return kind, strings.TrimSpace(name + " " + detail)
}

func (t *talk) answer(s string, more bool) {
	if s = strings.TrimSpace(s); s == "" {
		return
	}
	last := t.last()
	if n := len(last.Steps) - 1; more && n >= 0 && last.Steps[n].Kind == "say" {
		s = last.Answer + "\n\n" + s
		last.Steps = last.Steps[:n]
	}
	last.Answer = s
	t.step("say", s)
}

// What the CLI itself adds to the conversation in the name of the user.
var added = regexp.MustCompile(`^(<(command-|local-command-|bash-|task-notification|system-reminder)|\[Request interrupted)`)

// A command of Claude Code that the model works on, as it is written down. Those
// that the CLI answers itself have the name first, except for a goal.
var ordered = regexp.MustCompile(`^(?:<command-message>[^<]*</command-message>\s*<command-name>(/[^<]+)</command-name>|<command-name>(/goal)</command-name>\s*<command-message>[^<]*</command-message>)(?:\s*<command-args>([\s\S]*?)</command-args>)?`)

// commandOf is what the user typed for it, or empty.
func commandOf(s string) string {
	m := ordered.FindStringSubmatch(s)
	if m == nil {
		return ""
	}
	args := strings.TrimSpace(m[3])
	if m[2] != "" && (args == "" || slices.Contains([]string{"clear", "stop", "off", "reset", "none", "cancel"}, args)) {
		return "" // it shows or ends the goal
	}
	return strings.TrimSpace(m[1] + m[2] + " " + args)
}

func claude(next lines) ([]Turn, error) {
	var t talk
	current, seen := "", counter{}
	type begun struct {
		id string
		Call
	}
	var open []begun
	opened := "" // the message that these belong to
	cut := false // by the user
	between := false
	var way path
	err := each(next, func(l struct {
		Type, Subtype                         string
		UUID, ParentUUID, LogicalParentUUID   string
		CompactMetadata                       struct{ PostTokens int }
		IsMeta, IsSidechain, IsCompactSummary bool
		IsAPIErrorMessage                     bool
		APIError                              any
		Timestamp                             time.Time
		Message                               struct {
			ID, Model string
			Content   json.RawMessage
			Usage     *claudeUsage
			Stop      string `json:"stop_reason"`
		}
		Attachment struct {
			Type, CommandMode string
			Prompt            json.RawMessage
		}
	}) {
		if l.UUID != "" && !l.IsSidechain {
			way.add(l.UUID, cmp.Or(l.ParentUUID, l.LogicalParentUUID))
		}
		if u := l.Message.Usage; u != nil {
			t.took(seen.more(l.Message.ID, u.tokens()), l.Message.ID, l.Message.Model, l.Timestamp)
		}
		if l.Subtype == "compact_boundary" && !l.IsSidechain {
			t.compacted(l.CompactMetadata.PostTokens)
		}
		if u := l.Message.Usage; u != nil && !l.IsSidechain {
			n := u.tokens()
			t.holds(n.In+n.Cached+n.Out, 0)
		}
		if l.IsMeta || l.IsSidechain || l.IsCompactSummary {
			return
		}
		t.now = l.Timestamp
		s := text(l.Message.Content)
		switch l.Type {
		case "attachment": // written when it was read, with the time it was sent
			if a := l.Attachment; a.Type == "queued_command" && a.CommandMode == "prompt" {
				if s := text(a.Prompt); !added.MatchString(s) {
					t.heard(s)
				}
			}
		case "user": // tool results have no text
			if order := commandOf(s); order != "" || !added.MatchString(s) {
				t.ask(l.UUID, cmp.Or(order, s), l.Timestamp)
				cut = false
			} else if strings.HasPrefix(s, "[Request interrupted") {
				cut = true
			}
			t.seen(l.Timestamp, "")
			var parts []struct {
				ID string `json:"tool_use_id"`
			}
			json.Unmarshal(l.Message.Content, &parts)
			between = false
			for _, p := range parts {
				between = between || p.ID != ""
				for i := range open {
					if open[i].id == p.ID {
						open = slices.Delete(open, i, i+1)
						break
					}
				}
			}
			if s != "" { // what was cut off before has no result
				open = nil
			}
		case "assistant": // one message is spread over several lines
			if l.Message.Model == "<synthetic>" && s == "No response requested." {
				return // written when a conversation is opened again
			}
			cut, between = false, l.Message.Stop == "tool_use"
			if l.IsAPIErrorMessage {
				open, current = nil, ""
				t.fail(s, l.APIError == "usage_limit_reached")
				t.seen(l.Timestamp, "")
				return
			}
			if l.Message.ID == "" || l.Message.ID != opened { // it goes on only with all results
				open, opened = nil, l.Message.ID
			}
			t.answer(s, l.Message.ID != "" && l.Message.ID == current)
			if s != "" {
				current = l.Message.ID
			}
			t.seen(l.Timestamp, l.Message.Model)
			var parts []struct {
				Type, Name, ID string
				Input          json.RawMessage
			}
			json.Unmarshal(l.Message.Content, &parts)
			for _, p := range parts {
				if p.Type == "tool_use" {
					var run struct{ Command, Description string }
					json.Unmarshal(p.Input, &run)
					open = append(open, begun{p.ID, Call{cmp.Or(run.Command, p.Name), run.Description}})
				}
				if p.Type == "tool_use" && p.Name != "ToolSearch" && p.Name != "TodoWrite" && p.Name != "AskUserQuestion" {
					t.step(describe(p.Name, p.Input))
				}
			}
		}
	})
	way.leave(t.turns)
	if n := len(t.turns); n > 0 {
		t.turns[n-1].Unfinished, t.turns[n-1].Between = cut && t.turns[n-1].Answer != "", between
		for _, o := range open {
			t.turns[n-1].Open, t.turns[n-1].Unfinished = append(t.turns[n-1].Open, o.Call), true
		}
	}
	return t.end(), err
}

// path is how the lines of a transcript of Claude Code follow each other. When
// the user goes back, the next one follows an earlier one, and what was between
// them stays in the file.
type path struct {
	before map[string]string
	at     map[string]int
	last   string
}

func (p *path) add(id, before string) {
	if p.at == nil {
		p.before, p.at = map[string]string{}, map[string]int{}
	}
	if _, ok := p.at[id]; !ok {
		p.at[id] = len(p.at)
	}
	p.before[id], p.last = before, id
}

// to returns the lines that lead to one of them, and the place in the file from
// which on that is all.
func (p *path) to(id string) (on map[string]bool, from int) {
	on = map[string]bool{}
	for id != "" && !on[id] {
		at, ok := p.at[id]
		if !ok {
			return on, from // the beginning is not known
		}
		on[id], from = true, at
		id = p.before[id]
	}
	return on, 0
}

func (p *path) leave(turns []Turn) {
	on, from := p.to(p.last)
	for i := range turns {
		if at, ok := p.at[turns[i].ID]; ok && at >= from && !on[turns[i].ID] {
			turns[i].Gone = true
		}
	}
}

func gemini(next lines) ([]Turn, error) {
	type message struct {
		ID, Type, Model string
		Timestamp       time.Time
		Content         json.RawMessage
		ToolCalls       []struct {
			Name string
			Args json.RawMessage
		}
	}
	var list []message
	err := each(next, func(l struct {
		message
		Rewind string                      `json:"$rewindTo"`
		Patch  struct{ Updates []message } `json:"$patch"`
	}) {
		at := func(id string) int {
			for i := range list {
				if list[i].ID == id {
					return i
				}
			}
			return -1
		}
		if i := at(l.Rewind); l.Rewind != "" && i >= 0 {
			list = list[:i]
		}
		for _, u := range l.Patch.Updates {
			if i := at(u.ID); i >= 0 && u.Content != nil {
				list[i].Content = u.Content
			}
		}
		if l.ID == "" {
			return
		}
		if i := at(l.ID); i >= 0 {
			list[i] = l.message
		} else {
			list = append(list, l.message)
		}
	})
	var t talk
	for _, m := range list {
		t.now = m.Timestamp
		s := text(m.Content)
		switch {
		case m.Type == "user" && !strings.HasPrefix(s, "<session_context>"):
			t.ask("", s, m.Timestamp)
		case m.Type == "gemini":
			t.answer(s, false)
			t.seen(m.Timestamp, m.Model)
			for _, c := range m.ToolCalls {
				t.step(describe(c.Name, c.Args))
			}
		}
	}
	return t.end(), err
}

type codexLine struct {
	Type      string
	Timestamp time.Time
	Payload   struct {
		Type         string
		ID, Cwd      string
		TurnID       string     `json:"turn_id"`
		Base         *codexBase `json:"history_base"`
		Timestamp    time.Time
		ThreadSource string `json:"thread_source"`
		LastMessage  string `json:"last_agent_message"`
		Error        json.RawMessage
		ErrorInfo    json.RawMessage `json:"codex_error_info"`
		Message      json.RawMessage
		Settings     struct{ Model string } `json:"thread_settings"`
		Info         *struct {
			Total codexUsage `json:"total_token_usage"`
			Last  struct {
				Total int `json:"total_tokens"`
			} `json:"last_token_usage"`
			Room int `json:"model_context_window"`
		}
		Item struct {
			Type                string
			Content             json.RawMessage
			Command             []string
			Server, Tool, Query string
			Arguments, Changes  json.RawMessage
		}
	}
}

func codex(next lines) ([]Turn, error) {
	var t talk
	model, turn := "", ""
	var total Tokens
	started, busy := false, false // a request, and whether what it is about is known
	cut, was := false, false      // it ended before it was done
	review := ""                  // the turn that is about to begin as one
	err := each(next, func(l codexLine) {
		p := l.Payload
		if l.Type == "compacted" {
			t.compacted(0) // how large it is comes next
			cut = cut || was
		}
		if l.Type != "event_msg" {
			return
		}
		t.now = l.Timestamp
		switch p.Type {
		case "task_started":
			was, started, busy, cut, turn = cut, true, false, false, p.TurnID
		case "user_message": // how older versions wrote it
			t.ask(turn, text(p.Message), l.Timestamp)
		case "token_count":
			if p.Info != nil {
				now := p.Info.Total.tokens()
				t.took(now.since(total), "", model, l.Timestamp)
				total = now
				t.holds(p.Info.Last.Total, p.Info.Room)
			}
		case "thread_settings_applied":
			model = p.Settings.Model
		case "turn_aborted":
			started, busy, cut = false, false, true
		case "error": // how older versions wrote it
			if info := string(p.ErrorInfo); !strings.Contains(info, "steer") && !strings.Contains(info, "rollback") {
				t.fail(plainError(text(p.Message)), strings.Contains(info, "usage_limit"))
			}
		case "task_complete": // repeats the last message
			started, busy = false, false
			if last := t.last(); strings.TrimSpace(p.LastMessage) != last.Answer {
				t.answer(p.LastMessage, false)
			}
			var failed struct {
				Message string
				Info    json.RawMessage `json:"codex_error_info"`
			}
			if json.Unmarshal(p.Error, &failed); failed.Message != "" {
				t.fail(plainError(failed.Message), strings.Contains(string(failed.Info), "usage_limit"))
			}
		case "item_completed":
			switch it := p.Item; it.Type {
			case "EnteredReviewMode": // by its command. The work itself has another id, which the conversation does not know
				review = cmp.Or(p.TurnID, turn)
			case "UserMessage":
				if s := text(it.Content); review != "" {
					t.ask(review, "/review "+s, l.Timestamp)
					review = ""
				} else if busy {
					t.heard(s)
				} else {
					t.ask(cmp.Or(p.TurnID, turn), s, l.Timestamp)
				}
				busy = started
			case "AgentMessage":
				t.answer(text(it.Content), false)
			case "CommandExecution":
				if n := len(it.Command); n > 0 {
					t.step("run", it.Command[n-1])
				}
			case "FileChange":
				t.step("edit", strings.Join(changed(it.Changes), ", "))
			case "McpToolCall":
				t.step(describe(it.Server+"__"+it.Tool, it.Arguments))
			case "WebSearch":
				t.step("web", it.Query)
			}
		}
		t.seen(l.Timestamp, model)
	})
	if n := len(t.turns); n > 0 && t.turns[n-1].Answer != "" {
		t.turns[n-1].Unfinished = started || cut
	}
	return t.end(), err
}

// plainError takes the message out of an answer of the service that was passed
// on as it is.
func plainError(s string) string {
	var in struct{ Error struct{ Message string } }
	if json.Unmarshal([]byte(s), &in) == nil && in.Error.Message != "" {
		return in.Error.Message
	}
	return s
}

// changed names the files of a Codex edit, which come as an object by path or
// as a list.
func changed(raw json.RawMessage) (names []string) {
	var byPath map[string]json.RawMessage
	if json.Unmarshal(raw, &byPath) == nil {
		for p := range byPath {
			names = append(names, filepath.Base(p))
		}
		sort.Strings(names)
		return
	}
	var list []struct{ Path string }
	json.Unmarshal(raw, &list)
	for _, c := range list {
		names = append(names, filepath.Base(c.Path))
	}
	return
}

// start is what the first line of a transcript tells about a conversation.
type start struct {
	id   string
	at   time.Time
	mine bool // the user's own conversation in this folder, not one of a subagent
}

func codexStart(q Query, line []byte) start {
	var l codexLine
	json.Unmarshal(line, &l)
	p := l.Payload
	return start{p.ID, p.Timestamp, l.Type == "session_meta" && (p.ThreadSource == "" || p.ThreadSource == "user") && realPath(p.Cwd) == realPath(q.Dir)}
}

func geminiStart(_ Query, line []byte) start {
	var l struct {
		SessionID, Kind string
		StartTime       time.Time
	}
	json.Unmarshal(line, &l)
	return start{l.SessionID, l.StartTime, l.SessionID != "" && (l.Kind == "" || l.Kind == "main")}
}

// discover finds the conversation of an agent that picks the id itself: the
// first one in which a model has done something that began in this folder after
// the terminal did. Until then the id stays open, because agents may start another
// conversation, for example after a sign-in.
func discover(q Query, dir string, parse parser, begin func(Query, []byte) start) ([]Turn, string, error) {
	type found struct {
		start
		path string
	}
	var all []found
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real // it can be a link to another disk, which WalkDir would not follow
	}
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil // a folder that vanished or does not exist yet is not a failure
		}
		if info, err := d.Info(); err != nil || info.ModTime().Before(q.Since.Add(-time.Second)) {
			return nil // file times are coarser than the clock
		}
		var s start
		parseFile(path, func(next lines) ([]Turn, error) {
			first, err := next()
			if err == nil {
				s = begin(q, first)
			}
			return nil, err
		})
		if q.Session != "" && s.id == q.Session || q.Session == "" && s.mine && !q.Taken[s.id] && !s.at.Before(q.Since) {
			all = append(all, found{s, path})
		}
		return nil
	})
	sort.Slice(all, func(i, j int) bool { return all[i].at.Before(all[j].at) })
	open := func(path string) ([]Turn, error) {
		if q.Agent == "codex" {
			return parseCodex(dir, path)
		}
		return parseFile(path, parse)
	}
	if q.Agent == "codex" && q.Session != "" && len(all) > 1 { // the user went back in it
		turns, err := open(all[len(all)-1].path)
		if err != nil {
			return nil, q.Session, err
		}
		for _, f := range all[:len(all)-1] {
			old, _ := open(f.path)
			for _, t := range old {
				if !slices.ContainsFunc(turns, func(x Turn) bool { return x.ID == t.ID && x.Start.Equal(t.Start) }) {
					t.Gone = true
					turns = append(turns, t)
				}
			}
		}
		slices.SortStableFunc(turns, func(a, b Turn) int { return a.Start.Compare(b.Start) })
		return turns, q.Session, nil
	}
	var last []Turn
	for _, f := range all {
		turns, err := open(f.path)
		if err != nil {
			return nil, q.Session, err
		}
		if q.Session == "" && q.Ask != "" && (len(turns) == 0 || !same(turns[0].Ask, q.Ask)) {
			continue
		}
		if q.Session == "" && slices.ContainsFunc(turns, func(t Turn) bool { return t.Answer != "" || len(t.Steps) > 0 || t.Holds > 0 }) {
			return turns, f.id, nil
		}
		if last = turns; q.Now && len(turns) > 0 {
			return turns, f.id, nil
		}
	}
	return last, q.Session, nil
}

// same ignores differences in white space, which terminals may change.
func same(a, b string) bool { return slices.Equal(strings.Fields(a), strings.Fields(b)) }

func realPath(p string) string {
	p = filepath.Clean(p)
	if runtime.GOOS == "windows" { // other spellings of the same path
		p = strings.TrimPrefix(p, `\\?\`)
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	if runtime.GOOS == "windows" {
		p = strings.ToLower(p)
	}
	return p
}
