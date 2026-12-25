package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
	"tengen/internal/term"
)

const pushToken = "ingest-secret-0123456789"

// board stands in for the dashboard. It keeps what it was sent, and does with
// events and limits what server.mjs does with them, as far as it matters here.
type board struct {
	*httptest.Server
	mu       sync.Mutex
	ahead    time.Duration // of its clock before that of Tengen
	now      func() time.Time
	code     int // what it answers, if not 200
	bodies   []string
	events   []map[string]any
	paths    []string
	sessions map[string]*boardCard
	limits   map[string]*boardPlan
	usage    map[string]map[string]any
	devices  map[string]bool
}

type boardCard struct {
	Status, LastEvent, Project, Prompt, Action, Note, Reply string
	UpdatedAt, AttentionSince, TurnStartedAt, DoneAt        float64
	lastSrc                                                 float64
	Tengen                                                  any
}

type boardPlan struct {
	Rates      map[string]map[string]any `json:"rate_limits"`
	Items      []map[string]any
	Error      map[string]any
	ReceivedAt float64
}

func newBoard(t *testing.T, now func() time.Time) *board {
	b := &board{now: now, sessions: map[string]*boardCard{}, limits: map[string]*boardPlan{}, usage: map[string]map[string]any{}, devices: map[string]bool{}}
	b.Server = httptest.NewServer(b)
	t.Cleanup(b.Close)
	return b
}

func (b *board) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.mu.Lock()
	defer b.mu.Unlock()
	raw, _ := io.ReadAll(r.Body)
	b.bodies, b.paths = append(b.bodies, string(raw)), append(b.paths, r.URL.Path)
	if b.code != 0 {
		w.WriteHeader(b.code)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+pushToken {
		w.WriteHeader(401)
		return
	}
	var body struct {
		Device, Source string
		SentAt         float64
		Items          []map[string]any
		Summary        map[string]any
	}
	json.Unmarshal(raw, &body)
	now := float64(b.now().Add(b.ahead).UnixMilli())
	b.devices[body.Device] = true
	if r.URL.Path == "/api/usage" {
		b.usage[body.Source] = body.Summary
	}
	slices.SortStableFunc(body.Items, func(x, y map[string]any) int { return int(num(x["ts"]) - num(y["ts"])) })
	for _, x := range body.Items {
		at := min(now, num(x["ts"])+now-body.SentAt)
		if x["kind"] == "limits" {
			b.limit(x, at, now)
		} else {
			b.event(x, at)
		}
	}
	io.WriteString(w, `{"ok":true}`)
}

func num(v any) float64 { n, _ := v.(float64); return n }
func str(v any) string  { s, _ := v.(string); return s }

func (b *board) limit(x map[string]any, at, now float64) {
	p := b.limits[str(x["source"])]
	if p == nil {
		p = &boardPlan{}
		b.limits[str(x["source"])] = p
	}
	if l, ok := x["limits"].(map[string]any); ok && now-at <= 600_000 {
		p.Rates, p.Items, p.Error, p.ReceivedAt = map[string]map[string]any{}, nil, nil, now
		for k, v := range l["rate_limits"].(map[string]any) {
			p.Rates[k] = v.(map[string]any)
		}
		if items, ok := x["items"].([]any); ok {
			for _, i := range items {
				p.Items = append(p.Items, i.(map[string]any))
			}
		}
	}
	if e, ok := x["error"].(map[string]any); ok {
		p.Error = e
		if num(e["lastOkAt"]) > 0 {
			e["lastOkAt"] = min(now, num(e["lastOkAt"])+now-num(x["sentAt"]))
		}
	}
}

func (b *board) event(x map[string]any, at float64) {
	b.events = append(b.events, x)
	key := str(x["source"]) + ":" + str(x["session_id"])
	s := b.sessions[key]
	if s == nil {
		s = &boardCard{}
		b.sessions[key] = s
	}
	s.Project = str(x["cwd"])
	if num(x["ts"]) < s.lastSrc {
		return
	}
	s.lastSrc = num(x["ts"])
	event, before := str(x["event"]), s.Status
	s.Tengen = x["tengen"]
	if event == "TeamUpdate" {
		return
	}
	at = max(at, s.UpdatedAt)
	s.UpdatedAt, s.LastEvent = at, event
	asking := event == "PreToolUse" && x["tool"] == "AskUserQuestion"
	s.Status = map[string]string{"UserPromptSubmit": "running", "PreToolUse": "running", "PostToolUse": "running", "Notification": "attention", "PermissionRequest": "attention",
		"StopFailure": "attention", "Stop": "done", "Interrupt": "idle", "SessionEnd": "ended"}[event]
	if asking {
		s.Status = "attention"
	}
	if s.Status == "attention" && before != "attention" {
		s.AttentionSince = at
	} else if s.Status != "attention" {
		s.AttentionSince = 0
	}
	if p := str(x["prompt"]); p != "" {
		s.Prompt = p
	}
	s.Action, s.Note = str(x["action"]), ""
	if s.Status == "attention" {
		s.Note = s.Action + str(x["message"])
	}
	switch event {
	case "UserPromptSubmit":
		s.TurnStartedAt, s.DoneAt = at, 0
	case "Stop":
		s.DoneAt, s.Reply = at, str(x["reply"])
	}
}

func (b *board) card(key string) boardCard {
	b.mu.Lock()
	defer b.mu.Unlock()
	if s := b.sessions[key]; s != nil {
		return *s
	}
	return boardCard{}
}

// told returns the events since the last time.
func (b *board) told() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	var out []string
	for _, e := range b.events {
		out = append(out, str(e["event"]))
	}
	b.events = nil
	return strings.Join(out, " ")
}

func (b *board) sent() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	s := strings.Join(b.bodies, "\n")
	b.bodies = nil
	return s
}

func (b *board) fail(code int) { b.mu.Lock(); b.code = code; b.mu.Unlock() }

// desk is a Hub of which the test decides what goes on, what time it is, and
// what is left of the plans.
type desk struct {
	*env
	p      *push
	mu     sync.Mutex
	at     time.Time
	reads  []string
	usage  map[string]agent.Usage
	failed error
	views  []TerminalView
}

func (d *desk) now() time.Time { d.mu.Lock(); defer d.mu.Unlock(); return d.at }

func (d *desk) pass(t time.Duration) { d.mu.Lock(); d.at = d.at.Add(t); d.mu.Unlock() }

func newDesk(t *testing.T) *desk {
	t.Helper()
	home, data := t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", data)
	t.Setenv("CODEX_HOME", data)
	t.Setenv("GEMINI_CLI_HOME", data)
	// Other commands than the usual, so that no real CLI is ever started.
	os.WriteFile(filepath.Join(home, "config.json"), []byte(`{"agents":{"claude":{"command":"no-such-claude"},"codex":{"command":"no-such-codex"},"antigravity":{"command":"no-such-agy"}}}`), 0o600)
	d := &desk{env: &env{t: t, home: home}, at: time.Now().Round(time.Millisecond), usage: map[string]agent.Usage{}}
	d.open()
	repo := &store.Repo{ID: "r", Name: "shop-api", Path: filepath.Join(home, "very", "secret-path", "shop-api")}
	d.hub.store.Update(func(x *store.Data) error { x.Repos = append(x.Repos, repo); return nil })
	return d
}

func init() { collectorConf = "" } // whether it is there must not matter to the tests

// open starts the Hub, but none of what the push does by itself.
func (d *desk) open() {
	d.t.Helper()
	st, err := store.Open(d.home)
	if err != nil {
		d.t.Fatal(err)
	}
	agents, err := agent.Load(d.home)
	if err != nil {
		d.t.Fatal(err)
	}
	agents.UseSource(agent.Source{Has: func(string) bool { return true }, Now: d.now, Read: func(_ context.Context, id, account string) (agent.Usage, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		d.reads = append(d.reads, id)
		return d.usage[id], d.failed
	}})
	hub, err := newHub(d.home, st, agents)
	if err != nil {
		d.t.Fatal(err)
	}
	d.hub, d.p = hub, newPush(d.home, hub) // the one of the Hub is left alone, so that nothing happens by itself
	d.p.now = d.now
	d.p.state = func() State {
		s := State{}
		hub.store.View(func(x *store.Data) {
			for _, r := range x.Repos {
				s.Repos = append(s.Repos, *r)
			}
			for _, w := range x.Workspaces {
				s.Workspaces = append(s.Workspaces, *w)
			}
		})
		s.Terminals = slices.Clone(d.views)
		return s
	}
	srv := httptest.NewServer(hub.Handler(token, fstest.MapFS{"index.html": {Data: []byte("ui")}}))
	d.url = srv.URL
	d.t.Cleanup(func() { hub.Close(); srv.Close() })
}

// add makes a conversation with a workspace of its own, or a helper.
func (d *desk) add(id, kind, parent, prompt string) {
	x := store.Terminal{ID: id, WorkspaceID: "w" + id, Agent: kind, Parent: parent, Prompt: prompt, SessionID: "s-" + id, StartedAt: d.now().Add(-time.Second)}
	d.hub.store.Update(func(s *store.Data) error {
		kept := x
		s.Terminals = append(s.Terminals, &kept)
		s.Workspaces = append(s.Workspaces, &store.Workspace{ID: x.WorkspaceID, RepoID: "r", Path: filepath.Join(d.home, id)})
		return nil
	})
	d.views = append(d.views, TerminalView{Terminal: x, Running: true, Status: term.Status{State: status.Working}})
}

func (d *desk) view(id string) *TerminalView {
	for i := range d.views {
		if d.views[i].ID == id {
			return &d.views[i]
		}
	}
	d.t.Fatal("no terminal ", id)
	return nil
}

func (d *desk) is(id string, state status.State, kind, msg string) {
	v := d.view(id)
	v.Status = term.Status{State: state, Kind: kind, Msg: msg}
	if state == status.Done {
		v.Answer = "done"
	}
	d.tick()
}

// tick is what the two loops do when something has happened.
func (d *desk) tick() {
	d.p.observe()
	d.p.step(context.Background())
}

func (d *desk) wait(t time.Duration) { d.pass(t); d.tick() }

func (d *desk) connect(b *board, level string) {
	d.t.Helper()
	if err := d.p.edit(PushEdit{On: true, Server: b.URL, Token: pushToken, Device: "desk", Level: level}); err != nil {
		d.t.Fatal(err)
	}
}

// says writes the record of a conversation of Claude Code.
func (d *desk) says(id string, lines ...string) {
	path := filepath.Join(os.Getenv("CLAUDE_CONFIG_DIR"), "projects", "p", "s-"+id+".jsonl")
	os.MkdirAll(filepath.Dir(path), 0o755)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		d.t.Fatal(err)
	}
	defer f.Close()
	for _, l := range lines {
		io.WriteString(f, strings.ReplaceAll(l, "NOW", d.now().UTC().Format("2006-01-02T15:04:05.000Z07:00"))+"\n")
	}
}

func (d *desk) counted() int { d.mu.Lock(); defer d.mu.Unlock(); return len(d.reads) }

func plan(five, week float64, resets time.Time) agent.Usage {
	return agent.Usage{SignedIn: true, Email: "somebody@example.com", Plan: "max", Windows: []agent.Window{
		{Minutes: 300, Used: five, Resets: resets}, {Minutes: 10080, Used: week, Resets: resets.Add(48 * time.Hour)}, {Name: "Opus", Minutes: 10080, Used: 99}}}
}

// ---- usage is never read because of the push ----

func TestPushReadsNoUsage(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.usage = map[string]agent.Usage{"claude": plan(12.5, 40, d.now().Add(time.Hour)), "codex": plan(1, 2, d.now().Add(time.Hour))}
	d.connect(b, levelFull)
	d.add("a", "claude", "", "hello")
	for range 300 {
		d.wait(2 * time.Second)
		d.p.view()
	}
	if n := d.counted(); n != 0 {
		t.Fatalf("the push made %d readings", n)
	}
	// That it is on counts as somebody who looks, but seldom, and pushing often
	// does not make it more.
	d.hub.push.Store(d.p)
	last, first := map[string]time.Time{}, d.now()
	for d.now().Before(first.Add(3 * time.Hour)) {
		seen := d.counted()
		d.hub.keepUsageFresh()
		for _, id := range d.reads[seen:] {
			if gap := d.now().Sub(last[id]); !last[id].IsZero() && gap < 10*time.Minute {
				t.Fatalf("%s was read again after %v", id, gap)
			}
			last[id] = d.now()
		}
		d.wait(17 * time.Second)
	}
	if n := d.counted(); n < 45 || n > 3*18 { // three agents, every ten minutes
		t.Error("read", n, "times in three hours")
	}
	// An open page wants Claude no more often either.
	d.hub.screens.Add(1)
	defer d.hub.screens.Add(-1)
	d.reads, first = nil, d.now()
	for d.now().Before(first.Add(time.Hour)) {
		d.hub.keepUsageFresh()
		d.wait(20 * time.Second)
	}
	count := map[string]int{}
	for _, id := range d.reads {
		count[id]++
	}
	if count["claude"] > 6 || count["codex"] < 11 || count["codex"] > 12 {
		t.Error("in an hour:", count)
	}
	// Without page, feed and push nobody asks.
	d.hub.screens.Add(-1)
	defer d.hub.screens.Add(1)
	d.p.edit(PushEdit{Server: b.URL})
	d.reads = nil
	d.pass(time.Hour)
	if d.hub.keepUsageFresh(); d.counted() != 0 {
		t.Error("read for nobody")
	}
}

// ---- the plans ----

func TestPushPlans(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	resets := d.now().Add(90 * time.Minute).Truncate(time.Second)
	d.usage = map[string]agent.Usage{"claude": plan(12.54, 40, resets), "codex": plan(1, 2, resets), "antigravity": {SignedIn: true, Windows: []agent.Window{
		{Name: "Claude and GPT models", Minutes: 300, Used: 90}, {Name: "Gemini Models", Minutes: 300, Used: 25, Resets: resets}, {Name: "Claude and GPT models", Minutes: 10080, Used: 7}}}}
	d.hub.refreshUsage(agent.Watched)
	d.connect(b, levelState)
	d.tick()
	want := func(source, slot string, used float64, resets any, label any) {
		t.Helper()
		if p := b.limits[source]; p == nil || p.Rates[slot]["used_percentage"] != used || p.Rates[slot]["resets_at"] != resets || p.Rates[slot]["label"] != label {
			t.Errorf("%s %s: %+v", source, slot, p)
		}
	}
	at := float64(resets.Unix())
	want("claude", "five_hour", 12.5, at, nil)
	want("claude", "seven_day", 40, at+48*3600, nil)
	want("codex", "five_hour", 1, at, nil)
	want("gemini", "five_hour", 25, at, "Gemini Models")
	want("gemini", "seven_day", 7, nil, "Claude and GPT models")
	if len(b.limits["gemini"].Items) != 3 || len(b.limits["claude"].Items) != 0 {
		t.Errorf("%+v", b.limits["gemini"].Items)
	}
	if s := b.sent(); strings.Contains(s, "example.com") || !strings.Contains(s, `"kind":"limits"`) {
		t.Error(s)
	}
	for range 5 { // old numbers told again would look new
		d.wait(time.Minute)
	}
	if s := b.sent(); strings.Contains(s, "limits") {
		t.Error("told again:", s)
	}

	d.pass(10 * time.Minute)
	d.failed = errors.New("HTTP 429 for somebody@example.com")
	d.hub.refreshUsage(agent.Watched)
	d.tick()
	e := b.limits["claude"].Error
	if e["code"] != "rate_limited" || !strings.Contains(str(e["hint"]), d.now().Add(10*time.Minute).Local().Format("15:04")) || len([]rune(str(e["hint"]))) > 160 {
		t.Errorf("%+v", e)
	}
	if u := d.hub.agents.Accounts("claude")[0].Usage; num(e["lastOkAt"]) != float64(u.At.UnixMilli()) {
		t.Errorf("last read %v, told %v", u.At.UnixMilli(), e["lastOkAt"])
	}
	want("claude", "five_hour", 12.5, at, nil)
	s := b.sent()
	d.wait(time.Minute)
	if strings.Contains(s, "example.com") || strings.Count(s, `"error"`) != 3 || strings.Contains(b.sent(), "error") {
		t.Error("each failure once:", s)
	}
	d.pass(10 * time.Minute)
	d.failed = nil
	d.hub.refreshUsage(agent.Watched)
	if d.tick(); b.limits["claude"].Error != nil {
		t.Error("still an error")
	}
}

// Numbers that nobody can take for current any more wait for the next reading.
func TestPushOldPlans(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.usage = map[string]agent.Usage{"claude": plan(12, 40, d.now().Add(time.Hour))}
	d.hub.refreshUsage(agent.Watched)
	d.pass(30 * time.Minute)
	d.connect(b, levelState)
	d.tick()
	if v := d.p.view(); b.limits["claude"] != nil || len(v.Plans) != 1 || !v.Plans[0].At.IsZero() || v.OkAt.IsZero() {
		t.Errorf("%+v %+v", b.limits["claude"], v)
	}
	d.hub.refreshUsage(agent.Pushed)
	d.tick()
	if v := d.p.view(); b.limits["claude"] == nil || !v.Plans[0].At.Equal(d.now()) {
		t.Errorf("%+v", v)
	}
}

func TestPushWithAnotherClock(t *testing.T) {
	for _, ahead := range []time.Duration{20 * time.Minute, -20 * time.Minute} {
		d := newDesk(t)
		b := newBoard(t, d.now)
		b.ahead = ahead
		d.usage = map[string]agent.Usage{"claude": plan(12, 40, d.now().Add(time.Hour))}
		d.hub.refreshUsage(agent.Watched)
		read := d.now()
		d.pass(3 * time.Minute)
		d.connect(b, levelState)
		d.tick()
		if p := b.limits["claude"]; p == nil || p.Rates["five_hour"]["used_percentage"] != 12.0 {
			t.Fatalf("%v ahead: %+v", ahead, p)
		}
		d.pass(8 * time.Minute)
		d.failed = errors.New("no")
		d.hub.refreshUsage(agent.Watched)
		d.tick()
		if e := b.limits["claude"].Error; num(e["lastOkAt"]) != float64(read.Add(ahead).UnixMilli()) {
			t.Errorf("%v ahead: %v, want %v", ahead, e["lastOkAt"], read.Add(ahead).UnixMilli())
		}
	}
}

func TestPushOfAnotherAccount(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	work, err := d.hub.agents.AddAccount("claude", "Work")
	if err != nil {
		t.Fatal(err)
	}
	d.usage = map[string]agent.Usage{"claude": plan(12, 40, d.now().Add(time.Hour))}
	d.hub.agents.UseAccount("claude", work)
	d.hub.refreshUsage(agent.Watched)
	d.connect(b, levelState)
	d.tick()
	b.sent()
	d.hub.agents.UseAccount("claude", "")
	d.wait(time.Second)
	if s := b.sent(); strings.Count(s, `"kind":"limits"`) != 1 || strings.Contains(s, "Work") {
		t.Error(s)
	}
}

// ---- conversations ----

func TestPushConversation(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelSummary)
	d.tick()
	d.add("a", "claude", "", "fix the bug")
	d.tick()
	if s := b.told(); s != "UserPromptSubmit PreToolUse" {
		t.Fatal(s)
	}
	begun := b.card("claude:a").TurnStartedAt
	d.wait(30 * time.Second)
	if s := b.told(); s != "" {
		t.Error("too often:", s)
	}
	d.wait(31 * time.Second)
	if s := b.told(); s != "PreToolUse" {
		t.Error(s)
	}

	// The same question told again does not ring again.
	d.wait(time.Second)
	d.is("a", status.Blocked, "permission", "Approve Bash: rm -rf build")
	c := b.card("claude:a")
	if s := b.told(); s != "PermissionRequest" || c.Status != "attention" || c.Note != "运行 rm -rf build" || c.AttentionSince == 0 {
		t.Fatalf("%s %+v", s, c)
	}
	since := c.AttentionSince
	for range 3 {
		d.wait(5 * time.Minute)
		if s, c := b.told(), b.card("claude:a"); s != "PermissionRequest" || c.AttentionSince != since || c.UpdatedAt != float64(d.now().UnixMilli()) {
			t.Fatalf("%s %+v", s, c)
		}
	}
	// Another one does.
	d.is("a", status.Blocked, "permission", "Approve Bash: make install")
	if s, c := b.told(), b.card("claude:a"); s != "PostToolUse PreToolUse PermissionRequest" || c.AttentionSince == since || c.Note != "运行 make install" {
		t.Fatalf("%s %+v", s, c)
	}
	d.wait(time.Second)
	d.is("a", status.Working, "", "")
	if s, c := b.told(), b.card("claude:a"); s != "PostToolUse PreToolUse" || c.Status != "running" || c.AttentionSince != 0 {
		t.Fatalf("%s %+v", s, c)
	}
	for kind, want := range map[string]string{"question": "PreToolUse", "plan": "Notification", "auth": "Notification", "other": "Notification"} {
		d.is("a", status.Blocked, kind, "Which one?")
		if s, c := b.told(), b.card("claude:a"); s != want || c.Status != "attention" || c.Note == "" {
			t.Errorf("%s: %s %+v", kind, s, c)
		}
		d.is("a", status.Working, "", "")
		b.told()
	}

	// It counts as done when it has rested for a moment, from when it began to.
	d.wait(20 * time.Second)
	rests := d.now()
	d.is("a", status.Done, "", "")
	if s := b.told(); s != "" || b.card("claude:a").Status != "running" {
		t.Error("too early:", s)
	}
	d.wait(settled)
	c = b.card("claude:a")
	if s := b.told(); s != "Stop" || c.Status != "done" || c.DoneAt != float64(rests.UnixMilli()) || c.TurnStartedAt != begun {
		t.Fatalf("%s %+v, rests since %d", s, c, rests.UnixMilli())
	}
	for range 90 {
		d.wait(time.Minute)
	}
	if s := b.told(); s != "" {
		t.Error("told again:", s)
	}
	d.is("a", status.Working, "", "")
	if s, c := b.told(), b.card("claude:a"); s != "UserPromptSubmit PreToolUse" || c.TurnStartedAt != float64(d.now().UnixMilli()) {
		t.Errorf("%s %+v", s, c)
	}
	d.wait(time.Second)
	d.is("a", status.Error, "", "")
	d.wait(settled)
	if s := b.told(); s != "StopFailure" {
		t.Error(s)
	}
	d.is("a", status.Working, "", "")
	d.view("a").Halted = true
	d.is("a", status.Idle, "", "")
	d.wait(settled)
	if s := b.told(); s != "UserPromptSubmit PreToolUse Interrupt" {
		t.Error(s)
	}
	d.views = nil
	if d.tick(); b.told() != "SessionEnd" {
		t.Error("not ended")
	}
	if d.wait(time.Minute); b.told() != "" || len(d.p.cards) != 0 {
		t.Error("still there")
	}
	// Times of one card go up, whatever happens.
	last := 0.0
	for _, x := range strings.Split(b.sent(), "\n") {
		var body struct{ Items []struct{ TS float64 } }
		json.Unmarshal([]byte(x), &body)
		for _, i := range body.Items {
			if i.TS <= last {
				t.Fatal("times do not go up:", x)
			}
			last = i.TS
		}
	}
}

func TestPushTeamCard(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelSummary)
	d.add("a", "codex", "", "lead it")
	d.add("h", "claude", "a", "a part")
	d.add("o", "opencode", "", "not told about")
	d.add("s", agent.Shell, "", "")
	d.is("a", status.Done, "", "")
	d.wait(settled)
	d.wait(time.Second)
	if c := b.card("codex:a"); c.Status != "running" || c.Action != "等帮手做完" || len(b.sessions) != 1 {
		t.Fatalf("%+v %+v", c, b.sessions)
	}
	b.told()
	d.view("h").Judge = "lead"
	d.is("h", status.Blocked, "permission", "Approve Bash: ls")
	if s := b.told(); s != "" {
		t.Error("the lead decides on this:", s)
	}
	d.view("h").Judge = "risk"
	d.tick()
	if s, c := b.told(), b.card("codex:a"); s != "PermissionRequest" || c.Note != "帮手：运行 ls" {
		t.Errorf("%s %+v", s, c)
	}
	d.is("h", status.Done, "", "")
	d.wait(settled)
	if c := b.card("codex:a"); c.Status != "done" {
		t.Errorf("%+v", c)
	}
	// Another agent takes over.
	b.told()
	v := *d.view("a")
	v.ID, v.Agent, v.Status = "n", "antigravity", term.Status{State: status.Working}
	d.view("a").Running = false
	d.views = append(d.views, v)
	d.tick()
	if b.card("codex:a").Status != "ended" || b.card("gemini:n").Status != "running" {
		t.Errorf("%+v", b.told())
	}
}

// What only Tengen knows: who works on it, the check, and whether it was applied.
func TestPushTeam(t *testing.T) {
	for _, level := range []string{levelState, levelSummary} {
		d := newDesk(t)
		b := newBoard(t, d.now)
		d.connect(b, level)
		d.add("a", "claude", "", "lead it")
		team := func() string {
			c := b.card("claude:a")
			raw, _ := encode(c.Tengen)
			return c.Status + " " + string(raw)
		}
		v := d.view("a")
		v.Team = []store.Member{{Agent: "codex"}}
		v.PlanState, v.Proposal = "pending", &store.Proposal{Parts: make([]store.Part, 2)}
		d.is("a", status.Blocked, "plan", "")
		if s := team(); s != `attention {"ask":2,"lead":true}` || b.card("claude:a").Note != "分工等你确认：2 个帮手" {
			t.Error(s, b.card("claude:a").Note)
		}
		v.PlanState, v.Proposal, v.Parts = "approved", nil, []store.Part{{}, {By: "1"}, {}}
		d.is("a", status.Working, "", "")
		d.add("h", "codex", "a", "a part")
		d.view("h").Name = "secret-name"
		d.tick()
		name := map[bool]string{true: `"name":"secret-name",`}[level == levelSummary]
		if s := team(); !strings.Contains(s, `"helpers":[{"agent":"codex",`+name+`"since":`) || !strings.Contains(s, `"state":"working"}]`) || !strings.Contains(s, `"total":2`) || !strings.HasPrefix(s, "running") {
			t.Error(s)
		}
		b.told()
		d.is("h", status.Done, "", "")
		d.wait(time.Second)
		if s := b.told(); s != "TeamUpdate" || !strings.Contains(team(), `"state":"done"`) {
			t.Error("when a helper is done:", s, team())
		}
		if d.wait(time.Second); b.told() != "" {
			t.Error("told twice")
		}
		d.is("a", status.Done, "", "")
		d.wait(settled)
		b.told()
		d.hub.store.Update(func(x *store.Data) error {
			x.Workspaces[len(x.Workspaces)-2].Check = &store.Check{OK: true}
			return nil
		})
		d.tick()
		done := b.card("claude:a").DoneAt
		if s := b.told(); s != "TeamUpdate" || !strings.HasPrefix(team(), "done") || !strings.Contains(team(), `"check":"passed"`) || strings.Contains(team(), "applied") {
			t.Error("after the check:", s, team())
		}
		d.hub.store.Update(func(x *store.Data) error { x.Workspaces[len(x.Workspaces)-2].Accepted = true; return nil })
		d.tick()
		if s := b.told(); s != "TeamUpdate" || !strings.Contains(team(), `"applied":true`) || b.card("claude:a").DoneAt != done {
			t.Error("applied:", s, team())
		}
	}
}

func TestPushLeavesOldOnesAlone(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.add("a", "claude", "", "from before")
	d.view("a").Running, d.view("a").Status, d.view("a").Answer = false, term.Status{State: status.Idle}, "done"
	d.add("m", "claude", "", "in the main folder")
	d.connect(b, levelSummary)
	for range 5 {
		d.wait(time.Minute)
	}
	if len(b.sessions) != 1 || b.card("claude:m").Status != "running" {
		t.Errorf("%+v", b.sessions)
	}
	d.hub.store.Update(func(x *store.Data) error { x.Workspaces[1].Archived = true; return nil })
	if d.tick(); b.card("claude:m").Status != "ended" {
		t.Error("an archived one is still there")
	}
}

func TestPushOutOfReach(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelSummary)
	d.tick()
	d.add("a", "claude", "", "one")
	d.add("b", "claude", "", "two")
	d.tick()
	b.told()
	b.fail(502)
	tries := len(b.paths)
	begun := d.now()
	for range 600 { // things happen all the time
		d.view("b").Status.Kind = "permission"
		d.view("b").Status.State = map[bool]status.State{true: status.Working, false: status.Blocked}[d.view("b").Status.State == status.Blocked]
		d.wait(time.Second)
	}
	if n := len(b.paths) - tries; n > 9 { // after 5, 10, 20, 40, 80, 160 and then every 300 seconds
		t.Error(n, "tries in ten minutes")
	}
	v := d.p.view()
	if v.Error == nil || v.Error.Code != "status" || v.FailedAt.IsZero() || !v.RetryAt.After(d.now()) || v.OkAt.After(begun) {
		t.Errorf("%+v", v)
	}
	// What began and ended meanwhile, one that asks, and one that is gone.
	d.add("c", "claude", "", "three")
	d.pass(time.Second)
	started := d.now()
	d.tick()
	d.pass(time.Minute)
	ended := d.now()
	d.is("c", status.Done, "", "")
	d.wait(settled)
	d.is("b", status.Blocked, "question", "Which?")
	d.views = slices.DeleteFunc(d.views, func(v TerminalView) bool { return v.ID == "a" })
	d.tick()
	b.fail(0)
	d.wait(longestWait)
	c := b.card("claude:c")
	if c.Status != "done" || c.DoneAt != float64(ended.UnixMilli()) || c.TurnStartedAt > float64(started.UnixMilli()) || c.TurnStartedAt < float64(started.Add(-5*time.Second).UnixMilli()) {
		t.Errorf("%+v", c)
	}
	if b.card("claude:a").Status != "ended" || b.card("claude:b").Status != "attention" {
		t.Errorf("%+v %+v", b.card("claude:a"), b.card("claude:b"))
	}
	if n := len(strings.Fields(b.told())); n > 6 {
		t.Error("kept for later:", n, "events")
	}
	if v := d.p.view(); v.Error != nil || !v.OkAt.Equal(d.now()) || !v.RetryAt.IsZero() {
		t.Errorf("%+v", v)
	}
}

func TestPushHeartbeat(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelSummary)
	d.tick()
	n := len(b.paths)
	for range 600 {
		d.wait(time.Second)
	}
	if n = len(b.paths) - n; n != 10 || !b.devices["desk"] {
		t.Error(n, "requests in ten quiet minutes")
	}
}

func TestPushOtherSettings(t *testing.T) {
	d := newDesk(t)
	b, other := newBoard(t, d.now), newBoard(t, d.now)
	d.usage = map[string]agent.Usage{"claude": plan(12, 40, d.now().Add(time.Hour))}
	d.hub.refreshUsage(agent.Watched)
	d.connect(b, levelSummary)
	d.add("a", "claude", "", "one")
	d.add("z", "claude", "", "two")
	d.tick()
	d.pass(time.Second)
	d.is("z", status.Done, "", "")
	d.wait(settled)
	d.is("a", status.Blocked, "permission", "Approve Bash: ls")
	begun, since, done := b.card("claude:a").TurnStartedAt, b.card("claude:a").AttentionSince, b.card("claude:z").DoneAt
	b.told()
	b.limits = map[string]*boardPlan{}

	// Another name for this computer: all is current, and nothing rings.
	d.pass(time.Second)
	if err := d.p.edit(PushEdit{On: true, Server: b.URL, Device: "laptop", Level: levelSummary}); err != nil {
		t.Fatal(err)
	}
	d.tick()
	if c := b.card("claude:a"); b.told() != "PermissionRequest" || c.AttentionSince != since || c.TurnStartedAt != begun || b.limits["claude"] == nil || !b.devices["laptop"] {
		t.Errorf("%+v %v", c, b.devices)
	}

	// Another address gets all, and the one before hears that this is over.
	d.pass(time.Second)
	d.connect(other, levelSummary)
	quiet := func(b *board, want string) {
		t.Helper()
		for end := time.Now().Add(5 * time.Second); b.card("claude:a").Status != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("%+v, want %s", b.card("claude:a"), want)
			}
		}
	}
	quiet(b, "ended")
	d.tick()
	if a, z := other.card("claude:a"), other.card("claude:z"); a.Status != "attention" || a.TurnStartedAt != begun || z.Status != "done" || z.DoneAt != done || other.limits["claude"] == nil {
		t.Errorf("%+v %+v", a, z)
	}

	// Off and on again.
	other.told()
	d.pass(time.Second)
	d.p.edit(PushEdit{Server: other.URL, Level: levelSummary})
	quiet(other, "ended")
	n := len(other.paths)
	d.wait(10 * time.Minute)
	if len(other.paths) != n {
		t.Error("sends although it is off")
	}
	if err := d.p.edit(PushEdit{On: true, Server: other.URL, Level: levelSummary}); err != nil {
		t.Fatal("the token is lost:", err)
	}
	d.tick()
	if s, a := other.told(), other.card("claude:a"); s != "SessionEnd UserPromptSubmit PermissionRequest" || a.Status != "attention" || other.card("claude:z").DoneAt != done {
		t.Errorf("%s %+v", s, a)
	}
}

// Off and on again at once: what was meant for the end must not come late.
func TestPushOffAndOn(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelState)
	d.add("a", "claude", "", "one")
	d.tick()
	d.p.sending.Lock() // something is being sent
	d.p.edit(PushEdit{Server: b.URL})
	d.p.edit(PushEdit{On: true, Server: b.URL})
	d.p.sending.Unlock()
	d.wait(time.Second)
	d.p.farewell(context.Background(), d.p.conf, []card{{id: "a", seen: seen{source: "claude"}}}, "SessionEnd")
	if c := b.card("claude:a"); c.Status != "running" {
		t.Errorf("%+v", c)
	}
}

func TestPushSaysGoodbye(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelState)
	d.add("a", "claude", "", "one")
	d.tick()
	d.p.leave()
	if s := b.told(); s != "UserPromptSubmit PreToolUse Interrupt" {
		t.Error(s)
	}
	if d.wait(time.Hour); b.told() != "" {
		t.Error("goes on after the end")
	}

	// Somebody who does not answer keeps nobody waiting.
	d = newDesk(t)
	b = newBoard(t, d.now)
	d.connect(b, levelState)
	d.add("a", "claude", "", "one")
	d.tick()
	b.mu.Lock()
	begun := time.Now()
	d.p.leave()
	took := time.Since(begun)
	b.mu.Unlock()
	if took > leaveTime+time.Second {
		t.Error("took", took)
	}
}

// ---- what is told ----

func TestPushLevels(t *testing.T) {
	long := strings.Repeat("长", 300)
	for _, c := range []struct {
		level     string
		must, not []string
	}{
		{levelState, []string{"shop-api"}, []string{"prompt", "reply", "model\":\"claude", "messages", "secret", "长", "rm -rf", "config.yml", "Which", "blue", `"action":"运行`, `"action":"修改`}},
		{levelSummary, []string{"shop-api", `"prompt":"please secret-ask`, `"reply":"secret-answer`, "运行 rm -rf secret-dir", "向你提问：Which secret-colour?（red / blue）", "修改文件", `"model":"claude-x"`},
			[]string{"messages", "secret-command", "config.yml", "secret-path", "secret-remark", strings.Repeat("长", 141)}},
		{levelFull, []string{"shop-api", `"messages":[{"role":"user"`, "secret-remark", "secret-command", "修改 config.yml", strings.Repeat("长", 250)}, []string{"secret-path"}},
	} {
		d := newDesk(t)
		b := newBoard(t, d.now)
		d.connect(b, c.level)
		d.tick()
		d.add("a", "claude", "", "x")
		d.says("a", `{"type":"user","timestamp":"NOW","message":{"content":"please secret-ask `+long+`"}}`,
			`{"type":"assistant","timestamp":"NOW","message":{"id":"m1","model":"claude-x","content":[{"type":"text","text":"secret-remark"},{"type":"tool_use","id":"t1","name":"Bash","input":{"command":"secret-command"}}]}}`,
			`{"type":"user","timestamp":"NOW","message":{"content":[{"type":"tool_result","tool_use_id":"t1"}]}}`,
			`{"type":"assistant","timestamp":"NOW","message":{"id":"m2","model":"claude-x","content":[{"type":"tool_use","id":"t2","name":"Edit","input":{"file_path":"/very/secret-path/config.yml"}}],"usage":{"input_tokens":5,"output_tokens":6}}}`)
		d.tick()
		d.wait(time.Second)
		d.is("a", status.Blocked, "permission", "Approve Bash: rm -rf secret-dir")
		d.wait(time.Second)
		d.is("a", status.Working, "", "")
		d.view("a").Menu = &term.Prompt{Text: "Which secret-colour?", Options: []term.Option{{Label: "red"}, {Label: "blue"}, {Label: "Type something", Write: true}}}
		d.is("a", status.Blocked, "question", "")
		d.view("a").Menu = nil
		d.wait(time.Second)
		d.is("a", status.Working, "", "")
		d.says("a", `{"type":"assistant","timestamp":"NOW","message":{"id":"m3","model":"claude-x","content":[{"type":"text","text":"secret-answer `+long+`"}]}}`)
		d.is("a", status.Done, "", "")
		d.wait(settled)
		if s := b.told(); s != "UserPromptSubmit PreToolUse PermissionRequest PostToolUse PreToolUse PreToolUse PostToolUse PreToolUse Stop" {
			t.Errorf("%s: %s", c.level, s)
		}
		var events []string
		allowed := map[string][]string{levelState: {"kind", "ts", "source", "event", "session_id", "cwd", "action", "tool", "message", "notification_type", "tengen"}}
		allowed[levelSummary] = append(slices.Clone(allowed[levelState]), "model", "prompt", "reply")
		allowed[levelFull] = append(slices.Clone(allowed[levelSummary]), "messages")
		for _, raw := range strings.Split(b.sent(), "\n") {
			var body struct {
				Items []map[string]any
			}
			json.Unmarshal([]byte(raw), &body)
			for _, x := range body.Items {
				for k := range x {
					if !slices.Contains(allowed[c.level], k) {
						t.Errorf("%s: tells %s", c.level, k)
					}
				}
				text, _ := encode(x)
				events = append(events, string(text))
				if r := str(x["reply"]); len([]rune(r)) > 140 || len([]rune(str(x["prompt"]))) > 100 {
					t.Errorf("%s: too long: %v", c.level, x)
				}
			}
		}
		all := strings.Join(events, "\n")
		for _, s := range c.must {
			if !strings.Contains(all, s) {
				t.Errorf("%s: does not tell %q in %s", c.level, s, all)
			}
		}
		for _, s := range append(c.not, d.home, "very/", pushToken) {
			if strings.Contains(all, s) {
				t.Errorf("%s: tells %q in %s", c.level, s, all)
			}
		}
		if u := b.usage["claude"]; c.level == levelState && u != nil {
			t.Error("counted too early") // the numbers come with the next minute
		}
		d.wait(time.Minute)
		if u, _ := json.Marshal(b.usage["claude"]); !strings.Contains(string(u), `"today":{"cacheRead":0,"input":5,"msgs":1,"output":6,"tokens":11}`) || !strings.Contains(string(u), `"model":"claude-x"`) {
			t.Errorf("%s: %s", c.level, u)
		}
	}
}

func TestPushFitsIntoRequests(t *testing.T) {
	big := cardEvent{Event: evWork}
	for range keptMessages {
		big.Messages = append(big.Messages, cardMessage{Role: "user", Text: strings.Repeat("长", longMessage)})
	}
	var items []item
	for range 7 {
		items = append(items, item{body: big})
	}
	huge := big
	huge.Messages = slices.Repeat(big.Messages, 3)
	n := 0
	for _, list := range pack(append(items, item{body: huge})) {
		b := batch{Device: "x"}
		for _, x := range list {
			b.Items = append(b.Items, x.body)
			n++
		}
		if raw, _ := encode(b); len(raw) > maxBatch+1000 {
			t.Error(len(raw), "bytes")
		}
	}
	if n != 8 {
		t.Error(n, "arrive")
	}
}

func TestPushRefused(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.connect(b, levelFull)
	d.add("a", "claude", "", "x")
	d.says("a", `{"type":"user","timestamp":"NOW","message":{"content":"secret-ask"}}`)
	b.fail(413)
	d.tick()
	if n := len(b.bodies); n != 2 || !strings.Contains(b.bodies[0], "messages") || strings.Contains(b.bodies[1], "messages") {
		t.Error(n, "tries")
	}
	if v := d.p.view(); v.Error == nil || v.Error.Code != "size" {
		t.Errorf("%+v", v)
	}
}

// ---- counting ----

func TestSummarize(t *testing.T) {
	now := time.Date(2026, 12, 24, 15, 40, 0, 0, time.Local)
	at := func(day, hour, minute, in, cached, out int, model string) oneRequest {
		return oneRequest{time.Date(2026, 12, day, hour, minute, 0, 0, time.Local), in, cached, out, model}
	}
	s := summarize(requests(at(24, 15, 5, 10, 1000, 1, "a"), at(24, 9, 59, 20, 0, 2, "b"), at(24, 11, 0, 5, 0, 5, "a"), at(23, 23, 30, 100, 0, 0, "c"), at(17, 15, 0, 7000, 0, 0, "old")), now)
	if w := s.Windows; w.H5 != (usedWindow{21, 15, 6, 1000, 2}) || w.Today != (usedWindow{43, 35, 8, 1000, 3}) || w.D7.Tokens != 143 || w.D7.Msgs != 4 {
		t.Errorf("%+v", w)
	}
	// 23:30 begins a window, 9:59 the next one at 9:00, 15:05 another one.
	if b := s.Block; b == nil || b.Start != time.Date(2026, 12, 24, 15, 0, 0, 0, time.Local).UnixMilli() || b.End-b.Start != 5*3600e3 || b.Tokens != 11 || b.Msgs != 1 {
		t.Errorf("%+v", b)
	}
	if len(s.Hourly) != 24 || s.Hourly[23].Tokens != 11 || s.Hourly[19].Tokens != 10 || s.Hourly[17].Tokens != 22 || s.Hourly[7].Tokens != 100 {
		t.Errorf("%+v", s.Hourly)
	}
	if len(s.Daily) != 7 || s.Daily[6].Tokens != 43 || s.Daily[5].Tokens != 100 || s.Daily[0].T != time.Date(2026, 12, 18, 0, 0, 0, 0, time.Local).UnixMilli() {
		t.Errorf("%+v", s.Daily)
	}
	if len(s.Models) != 2 || s.Models[0] != (usedModel{"b", 22, 1}) || s.Models[1] != (usedModel{"a", 21, 2}) || *s.LastActivity != time.Date(2026, 12, 24, 15, 5, 0, 0, time.Local).UnixMilli() {
		t.Errorf("%+v", s.Models)
	}
	raw, _ := json.Marshal(summarize(nil, now))
	for _, part := range []string{`"lastActivity":null`, `"block":null`, `"models":[]`} {
		if !strings.Contains(string(raw), part) {
			t.Error(string(raw))
		}
	}
}

// ---- the network ----

func TestPushGoesDirectly(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	var asked atomic.Int32
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { asked.Add(1); w.WriteHeader(502) }))
	defer proxy.Close()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy"} {
		t.Setenv(name, proxy.URL)
	}
	t.Setenv("NO_PROXY", "")
	before := os.Environ()
	// Go never uses a proxy for this computer, so the address has to look like
	// another one. Where the connection goes tells whether there is a proxy.
	var dialed []string
	way := d.p.client.Transport.(*http.Transport)
	way.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		dialed = append(dialed, addr)
		if addr == strings.TrimPrefix(proxy.URL, "http://") {
			return net.Dial(network, addr)
		}
		return net.Dial(network, strings.TrimPrefix(b.URL, "http://"))
	}
	c := pushConf{Server: "http://dashboard.example:8787", Token: pushToken}
	if bad := d.p.post(context.Background(), c, "/api/batch", batch{Items: []any{}}); bad != nil || !slices.Equal(dialed, []string{"dashboard.example:8787"}) || asked.Load() != 0 {
		t.Errorf("%v %q, %d at the proxy", bad, dialed, asked.Load())
	}
	// With a proxy this test would notice.
	at, _ := url.Parse(proxy.URL)
	way.Proxy = http.ProxyURL(at)
	way.CloseIdleConnections()
	if d.p.post(context.Background(), c, "/api/batch", batch{Items: []any{}}) == nil || asked.Load() != 1 {
		t.Error("this test proves nothing")
	}
	if !slices.Equal(before, os.Environ()) {
		t.Error("the environment was changed")
	}
	if d.p.client == http.DefaultClient || d.p.client.Transport == http.DefaultTransport || newPush(d.home, d.hub).client.Transport.(*http.Transport).Proxy != nil {
		t.Error("shares its way with others, or has a proxy")
	}
}

func TestPushFailures(t *testing.T) {
	d := newDesk(t)
	other := newBoard(t, d.now)
	var answer atomic.Value
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		answer.Load().(func(http.ResponseWriter, *http.Request))(w, r)
	}))
	defer srv.Close()
	safe := httptest.NewTLSServer(other)
	defer safe.Close()
	gone := httptest.NewServer(other)
	gone.Close()
	code := func(n int) func(http.ResponseWriter, *http.Request) {
		return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(n) }
	}
	d.p.client.Timeout = 300 * time.Millisecond
	for _, c := range []struct {
		want, server string
		answer       func(http.ResponseWriter, *http.Request)
	}{
		{"token", srv.URL, code(401)}, {"path", srv.URL, code(404)}, {"status", srv.URL, code(500)},
		{"redirect", srv.URL, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, other.URL+r.URL.Path, 307) }},
		{"other", srv.URL, func(w http.ResponseWriter, _ *http.Request) { io.WriteString(w, "<html>a router "+pushToken) }},
		{"timeout", srv.URL, func(_ http.ResponseWriter, r *http.Request) {
			io.Copy(io.Discard, r.Body)
			time.Sleep(600 * time.Millisecond)
		}},
		{"tls", safe.URL, nil}, {"refused", gone.URL, nil},
	} {
		if c.answer != nil {
			answer.Store(c.answer)
		}
		got, err := d.p.try(context.Background(), PushEdit{Server: c.server, Token: pushToken})
		if err != nil || got.OK || got.Error == nil || got.Error.Code != c.want {
			t.Errorf("%s: %+v %+v %v", c.want, got, got.Error, err)
		} else if strings.Contains(got.Error.Error(), pushToken) || strings.Contains(got.Error.Error(), "http://") {
			t.Error("tells too much:", got.Error)
		}
	}
	if len(other.paths) != 0 {
		t.Error("followed to another address")
	}
}

func TestPushSettings(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	d.hub.push.Store(d.p)
	var v PushView
	if d.must("GET", "/api/push", nil, &v); v.On || v.HasToken || v.Level != levelSummary || v.Device == "" {
		t.Errorf("%+v", v)
	}
	for _, in := range []map[string]any{
		{"on": true, "server": b.URL}, {"on": true, "server": "ftp://x", "token": pushToken}, {"on": true, "server": "", "token": pushToken}, {"on": true, "server": "dashboard", "token": pushToken},
		{"on": true, "server": "http://me:" + pushToken + "@x", "token": "t"}, {"on": true, "server": "http://x/?token=" + pushToken, "token": "t"},
		{"on": true, "server": b.URL, "token": pushToken, "level": "all"}, {"on": true, "server": b.URL, "token": pushToken + "\nX: y"},
	} {
		if err := d.call("PUT", "/api/push", in, nil); err == nil || strings.Contains(err.Error(), pushToken) {
			t.Errorf("%v: %v", in, err)
		}
	}
	// Plain http to another computer is the choice of the user.
	d.must("PUT", "/api/push", map[string]any{"on": true, "server": "http://10.1.2.3:8787/board/", "token": pushToken, "device": " my  desk ", "level": "full"}, &v)
	if !v.On || !v.HasToken || v.Server != "http://10.1.2.3:8787/board" || v.Device != "my desk" || v.Level != "full" {
		t.Errorf("%+v", v)
	}
	var kept pushConf
	json.Unmarshal([]byte(read(t, d.home, "push.json")), &kept)
	if kept.Token != pushToken || !kept.On {
		t.Errorf("%+v", kept)
	}
	if again := newPush(d.home, d.hub); again.conf != kept || again.conf.Server != v.Server {
		t.Errorf("%+v", again.conf)
	}
	d.must("PUT", "/api/push", map[string]any{"on": true, "server": b.URL, "token": "", "device": "", "level": "state"}, &v)
	var try PushTest
	if d.must("POST", "/api/push/test", map[string]any{"server": b.URL}, &try); !try.OK {
		t.Errorf("%+v", try)
	}
	if d.must("POST", "/api/push/test", map[string]any{"server": b.URL, "token": "wrong"}, &try); try.OK || try.Error == nil || try.Error.Code != "token" {
		t.Errorf("%+v", try)
	}
	b.fail(500)
	d.wait(time.Hour)
	for _, path := range []string{"/api/push", "/api/state"} {
		var raw json.RawMessage
		if d.must("GET", path, nil, &raw); strings.Contains(string(raw), pushToken) {
			t.Error(path, "tells the token")
		}
		if path == "/api/push" && !strings.Contains(string(raw), `"error":{"code":"status","detail":"500"}`) {
			t.Error(string(raw))
		}
	}
	if _, raw := d.feed("reader", "/feed/v1/state", nil); strings.Contains(raw, "push") {
		t.Error(raw)
	}
	d.must("PUT", "/api/push", map[string]any{"on": false, "server": b.URL}, &v)
	if v.On || !v.HasToken {
		t.Errorf("%+v", v)
	}
	if err := d.call("GET", "/api/push/test", nil, nil); err == nil {
		t.Error("a test needs a POST")
	}
}

// With the collector of the dashboard on the same computer, each says what only
// it knows, and nothing is told twice.
func TestPushBesideCollector(t *testing.T) {
	d := newDesk(t)
	b := newBoard(t, d.now)
	soon := d.now().Add(time.Hour)
	d.usage = map[string]agent.Usage{"claude": plan(12, 40, soon), "codex": plan(33, 44, soon), "antigravity": plan(5, 6, soon)}
	d.hub.push.Store(d.p)
	mark := filepath.Join(d.home, "dashboard.json")
	if exists(d.home, "dashboard.json") {
		t.Error("marked though it is off")
	}
	yes := true
	if err := d.p.edit(PushEdit{On: true, Server: b.URL, Token: pushToken, Level: levelState, Collector: &yes}); err != nil {
		t.Fatal(err)
	}
	if raw := read(t, d.home, "dashboard.json"); !strings.Contains(raw, b.URL) || strings.Contains(raw, pushToken) {
		t.Error(raw)
	}
	d.hub.keepUsageFresh()
	if d.mu.Lock(); fmt.Sprint(d.reads) != "[codex]" {
		t.Error("read", d.reads)
	}
	d.mu.Unlock()
	d.hub.refreshUsage(agent.Watched) // the page is open, so the others are known as well
	d.add("a", "claude", "", "one")
	d.says("a", `{"type":"user","timestamp":"NOW","message":{"content":"x"}}`, `{"type":"assistant","timestamp":"NOW","message":{"id":"m","content":[{"type":"text","text":"y"}],"usage":{"input_tokens":100,"output_tokens":7}}}`)
	d.tick()
	d.wait(2 * time.Minute)
	if c := b.card("claude:a"); c.Status != "running" {
		t.Errorf("the conversation is not told: %+v", c)
	}
	b.mu.Lock()
	for _, id := range []string{"claude", "gemini"} {
		if _, ok := b.limits[id]; ok {
			t.Error("told the plan of", id)
		}
	}
	if _, ok := b.limits["codex"]; !ok {
		t.Error("nothing about Codex")
	}
	b.mu.Unlock()
	if v := d.p.view(); !v.Collector || len(v.Plans) != 1 || v.Plans[0].Agent != "codex" {
		t.Errorf("%+v", v)
	}
	if again := newPush(d.home, d.hub); !again.conf.Collector {
		t.Error("not kept")
	}
	d.p.edit(PushEdit{Server: b.URL}) // off, and nothing said about the collector
	if _, err := os.Stat(mark); err == nil || !d.p.conf.Collector {
		t.Error("still marked, or forgotten")
	}
	d.p.edit(PushEdit{On: true, Server: b.URL})
	if d.p.leave(); exists(d.home, "dashboard.json") {
		t.Error("marked after the end")
	}

	// Where it was set up, that is the default.
	defer func() { collectorConf = "" }()
	collectorConf = filepath.Join(d.home, "config.json")
	os.Remove(d.p.file)
	if !newPush(d.home, d.hub).conf.Collector {
		t.Error("the collector was not found")
	}
}

// TestRealDashboard runs against the server.mjs of the user's own repository,
// which is not a part of this one:
//
//	TENGEN_DASHBOARD=/path/to/ai-dashboard/server/server.mjs go test -run TestRealDashboard ./internal/server
func TestRealDashboard(t *testing.T) {
	script := os.Getenv("TENGEN_DASHBOARD")
	if script == "" {
		t.Skip("TENGEN_DASHBOARD is not set")
	}
	const viewer = "view-secret"
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := l.Addr().(*net.TCPAddr).Port
	l.Close()
	data := filepath.Join(t.TempDir(), "state.json")
	base := fmt.Sprintf("http://127.0.0.1:%d", port)
	start := func() func() {
		cmd := exec.Command("node", script)
		cmd.Env = append(os.Environ(), fmt.Sprint("PORT=", port), "HOST=127.0.0.1", "INGEST_TOKEN="+pushToken, "VIEW_TOKEN="+viewer, "DATA_FILE="+data)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		for range 100 {
			if resp, err := http.Get(base + "/api/health"); err == nil {
				resp.Body.Close()
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
		return func() { cmd.Process.Kill(); cmd.Wait() }
	}
	stop := start()
	defer func() { stop() }()
	type session struct {
		Status, Project, Note, Prompt, Reply, Action, LastEvent string
		AttentionSince, DoneAt, TurnStartedAt, UpdatedAt        int64
	}
	var s struct {
		Sessions map[string]session
		Limits   map[string]struct {
			Rates map[string]struct {
				Used   float64 `json:"used_percentage"`
				Resets int64   `json:"resets_at"`
				Label  string
			} `json:"rate_limits"`
			Error *struct {
				Code, Hint string
				LastOkAt   int64
			}
		}
		Usage   map[string]usedSummary
		Devices map[string]int64
	}
	look := func() {
		t.Helper()
		req, _ := http.NewRequest("GET", base+"/api/state", nil)
		req.Header.Set("Authorization", "Bearer "+viewer)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		s.Sessions, s.Limits, s.Usage = nil, nil, nil
		if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
			t.Fatal(err)
		}
	}

	for _, behind := range []time.Duration{0, 20 * time.Minute, -20 * time.Minute} { // the clock of this computer
		device := fmt.Sprint("desk ", behind)
		d := newDesk(t)
		d.at = d.at.Add(-behind)
		resets := time.Now().Add(time.Hour).Truncate(time.Second)
		d.usage = map[string]agent.Usage{"claude": plan(12.5, 40, resets), "codex": plan(33, 44, resets), "antigravity": {SignedIn: true, Windows: []agent.Window{{Name: "Gemini Models", Minutes: 300, Used: 25, Resets: resets}, {Name: "Gemini Models", Minutes: 10080, Used: 5}}}}
		d.hub.refreshUsage(agent.Watched)
		if err := d.p.edit(PushEdit{On: true, Server: base, Token: pushToken, Device: device, Level: levelFull}); err != nil {
			t.Fatal(err)
		}
		id := func(s string) string { return fmt.Sprintf("%s%d", s, int(behind.Minutes())+100) }
		a, c, g := id("a"), id("c"), id("g")
		d.add(a, "claude", "", "x")
		d.add(c, "codex", "", "y")
		d.add(g, "antigravity", "", "z")
		d.says(a, `{"type":"user","timestamp":"NOW","message":{"content":"fix it"}}`,
			`{"type":"assistant","timestamp":"NOW","message":{"id":"m","model":"claude-x","content":[{"type":"text","text":"fixed"}],"usage":{"input_tokens":100,"cache_creation_input_tokens":20,"cache_read_input_tokens":3000,"output_tokens":7}}}`)
		write := func(path string, lines ...string) {
			os.MkdirAll(filepath.Dir(path), 0o755)
			os.WriteFile(path, []byte(strings.ReplaceAll(strings.Join(lines, "\n")+"\n", "NOW", d.now().UTC().Format("2006-01-02T15:04:05.000Z07:00"))), 0o600)
			os.Chtimes(path, d.now(), d.now()) // a real one goes by the same clock
		}
		write(filepath.Join(os.Getenv("CODEX_HOME"), "sessions", "rollout-1.jsonl"),
			`{"type":"session_meta","payload":{"id":"s-`+c+`","timestamp":"NOW","cwd":"/x"}}`,
			`{"type":"event_msg","timestamp":"NOW","payload":{"type":"user_message","message":"do y"}}`,
			`{"type":"event_msg","timestamp":"NOW","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":500,"cached_input_tokens":400,"output_tokens":30}}}}`)
		uuid := "0123abcd-" + g[1:]
		d.view(g).SessionID = uuid
		d.hub.store.Update(func(x *store.Data) error {
			store.Find(x.Terminals, func(t *store.Terminal) bool { return t.ID == g }).SessionID = uuid
			return nil
		})
		write(filepath.Join(os.Getenv("GEMINI_CLI_HOME"), ".gemini", "antigravity-cli", "brain", uuid, ".system_generated", "logs", "transcript.jsonl"),
			`{"source":"USER_EXPLICIT","type":"USER_INPUT","created_at":"NOW","content":"do z"}`)
		var u AgyUsage
		json.Unmarshal([]byte(`{"total_output_tokens":9,"current_usage":{"input_tokens":50,"cache_read_input_tokens":60,"output_tokens":9}}`), &u)
		d.hub.tokens.report(g, u, d.now())
		d.tick()
		look()
		if v := d.p.view(); v.Error != nil {
			t.Fatalf("%+v", v.Error)
		}
		for key, used := range map[string][2]float64{"claude": {12.5, 40}, "codex": {33, 44}, "gemini": {25, 5}} {
			if l := s.Limits[key]; l.Rates["five_hour"].Used != used[0] || l.Rates["seven_day"].Used != used[1] || l.Rates["five_hour"].Resets != resets.Unix() {
				t.Errorf("behind %v: %s: %+v", behind, key, l)
			}
		}
		// A dashboard with a trend of the quotas has them there as well.
		if req, _ := http.NewRequest("GET", base+"/api/quota-trend?tz=UTC", nil); req != nil {
			req.Header.Set("Authorization", "Bearer "+viewer)
			if resp, err := http.DefaultClient.Do(req); err != nil {
				t.Error(err)
			} else {
				var trend struct {
					Days []map[string]json.RawMessage `json:"days"`
				}
				err := json.NewDecoder(resp.Body).Decode(&trend)
				resp.Body.Close()
				if resp.StatusCode != 404 { // an older one
					for _, key := range []string{"claude", "codex", "gemini"} {
						if !slices.ContainsFunc(trend.Days, func(d map[string]json.RawMessage) bool {
							var x struct {
								Short *int `json:"five_hour"`
								Long  *int `json:"seven_day"`
							}
							return json.Unmarshal(d[key], &x) == nil && x.Short != nil && *x.Short > 0 && x.Long != nil && *x.Long > 0
						}) {
							t.Errorf("behind %v: no trend for %s: %d %v", behind, key, resp.StatusCode, err)
						}
					}
				}
			}
		}
		for key, prompt := range map[string]string{"claude:" + a: "fix it", "codex:" + c: "do y", "gemini:" + g: "do z"} {
			if x := s.Sessions[key]; x.Status != "running" || x.Project != "shop-api" || x.Prompt != prompt {
				t.Errorf("behind %v: %s: %+v", behind, key, x)
			}
		}
		for key, want := range map[string]usedWindow{"claude": {127, 120, 7, 3000, 1}, "codex": {130, 100, 30, 400, 1}, "gemini": {59, 50, 9, 60, 1}} {
			if x := s.Usage[key]; x.Windows.H5 != want {
				t.Errorf("behind %v: %s: %+v", behind, key, x.Windows)
			}
		}

		// A question that is told again, a failure, and a time without connection.
		d.p.now = func() time.Time { return time.Now().Add(-behind) } // from here on in real time
		d.is(a, status.Blocked, "permission", "Approve Bash: rm -rf build")
		look()
		first := s.Sessions["claude:"+a]
		if first.Status != "attention" || first.Note != "等待你批准：运行 rm -rf build" || first.AttentionSince == 0 {
			t.Errorf("%+v", first)
		}
		time.Sleep(30 * time.Millisecond)
		d.p.told[a].at = d.p.told[a].at.Add(-askAgain)
		d.tick()
		look()
		if x := s.Sessions["claude:"+a]; x.Status != "attention" || x.AttentionSince != first.AttentionSince || x.UpdatedAt <= first.UpdatedAt {
			t.Errorf("told again: %+v, before %+v", x, first)
		}
		read := d.now()
		d.pass(11 * time.Minute)
		d.failed = errors.New("429")
		d.hub.refreshUsage(agent.Watched)
		d.tick()
		look()
		if e := s.Limits["claude"].Error; e == nil || e.Code != "rate_limited" || max(e.LastOkAt-read.Add(behind).UnixMilli(), read.Add(behind).UnixMilli()-e.LastOkAt) > 2000 {
			t.Errorf("behind %v: %+v, want about %d", behind, e, read.Add(behind).UnixMilli())
		}
		if behind != 0 {
			continue
		}
		time.Sleep(1200 * time.Millisecond) // it writes its state after a second
		stop()
		d.is(a, status.Working, "", "")
		if v := d.p.view(); v.Error == nil || v.Error.Code != "refused" {
			t.Errorf("%+v", v)
		}
		settledWas := settled
		settled = 10 * time.Millisecond
		d.is(a, status.Done, "", "")
		time.Sleep(20 * time.Millisecond)
		d.is(c, status.Blocked, "question", "Which?")
		settled = settledWas
		ended := d.p.cards[a].at
		stop = start()
		d.p.retryAt = time.Time{}
		d.tick()
		look()
		x, y := s.Sessions["claude:"+a], s.Sessions["codex:"+c]
		if x.Status != "done" || x.Reply != "fixed" || max(x.DoneAt-ended.UnixMilli(), ended.UnixMilli()-x.DoneAt) > 500 || y.Status != "attention" || y.Note != "向你提问：Which?" {
			t.Errorf("after the break: %+v %+v, ended %d", x, y, ended.UnixMilli())
		}
		for range 5 {
			time.Sleep(10 * time.Millisecond)
			d.tick()
		}
		done := x.DoneAt
		if look(); s.Sessions["claude:"+a].DoneAt != done {
			t.Error("done once more")
		}
	}
	if len(s.Devices) != 3 {
		t.Error(s.Devices)
	}
}

type oneRequest struct {
	at              time.Time
	in, cached, out int
	model           string
}

func requests(list ...oneRequest) (out []result.Request) {
	for _, x := range list {
		out = append(out, result.Request{Used: result.Used{At: x.at, Tokens: result.Tokens{In: x.in, Cached: x.cached, Out: x.out}}, Model: x.model})
	}
	return
}
