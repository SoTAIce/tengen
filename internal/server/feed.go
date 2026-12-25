package server

import (
	"cmp"
	"maps"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// The feed is for other programs of the user, such as a dashboard: what is used
// of the plans, what is going on, and what has happened. It has a token of its
// own that is good for nothing else, and it tells no messages, answers,
// commands, paths or email addresses. The names of tasks and helpers are only
// told to who asks for them, because they often are the first words of what the
// user wrote. What stands here is a promise to others: add to it, but change
// nothing.

const (
	keptEvents = 500
	feedTasks  = 100
	longestAsk = 55 * time.Second
)

// settled is how long a task has to rest before it counts as done: a lead can
// be sent back, and helpers wake it up.
var settled = 4 * time.Second

// Feed is all that is known now.
type Feed struct {
	Version int         `json:"version"`
	At      time.Time   `json:"at"`
	Last    int64       `json:"last"` // the latest event
	Plans   []FeedPlan  `json:"plans"`
	Tokens  []FeedUsed  `json:"tokens"`
	Tasks   []*FeedTask `json:"tasks"`
}

// FeedPlan is what is used of the plan of an agent, of the account in use.
type FeedPlan struct {
	Agent   string         `json:"agent"`
	Name    string         `json:"name"`
	Windows []agent.Window `json:"windows"`
	At      time.Time      `json:"at,omitzero"`
	Stale   bool           `json:"stale,omitempty"` // it could not be read the last time
}

// FeedUsed is what an agent has used on one day, in conversations that are
// still in the list of Tengen.
type FeedUsed struct {
	Agent string `json:"agent"`
	Day   string `json:"day"` // of this computer
	result.Tokens
}

type FeedTask struct {
	ID      string       `json:"id"`
	Name    string       `json:"name,omitempty"`
	Project string       `json:"project,omitempty"`
	State   string       `json:"state"` // working, needs_you, done, error or idle
	Needs   string       `json:"needs,omitempty"`
	Since   time.Time    `json:"since"`
	Agents  []*FeedAgent `json:"agents"`
}

type FeedAgent struct {
	ID      string         `json:"id"`
	Parent  string         `json:"parent,omitempty"`
	Role    string         `json:"role"` // lead, helper or single
	Name    string         `json:"name,omitempty"`
	Agent   string         `json:"agent"`
	Model   string         `json:"model,omitempty"`
	Session string         `json:"session,omitempty"` // the id its CLI gives the conversation
	State   string         `json:"state"`             // also waiting, for its helpers or its lead
	Needs   string         `json:"needs,omitempty"`   // permission, question, plan, signin or answer
	Since   time.Time      `json:"since"`
	Tokens  *result.Tokens `json:"tokens,omitempty"`
}

// FeedEvent is something that has happened. Kinds are started, needs_you,
// resumed, done, error, stopped, applied, undone, check_passed and check_failed.
type FeedEvent struct {
	ID       int64     `json:"id"` // they go up, also after a restart
	At       time.Time `json:"at"`
	Kind     string    `json:"kind"`
	Task     string    `json:"task"`
	Name     string    `json:"name,omitempty"`
	Project  string    `json:"project,omitempty"`
	Terminal string    `json:"terminal,omitempty"`
	Parent   string    `json:"parent,omitempty"`
	Role     string    `json:"role,omitempty"`
	Helper   string    `json:"helper,omitempty"` // its name
	Agent    string    `json:"agent,omitempty"`
	Session  string    `json:"session,omitempty"`
	Needs    string    `json:"needs,omitempty"`
}

type feed struct {
	mu     sync.Mutex
	events []FeedEvent
	last   int64
	more   chan struct{}        // closed when there is a new event
	since  map[string]feedState // by terminal, and by task with a # before it
	works  map[string]workState
	used   map[string][]usedOn         // by terminal
	asks   map[string][]result.Request // the same one by one, of the last days, for the dashboard
	readAt map[string]time.Time
	ended  map[string]time.Time // when the last answer of a terminal came
	ready  bool                 // it is known what was there at the start
	open   bool                 // something is about to count as done
	asked  time.Time            // when somebody has read the feed
}

type feedState struct {
	state, needs string
	at           time.Time
	told         string // the last state of which there was an event
}

type workState struct {
	applied int
	check   time.Time
}

type usedOn struct {
	day string
	result.Tokens
	agent string // if it was another one than the terminal has now
}

func newFeed() *feed {
	return &feed{more: make(chan struct{}), last: time.Now().UnixMilli(), since: map[string]feedState{}, works: map[string]workState{}, used: map[string][]usedOn{}, asks: map[string][]result.Request{}, readAt: map[string]time.Time{}, ended: map[string]time.Time{}}
}

// count keeps what a terminal has used by day, also for what the user has gone
// back behind. Result calls it, which reads the transcripts anyway.
func (f *feed) count(id string, turns []result.Turn, gone ...spentTurn) {
	var out []usedOn
	var asks []result.Request
	others := map[string][]result.Request{} // of other agents, by their kind
	for _, g := range gone {
		if g.Tokens != nil {
			out = append(out, usedOn{g.End.Local().Format("2006-01-02"), *g.Tokens, g.Agent})
		}
		for _, r := range g.Requests {
			r.Model = cmp.Or(r.Model, g.Model)
			if time.Since(r.At) < keptRequests && g.Agent == "" {
				asks = append(asks, r)
			} else if time.Since(r.At) < keptRequests {
				others[id+"/"+g.Agent] = append(others[id+"/"+g.Agent], r)
			}
		}
	}
	for _, t := range turns {
		for _, r := range t.Requests {
			if time.Since(r.At) < keptRequests {
				r.Model = cmp.Or(r.Model, t.Model)
				asks = append(asks, r)
			}
		}
		if t.Tokens == nil {
			continue
		}
		at := t.End
		if at.IsZero() {
			at = t.Start
		}
		if day := at.Local().Format("2006-01-02"); len(out) > 0 && out[len(out)-1].day == day && out[len(out)-1].agent == "" {
			out[len(out)-1].Tokens = *out[len(out)-1].Tokens.Add(t.Tokens)
		} else {
			out = append(out, usedOn{day: day, Tokens: *t.Tokens})
		}
	}
	f.mu.Lock()
	f.dropAsks(id)
	f.used[id], f.asks[id], f.readAt[id] = out, asks, time.Now()
	maps.Copy(f.asks, others)
	if len(turns) > 0 {
		f.ended[id] = turns[len(turns)-1].End
	}
	f.mu.Unlock()
}

func (f *feed) dropAsks(id string) {
	maps.DeleteFunc(f.asks, func(k string, _ []result.Request) bool { return k == id || strings.HasPrefix(k, id+"/") })
}

func (f *feed) forget(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	delete(f.used, id)
	f.dropAsks(id)
	delete(f.readAt, id)
	delete(f.ended, id)
	delete(f.since, id)
}

func (f *feed) add(e FeedEvent) {
	f.last = max(f.last+1, e.At.UnixMilli())
	e.ID = f.last
	f.events = append(f.events, e)
	if n := len(f.events) - keptEvents; n > 0 {
		f.events = slices.Clone(f.events[n:])
	}
	close(f.more)
	f.more = make(chan struct{})
}

// watchFeed notices what happens while Tengen runs.
func (h *Hub) watchFeed() {
	changes, unsubscribe := h.subscribe()
	defer unsubscribe()
	h.feedNow(false)
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-h.checks.Done():
			return
		case <-tick.C:
			h.feed.mu.Lock()
			open := h.feed.open
			h.feed.mu.Unlock()
			if !open {
				continue
			}
		case <-changes:
			select {
			case <-h.checks.Done():
				return
			case <-time.After(200 * time.Millisecond): // several come together
			}
		}
		h.feedNow(true)
	}
}

// agentState tells what an agent does, as others need to know it.
func agentState(t TerminalView, crewBusy bool) (state, needs string) {
	switch {
	case t.Judge == "lead":
		return "working", ""
	case t.Running && t.Status.State == status.Blocked:
		switch t.Status.Kind {
		case "permission", "question", "plan":
			return "needs_you", t.Status.Kind
		case "setup", "auth":
			return "needs_you", "signin"
		}
		return "needs_you", "answer"
	case t.Question != "":
		return "waiting", ""
	case t.Running && t.Status.State == status.Working:
		return "working", ""
	case t.Halted:
		return "stopped", ""
	case crewBusy:
		return "waiting", ""
	case t.Status.State == status.Error:
		return "error", ""
	case t.Answer != "" || t.Status.State == status.Done:
		return "done", ""
	}
	return "idle", ""
}

// agentStates is agentState for all terminals, also while a check runs.
func (h *Hub) agentStates(s State) map[string]feedState {
	busy := map[string]bool{} // who has helpers at work
	for _, t := range s.Terminals {
		if h.isActive(t.ID) || t.Parent != "" && t.Running && t.Status.State == status.Working {
			busy[t.Parent] = true
		}
	}
	out := map[string]feedState{}
	for _, t := range s.Terminals {
		var x feedState
		x.state, x.needs = agentState(t, busy[t.ID])
		if slices.Contains(s.Checking, t.WorkspaceID) && x.state == "done" {
			x.state = "working"
		}
		out[t.ID] = x
	}
	return out
}

// feedNow puts together what is going on, and with tell notes what is new.
func (h *Hub) feedNow(tell bool) []*FeedTask {
	s := h.Snapshot()
	now := time.Now()
	repos := map[string]store.Repo{}
	for _, r := range s.Repos {
		repos[r.ID] = r
	}
	places := map[string]store.Workspace{}
	tasks := map[string]*FeedTask{}
	order := []*FeedTask{}
	for _, w := range s.Workspaces {
		places[w.ID] = w
		if w.Main || w.Parent != "" || w.With != "" || w.Archived {
			continue
		}
		id := cmp.Or(w.TaskID, w.ID)
		if tasks[id] == nil {
			tasks[id] = &FeedTask{ID: id, Name: w.Name, Since: w.CreatedAt, Agents: []*FeedAgent{}}
			if r := repos[w.RepoID]; !r.Scratch {
				tasks[id].Project = r.Name
			}
			order = append(order, tasks[id])
		}
	}
	states := h.agentStates(s)
	f := h.feed
	f.mu.Lock()
	defer f.mu.Unlock()
	tell, f.ready, f.open = tell && f.ready, true, false
	for _, t := range s.Terminals {
		w := places[t.WorkspaceID]
		x := tasks[cmp.Or(w.TaskID, w.ID)]
		if x == nil || t.Agent == agent.Shell {
			continue
		}
		a := &FeedAgent{ID: t.ID, Parent: t.Parent, Role: "single", Name: t.Name, Agent: t.Agent, Model: t.Model, Session: t.SessionID}
		if t.Parent != "" {
			a.Role = "helper"
		} else if len(t.Team) > 0 {
			a.Role = "lead"
		}
		a.State, a.Needs = states[t.ID].state, states[t.ID].needs
		var all *result.Tokens
		for _, u := range f.used[t.ID] {
			all = all.Add(&u.Tokens)
		}
		a.Tokens = all
		event := FeedEvent{Task: x.ID, Name: x.Name, Project: x.Project, Terminal: t.ID, Parent: t.Parent, Role: a.Role, Helper: t.Name, Agent: t.Agent, Session: t.SessionID}
		begun := cmp.Or(t.StartedAt, now)
		if end := f.ended[t.ID]; end.After(begun) && a.State != "working" {
			begun = end
		}
		a.Since = f.follow(t.ID, a.State, a.Needs, event, now, tell && t.Parent != "", begun)
		if t.Parent == "" && a.Since.After(x.Since) {
			x.Since = a.Since
		}
		x.Agents = append(x.Agents, a)
	}
	for _, x := range order {
		x.State = "idle"
		main := FeedEvent{Task: x.ID, Name: x.Name, Project: x.Project}
		for _, a := range x.Agents {
			switch {
			case a.State == "needs_you" && x.State != "needs_you":
				x.State, x.Needs = "needs_you", a.Needs
			case x.State != "needs_you" && (a.State == "working" || a.State == "waiting"):
				x.State = "working"
			}
			if a.Parent == "" {
				main.Terminal, main.Role, main.Agent, main.Session = a.ID, a.Role, a.Agent, a.Session
			}
		}
		if x.State == "idle" {
			for _, a := range x.Agents { // who took over a conversation comes last
				if a.Parent == "" {
					x.State = a.State
				}
			}
		}
		x.Since = f.follow("#"+x.ID, x.State, x.Needs, main, now, tell, x.Since)
	}
	for _, w := range s.Workspaces {
		x := tasks[cmp.Or(w.TaskID, w.ID)]
		if x == nil || w.Parent != "" || w.With != "" {
			continue
		}
		is, was := workState{applied: len(w.Applied)}, f.works[w.ID]
		if w.Check != nil {
			is.check = w.Check.At
		}
		f.works[w.ID] = is
		if !tell {
			continue
		}
		note := func(kind string) {
			f.add(FeedEvent{At: now, Kind: kind, Task: x.ID, Name: x.Name, Project: x.Project})
		}
		if !is.check.Equal(was.check) && w.Check != nil {
			if w.Check.OK {
				note("check_passed")
			} else {
				note("check_failed")
			}
		}
		if is.applied > was.applied {
			note("applied")
		} else if is.applied < was.applied {
			note("undone")
		}
	}
	slices.SortStableFunc(order, func(a, b *FeedTask) int { return b.Since.Compare(a.Since) })
	return order
}

// feedPeek is feedNow for somebody who may come before watchFeed has begun.
func (h *Hub) feedPeek() []*FeedTask {
	h.feed.mu.Lock()
	ready := h.feed.ready
	h.feed.mu.Unlock()
	if !ready {
		return []*FeedTask{}
	}
	return h.feedNow(true)
}

// follow notes since when something is in a state, and tells of the change. The
// caller holds the lock.
func (f *feed) follow(id, state, needs string, e FeedEvent, now time.Time, tell bool, begun time.Time) time.Time {
	was, known := f.since[id]
	is := was
	if !known || was.state != state || was.needs != needs {
		is.state, is.needs, is.at = state, needs, now
		if !known {
			is.at = begun
		}
	}
	if !tell && !known {
		is.told = state + needs // it was so before anybody watched
	}
	defer func() { f.since[id] = is }()
	if !tell || is.told == state+needs {
		return is.at
	}
	kind := ""
	switch state {
	case "working", "waiting":
		kind = "started"
		if len(is.told) > 9 && is.told[:9] == "needs_you" {
			kind = "resumed"
		} else if is.told == "working" || is.told == "waiting" {
			kind = ""
		}
	case "needs_you":
		kind = "needs_you"
	case "done", "error", "stopped":
		if now.Sub(is.at) < settled {
			f.open = true
			return is.at // it may go on in a moment
		}
		kind = state
	}
	is.told = state + needs
	if kind != "" {
		e.At, e.Kind, e.Needs = now, kind, needs
		f.add(e)
	}
	return is.at
}

// FeedState is the answer to those who want to know all.
func (h *Hub) FeedState(names bool) Feed {
	h.feed.mu.Lock()
	h.feed.asked = time.Now()
	h.feed.mu.Unlock()
	out := Feed{Version: 1, At: time.Now(), Plans: []FeedPlan{}, Tokens: []FeedUsed{}}
	for _, a := range h.accounts() {
		for _, x := range a.Accounts {
			if x.ID != h.agents.Account(a.Agent) || x.Usage == nil || !x.Usage.SignedIn && len(x.Usage.Windows) == 0 {
				continue
			}
			p := FeedPlan{Agent: a.Agent, Name: a.Name, Windows: x.Usage.Windows, At: x.Usage.At, Stale: x.Usage.Error != ""}
			if p.Windows == nil {
				p.Windows = []agent.Window{}
			}
			out.Plans = append(out.Plans, p)
		}
	}
	// What agents use while they work is only read when somebody looks.
	for _, t := range h.Snapshot().Terminals {
		h.feed.mu.Lock()
		old := time.Since(h.feed.readAt[t.ID]) > 15*time.Second
		h.feed.mu.Unlock()
		if old && t.Running && t.Status.State == status.Working {
			h.Result(t.ID)
		}
	}
	out.Tasks = h.feedPeek()
	if len(out.Tasks) > feedTasks {
		out.Tasks = out.Tasks[:feedTasks]
	}
	for _, x := range out.Tasks { // they were made for this answer
		if names {
			break
		}
		x.Name = ""
		for _, a := range x.Agents {
			a.Name = ""
		}
	}
	kinds := map[string]string{}
	h.store.View(func(d *store.Data) {
		for _, t := range d.Terminals {
			kinds[t.ID] = t.Agent
		}
	})
	first := time.Now().AddDate(0, 0, -30).Format("2006-01-02")
	sums := map[[2]string]*result.Tokens{}
	h.feed.mu.Lock()
	for id, list := range h.feed.used {
		for _, u := range list {
			if key := [2]string{cmp.Or(u.agent, kinds[id]), u.day}; kinds[id] != "" && u.day >= first {
				sums[key] = sums[key].Add(&u.Tokens)
			}
		}
	}
	out.Last = h.feed.last
	h.feed.mu.Unlock()
	for key, n := range sums {
		if n != nil {
			out.Tokens = append(out.Tokens, FeedUsed{key[0], key[1], *n})
		}
	}
	slices.SortFunc(out.Tokens, func(a, b FeedUsed) int { return cmp.Or(cmp.Compare(b.Day, a.Day), cmp.Compare(a.Agent, b.Agent)) })
	return out
}

// FeedEvents returns what came after an event, and waits for it if asked to.
func (h *Hub) FeedEvents(r *http.Request, after int64, wait time.Duration, names bool) map[string]any {
	timeout := time.NewTimer(min(max(wait, 0), longestAsk))
	defer timeout.Stop()
	for {
		f := h.feed
		f.mu.Lock()
		f.asked = time.Now()
		out, more, last := []FeedEvent{}, f.more, f.last
		for _, e := range f.events {
			if !names {
				e.Name, e.Helper = "", ""
			}
			if e.ID > after {
				out = append(out, e)
			}
		}
		f.mu.Unlock()
		if len(out) > 0 || wait <= 0 {
			return map[string]any{"version": 1, "last": last, "events": out}
		}
		select {
		case <-more:
		case <-timeout.C:
			wait = 0
		case <-r.Context().Done():
			wait = 0
		case <-h.checks.Done():
			wait = 0
		}
	}
}

// feedHandler serves the feed. Nothing but reading is possible here.
func (h *Hub) feedHandler() http.Handler {
	named := func(r *http.Request) bool { return r.URL.Query().Get("names") == "1" }
	mux := http.NewServeMux()
	mux.HandleFunc("GET /feed/v1/state", func(w http.ResponseWriter, r *http.Request) { reply(w, h.FeedState(named(r)), nil) })
	mux.HandleFunc("GET /feed/v1/events", func(w http.ResponseWriter, r *http.Request) {
		number := func(name string) int64 { n, _ := strconv.ParseInt(r.URL.Query().Get(name), 10, 64); return n }
		reply(w, h.FeedEvents(r, number("after"), time.Duration(min(number("wait"), 60))*time.Second, named(r)), nil)
	})
	return mux
}

// FeedFile is where other programs find the feed.
func FeedFile(home string) string { return filepath.Join(home, "feed.json") }
