package server

import (
	"cmp"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/store"
)

// Each conversation of the user is a card on the dashboard. Helpers have none:
// what they need is asked on the card of their lead. follow keeps what each
// card should show, and dueEvents finds out what the dashboard has to be told so
// that it shows the same. So nothing has to be queued while it is out of reach.

const (
	againEvery  = time.Minute // while it works
	hurryAfter  = 15 * time.Second
	askAgain    = 5 * time.Minute // the dashboard gives up waiting for the user after 15
	tooOldEvent = 2 * time.Hour   // the dashboard drops a card after that
)

// sources are the agents that are told about, as the dashboard calls them.
var sources = map[string]string{"claude": "claude", "codex": "codex", "antigravity": "gemini"}

// seen is what a conversation looks like now.
type seen struct {
	id, source, project string
	state, needs        string // as in the feed, with the helpers taken into account
	asks                []ask
	started             time.Time
	prompt, model       string
	trouble             string // what an agent says about its error
	team                cardTeam
}

// cardTeam is what only Tengen knows about a conversation: who works on it, and
// what became of the result.
type cardTeam struct {
	Lead    bool         `json:"lead,omitempty"`
	Total   int          `json:"total,omitempty"` // helpers that are agreed on, or were started
	Ask     int          `json:"ask,omitempty"`   // helpers that wait for the consent of the user
	Helpers []cardHelper `json:"helpers,omitempty"`
	Check   string       `json:"check,omitempty"` // running, passed or failed
	Applied bool         `json:"applied,omitempty"`
	Tokens  int          `json:"tokens,omitempty"` // of all of them
}

type cardHelper struct {
	id    string
	Name  string `json:"name,omitempty"` // only if the level allows it
	Agent string `json:"agent"`          // as the dashboard calls it
	State string `json:"state"`          // as in the feed
	Since int64  `json:"since,omitempty"`
}

// sign is different when there is something new to tell about a team. Tokens
// come along with something else.
func (t cardTeam) sign() string {
	s := fmt.Sprint(t.Lead, t.Total, t.Ask, t.Check, t.Applied)
	for _, h := range t.Helpers {
		s += " " + h.id + h.State
	}
	return s
}

// ask is something the user has to decide.
type ask struct {
	terminal, needs string
	what            string // the command, the file or the question, if known
}

func (a ask) same(b ask) bool {
	if a.terminal != b.terminal || a.needs != b.needs {
		return false
	}
	x, y := strings.TrimSuffix(a.what, "…"), strings.TrimSuffix(b.what, "…")
	return strings.HasPrefix(x, y) || strings.HasPrefix(y, x) // it can be known a moment later, or be cut
}

// card is what the dashboard should show of a conversation.
type card struct {
	seen
	id    string
	state string
	ask   ask
	asked int       // goes up with every new question
	turn  int       // goes up with every request of the user
	begun time.Time // the turn; zero if that was before anybody watched
	at    time.Time // when it came to rest
	rest  time.Time // since when it rests, before that counts
	old   bool      // it was at rest already when it was seen first
	gone  bool
}

func alive(state string) bool {
	return state == "working" || state == "waiting" || state == "needs_you"
}

// told is what the dashboard knows about a card.
type told struct {
	source, state string
	turn, asked   int
	what          string // of the question
	at            time.Time
	again         bool // tell it once more, because the settings are others
	hurry         bool // the request was not in the record yet
	team          string
}

// half is the state after an event that others follow.
const half = "half"

func (t *told) live() bool { return alive(t.state) || t.state == half }

// conversations puts together what the cards are about.
func conversations(s State, states map[string]feedState) (out []seen) {
	projects, places := map[string]string{}, map[string]store.Workspace{}
	for _, r := range s.Repos {
		projects[r.ID] = r.Name
		if r.Scratch {
			projects[r.ID] = "临时对话"
		}
	}
	for _, w := range s.Workspaces {
		places[w.ID] = w
	}
	last, crews := map[string]string{}, map[string][]TerminalView{}
	for _, t := range s.Terminals {
		if t.Parent != "" {
			crews[t.Parent] = append(crews[t.Parent], t)
		} else if t.Agent != agent.Shell {
			last[t.WorkspaceID] = t.ID // who took over a conversation comes last
		}
	}
	for _, t := range s.Terminals {
		w, known := places[t.WorkspaceID]
		if t.Parent != "" || sources[t.Agent] == "" || !known || w.Archived || last[w.ID] != t.ID && !t.Running {
			continue
		}
		x := seen{id: t.ID, source: sources[t.Agent], project: path.Base(strings.ReplaceAll(projects[w.RepoID], `\`, "/")),
			state: states[t.ID].state, needs: states[t.ID].needs, started: t.StartedAt, prompt: agent.WithoutNote(t.Prompt), model: t.Model, trouble: t.Status.Msg}
		x.team = cardTeam{Lead: isLead(t.Terminal)}
		if t.Proposal != nil && t.PlanState == "pending" {
			x.team.Ask = len(t.Proposal.Parts)
		}
		for _, p := range t.Parts {
			if p.By == "" {
				x.team.Total++
			}
		}
		busy := false
		var look func(t TerminalView, depth int)
		look = func(t TerminalView, depth int) {
			if now := states[t.ID]; now.state == "needs_you" {
				x.asks = append(x.asks, ask{t.ID, now.needs, wanted(t, now.needs)})
			} else if alive(now.state) {
				busy = true
			}
			for _, y := range crews[t.ID] {
				if len(x.team.Helpers) < maxHelpers && sources[y.Agent] != "" {
					x.team.Helpers = append(x.team.Helpers, cardHelper{id: y.ID, Name: shorten(y.Name, 40), Agent: sources[y.Agent], State: states[y.ID].state, Since: millis(y.StartedAt)})
				}
				if depth < 10 {
					look(y, depth+1)
				}
			}
		}
		look(t, 0)
		if len(x.asks) > 0 {
			x.state, x.needs = "needs_you", x.asks[0].needs
		} else if busy && x.state != "working" {
			x.state = "waiting"
		}
		x.team.Total = max(x.team.Total, len(x.team.Helpers))
		switch {
		case slices.Contains(s.Checking, w.ID):
			x.team.Check = "running"
		case alive(x.state): // what is known is about the result before
		default:
			x.team.Applied = w.Accepted
			if w.Check != nil && w.Check.OK {
				x.team.Check = "passed"
			} else if w.Check != nil {
				x.team.Check = "failed"
			}
		}
		out = append(out, x)
	}
	return
}

var approves = regexp.MustCompile(`(?is)^approve ([\w-]+): (.+)$`)

// wanted says what an agent asks the user for, as far as that can be read.
func wanted(t TerminalView, needs string) string {
	line := func(s string, n int) string { return shorten(strings.Join(strings.Fields(s), " "), n) }
	file := func(s string) string {
		return "修改 " + line(path.Base(strings.ReplaceAll(strings.TrimSpace(s), `\`, "/")), 100)
	}
	switch needs {
	case "permission":
		if t.Menu != nil {
			if r, err := readRequest(t.Menu, t.Status.Msg); err == nil && r.file {
				return file(r.what)
			} else if err == nil {
				return "运行 " + line(cmp.Or(r.whole, r.what), 190)
			}
		}
		if m := approves.FindStringSubmatch(t.Status.Msg); m != nil {
			switch m[1] {
			case "Edit", "Write", "MultiEdit", "NotebookEdit":
				return file(m[2])
			case "Bash", "PowerShell", "Shell", "Command", "bash", "powershell", "shell", "command":
				return "运行 " + line(m[2], 190)
			}
			return "使用 " + m[1] + "：" + line(m[2], 160)
		}
	case "question":
		text, choices := t.Status.Msg, []string{}
		if t.Menu != nil {
			text = t.Menu.Text
			for _, o := range t.Menu.Options {
				if !o.Write && len(choices) < 4 {
					choices = append(choices, line(o.Label, 40))
				}
			}
		}
		if text = line(text, 120); text == "" {
			return ""
		}
		if len(choices) > 0 {
			text += "（" + strings.Join(choices, " / ") + "）"
		}
		return "向你提问：" + text
	}
	return ""
}

// observe looks at what is going on. It does nothing while the user wants no
// dashboard.
func (p *push) observe() {
	if !p.on() {
		return
	}
	s := p.state()
	list := conversations(s, p.h.agentStates(s))
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.conf.On {
		p.follow(list, p.now())
	}
}

// follow brings the cards in line with what was seen. The caller holds the lock.
func (p *push) follow(list []seen, now time.Time) {
	if p.cards == nil {
		p.cards = map[string]*card{}
	}
	p.resting = false
	there := map[string]bool{}
	for _, x := range list {
		there[x.id] = true
		c := p.cards[x.id]
		if c == nil {
			// It passes through work before it rests, so whoever rests at first sight
			// has done so for long.
			c = &card{id: x.id, turn: 1, at: now, state: x.state, old: !alive(x.state)}
			p.cards[x.id] = c
		}
		c.seen, c.gone = x, false
		if !alive(x.state) {
			switch {
			case !alive(c.state):
			case c.rest.IsZero():
				c.rest = now
				fallthrough
			case now.Sub(c.rest) < settled: // as in the feed, it may go on in a moment
				p.resting = true
				if c.state == "needs_you" {
					c.state = "working" // the user has answered
				}
			default:
				c.state, c.at, c.rest = x.state, c.rest, time.Time{}
				if c.state == "idle" {
					c.state = "stopped"
				}
			}
			continue
		}
		c.rest = time.Time{}
		if !alive(c.state) {
			c.turn, c.begun, c.old = c.turn+1, now, false
		}
		if x.state == "needs_you" {
			next := x.asks[0]
			for _, a := range x.asks { // the one that is shown stays, if there are more
				if c.state == "needs_you" && a.same(c.ask) {
					next = a
					if len([]rune(a.what)) < len([]rune(c.ask.what)) {
						next.what = c.ask.what
					}
					break
				}
			}
			if c.state != "needs_you" || !next.same(c.ask) {
				c.asked++
			}
			c.ask = next
		}
		c.state = x.state
	}
	for id, c := range p.cards {
		if c.gone = !there[id]; c.gone && p.told[id] == nil {
			delete(p.cards, id)
		}
	}
}

// ---- events ----

// cardEvent is one event of a conversation, as the hooks of Claude Code have
// them. What stands below Tool is only there if the level allows it.
type cardEvent struct {
	Kind     string        `json:"kind"`
	TS       int64         `json:"ts"`
	Source   string        `json:"source"`
	Event    string        `json:"event"`
	Session  string        `json:"session_id"`
	Project  string        `json:"cwd,omitempty"` // never the path
	Notice   string        `json:"notification_type,omitempty"`
	Tool     string        `json:"tool,omitempty"`
	Action   string        `json:"action,omitempty"`
	Message  string        `json:"message,omitempty"`
	Model    string        `json:"model,omitempty"`
	Prompt   string        `json:"prompt,omitempty"`
	Reply    string        `json:"reply,omitempty"`
	Messages []cardMessage `json:"messages,omitempty"`
	Tengen   *cardTeam     `json:"tengen,omitempty"`
	late     bool          // the request is not known yet
}

type cardMessage struct {
	Role  string   `json:"role"`
	T     int64    `json:"t"`
	Model string   `json:"model,omitempty"`
	Text  string   `json:"text,omitempty"`
	Tools []string `json:"tools,omitempty"`
}

const (
	evBegin  = "UserPromptSubmit"
	evWork   = "PreToolUse"
	evGoOn   = "PostToolUse"
	evAsk    = "ask" // PermissionRequest and others, depending on what is asked
	evDone   = "Stop"
	evError  = "StopFailure"
	evHalted = "Interrupt"
	evGone   = "SessionEnd"
	evTeam   = "TeamUpdate" // changes nothing but what is told about the team
)

// dueEvents lists what the dashboard has to be told about a card.
func (c *card) dueEvents(t *told, now time.Time) (out []string) {
	if c.gone {
		if t != nil {
			return []string{evGone}
		}
		return nil
	}
	defer func() {
		if len(out) == 0 && t != nil && t.state != half && t.turn == c.turn && t.team != c.team.sign() {
			out = []string{evTeam}
		}
	}()
	fresh := t == nil || t.turn != c.turn
	if fresh {
		if !alive(c.state) && (c.old || now.Sub(c.at) > tooOldEvent) {
			return nil
		}
		out = append(out, evBegin)
	}
	age := time.Duration(0)
	if !fresh {
		age = now.Sub(t.at)
	}
	switch c.state {
	case "working", "waiting":
		if !fresh && t.state == "needs_you" {
			out = append(out, evGoOn)
		}
		if fresh || t.again || t.state != c.state || age >= againEvery || t.hurry && age >= hurryAfter || age < 0 {
			out = append(out, evWork)
		}
	case "needs_you":
		switch {
		case !fresh && t.state == "needs_you" && t.asked != c.asked:
			out = append(out, evGoOn, evWork, evAsk) // another question, for which the phone rings
		case fresh || t.again || t.state != "needs_you" || t.what != c.ask.what || age >= askAgain || age < 0:
			out = append(out, evAsk)
		}
	default:
		if !fresh && !t.live() {
			return nil // once is enough: the dashboard would take it for another end
		}
		switch c.state {
		case "done":
			out = append(out, evDone)
		case "error":
			out = append(out, evError)
		default:
			out = append(out, evHalted)
		}
	}
	return
}

// cardItems puts into words what the dashboard has to be told.
func (p *push) cardItems(conf pushConf, now time.Time) (out []item) {
	type job struct {
		card
		events []string
		last   int64
	}
	var jobs []job
	p.mu.Lock()
	for id, c := range p.cards {
		if events := c.dueEvents(p.told[id], now); len(events) > 0 {
			jobs = append(jobs, job{*c, events, p.stamps[id]})
		}
	}
	p.mu.Unlock()
	for _, j := range jobs {
		var turns []result.Turn
		if !j.gone && (conf.Level != levelState || j.begun.IsZero()) {
			turns, _ = p.h.Result(j.id) // from the record of the conversation, without asking anybody
		}
		j.team.Tokens = p.tokensOf(j.card)
		for _, event := range j.events {
			e := j.event(conf.Level, event, turns, now)
			// The dashboard goes by these times, so they have to go up.
			e.TS = max(e.TS, j.last+1)
			j.last = e.TS
			out = append(out, item{e, func() { p.arrived(j.card, event, e, now) }})
		}
	}
	return
}

// tokensOf counts what a conversation and its helpers have used, as the
// dashboard does: without what came from the cache.
func (p *push) tokensOf(c card) (n int) {
	f := p.h.feed
	f.mu.Lock()
	defer f.mu.Unlock()
	add := func(id string) {
		for _, u := range f.used[id] {
			n += u.In + u.Out
		}
	}
	add(c.id)
	for _, h := range c.team.Helpers {
		add(h.id)
	}
	return
}

// arrived notes what the dashboard knows now. The caller holds the lock.
func (p *push) arrived(c card, kind string, e cardEvent, now time.Time) {
	p.stamps[c.id] = e.TS
	defer func() {
		if t := p.told[c.id]; t != nil {
			t.team = c.team.sign()
		}
	}()
	switch kind {
	case evTeam:
	case evGone:
		delete(p.told, c.id)
		if x := p.cards[c.id]; x != nil && x.gone {
			delete(p.cards, c.id)
		}
	case evBegin, evGoOn: // half of it: if the rest does not arrive, it is told again
		p.told[c.id] = &told{source: c.source, state: half, turn: c.turn, asked: c.asked, at: now}
	case evWork:
		state := c.state
		if state == "needs_you" { // the question follows
			state = "working"
		}
		p.told[c.id] = &told{source: c.source, state: state, turn: c.turn, asked: c.asked, at: now, hurry: e.late}
	default:
		p.told[c.id] = &told{source: c.source, state: c.state, turn: c.turn, asked: c.asked, what: c.ask.what, at: now}
	}
}

func millis(t time.Time) int64 { return t.UnixMilli() }

func (c *card) event(level, kind string, turns []result.Turn, now time.Time) cardEvent {
	e := cardEvent{Kind: "event", TS: millis(now), Source: c.source, Event: kind, Session: c.id, Project: c.project}
	summary, full := level == levelSummary || level == levelFull, level == levelFull
	last := result.Turn{Ask: c.prompt}
	if len(turns) > 0 {
		last = turns[len(turns)-1]
	}
	if !c.begun.IsZero() && last.End.Before(c.begun.Add(-10*time.Second)) {
		last = result.Turn{Model: last.Model} // the record is still about the request before
	}
	if summary && kind != evGone {
		e.Model = cmp.Or(c.model, last.Model)
		e.Prompt = shorten(strings.Join(strings.Fields(last.Ask), " "), 100)
		e.late = e.Prompt == ""
	}
	switch kind {
	case evBegin:
		begun := c.begun
		if begun.IsZero() {
			begun = last.Start
		}
		if begun.IsZero() {
			begun = c.started
		}
		if !begun.IsZero() && begun.Before(now) {
			e.TS = millis(begun)
		}
	case evWork:
		e.Action = c.doing(level, last)
	case evAsk:
		c.askEvent(&e, summary)
	case evDone:
		e.TS = min(millis(c.at), e.TS)
		if summary {
			e.Reply = shorten(headline(last.Answer), 140)
		}
	case evError, evHalted:
		e.TS = min(millis(c.at), e.TS)
		if full && kind == evError {
			e.Message = shorten(strings.Join(strings.Fields(c.trouble), " "), 160)
		}
	}
	if kind == evTeam {
		e.Model, e.Prompt, e.late = "", "", false
	} else if full && kind != evGone {
		e.Messages = lately(turns)
	}
	if kind != evGone {
		team := c.team
		team.Helpers = slices.Clone(team.Helpers)
		if !summary {
			for i := range team.Helpers {
				team.Helpers[i].Name = ""
			}
		}
		e.Tengen = &team
	}
	return e
}

func (c *card) askEvent(e *cardEvent, summary bool) {
	what := ""
	if summary {
		what = c.ask.what
		if what != "" && c.ask.terminal != c.id {
			what = "帮手：" + what
		}
	}
	switch c.ask.needs {
	case "permission":
		e.Event, e.Action = "PermissionRequest", what
	case "question":
		e.Event, e.Tool, e.Action = evWork, "AskUserQuestion", what
	default:
		e.Event, e.Notice = "Notification", "agent_needs_input"
		e.Message = map[string]string{"plan": "分工等你确认", "signin": "需要你登录"}[c.ask.needs]
		if c.ask.needs == "plan" && c.team.Ask > 0 {
			e.Message += fmt.Sprintf("：%d 个帮手", c.team.Ask)
		}
		if e.Message == "" {
			e.Message = "停下来在等你，请到电脑上看一下"
		}
	}
}

var (
	kinds = map[string]string{"run": "运行命令", "edit": "修改文件", "read": "阅读文件", "search": "搜索", "web": "上网查资料", "tool": "使用工具", "team": "安排分工"}
	verbs = map[string]string{"run": "运行 ", "edit": "修改 ", "read": "阅读 ", "search": "搜索 ", "web": "上网查 ", "tool": "使用 ", "team": "分工 "}
)

// doing says what an agent does now. Names of files and commands are content,
// so only the highest level tells them.
func (c *card) doing(level string, last result.Turn) string {
	if c.state == "waiting" {
		return "等帮手做完"
	}
	if n := len(last.Steps); n > 0 && level != levelState && kinds[last.Steps[n-1].Kind] != "" {
		if s := last.Steps[n-1]; level == levelFull {
			return verbs[s.Kind] + shorten(s.Text, 80)
		} else {
			return kinds[s.Kind]
		}
	}
	return "工作中"
}

const (
	keptMessages = 20
	longMessage  = 2000
	longAsk      = 1200
	toolsEach    = 8
)

// lately is the end of a conversation as messages.
func lately(turns []result.Turn) []cardMessage {
	var out []cardMessage
	for _, t := range turns[max(len(turns)-keptMessages, 0):] {
		say := func(role, text string, at time.Time, long int) {
			if text = strings.TrimSpace(text); text != "" {
				m := cardMessage{Role: role, T: millis(cmp.Or(at, t.End, t.Start)), Text: shorten(text, long)}
				if role == "assistant" {
					m.Model = t.Model
				}
				out = append(out, m)
			}
		}
		say("user", t.Ask, t.Start, longAsk)
		for _, s := range t.Steps {
			switch {
			case s.Kind == "say":
				say("assistant", s.Text, s.At, longMessage)
			case s.Kind == "you":
				say("user", s.Text, s.At, longAsk)
			case verbs[s.Kind] != "":
				if n := len(out) - 1; n < 0 || out[n].Role != "assistant" || out[n].Text != "" || len(out[n].Tools) >= toolsEach {
					out = append(out, cardMessage{Role: "assistant", T: millis(cmp.Or(s.At, t.End, t.Start)), Model: t.Model})
				}
				m := &out[len(out)-1]
				m.Tools = append(m.Tools, verbs[s.Kind]+shorten(s.Text, 60))
			}
		}
		say("assistant", t.Answer, t.End, longMessage)
	}
	return out[max(len(out)-keptMessages, 0):]
}
