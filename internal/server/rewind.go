package server

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strconv"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// The user can go back to before something they have said. The agent then goes
// on in a copy of its conversation that ends there, with the files of that time.
// The conversation itself and the latest files are put on a shelf, and trade
// places with the present ones when the user wants them back. If any step fails,
// all is as it was.

// BackTo says where a conversation goes back to. Without a request, what was
// put away comes back.
type BackTo struct {
	Terminal string `json:"terminal"`
	Turn     string `json:"turn"`
	Files    bool   `json:"files"` // they go back as well
	Stop     bool   `json:"stop"`  // the agent, if it is at work
	Undo     bool   `json:"undo"`  // take back what was applied since
	Text     bool   `json:"text"`  // the conversation is told to a new one, because its CLI cannot go back
}

// BackView tells what would happen.
type BackView struct {
	Ask     string `json:"ask"`
	Turns   int    `json:"turns"`             // are put away
	Files   int    `json:"files"`             // would change
	NoFiles string `json:"noFiles,omitempty"` // why they cannot go back
	Applied bool   `json:"applied"`           // something was, and has to be taken back first
	Working bool   `json:"working"`
}

var (
	errRewinding    = errors.New("it goes back to an earlier message, wait a moment")
	errSaySomething = errors.New("the next message begins a new conversation here, send that first")
	errHelpers      = errors.New("this conversation has helpers, it cannot go back yet")
	errStillWorks   = errors.New("the agent is still at work, stop it first")
	errApplied      = errors.New("something was applied since then, take that back first")
)

// errFork is returned if a CLI could not go back. There is another way then.
type errFork struct {
	name string
	error
}

func (e errFork) Unwrap() error { return e.error }
func (e errFork) Error() string {
	return e.name + " could not go back in its conversation: " + e.error.Error()
}

// way is what there is to do to go back.
type way struct {
	home    store.Workspace
	known   history
	now     []store.Terminal // that take part, the present one last
	next    []store.Terminal
	fork    string        // the request before which the last of next has to end
	back    []result.Turn // of that, what is put away
	places  map[string]place
	noFiles string
	marks   []*Mark
	view    BackView
}

// raw returns what a terminal has in its transcript, with what each turn took.
func (h *Hub) raw(t store.Terminal, x history) ([]result.Turn, error) {
	turns, err := h.readTurns(t)
	if err == nil && t.Agent == "antigravity" {
		away := slices.Clone(x.Spent)
		if x.Shelf != nil {
			away = append(away, x.Shelf.Spent...)
		}
		turns = h.spreadAgy(t, turns, away)
	}
	return turns, err
}

// findWay looks how a conversation can go back, and changes nothing.
func (h *Hub) findWay(id string, to BackTo) (*way, error) {
	home, _, err := h.workspace(id)
	if err != nil {
		return nil, err
	}
	w := &way{home: home, known: h.marks.of(id), now: h.talkers(id)}
	if home.Parent != "" || home.With != "" || len(w.now) == 0 {
		return nil, errors.New("there is no conversation here")
	}
	if len(h.crewIn(id)) > 0 || len(h.copies(id)) > 0 {
		return nil, errHelpers
	}
	if err := h.canRest(w); err != nil {
		return nil, err
	}
	if to.Turn == "" {
		err = h.wayForth(w)
	} else {
		err = h.wayBack(w, to)
	}
	if err != nil {
		return nil, err
	}
	for _, p := range h.places(id) {
		for _, a := range p.Applied {
			if to, ok := w.places[p.ID]; ok && !hasTime(to.Applied, a.At) {
				w.view.Applied = true
			}
		}
	}
	w.view.NoFiles = w.noFiles
	return w, nil
}

func hasTime(list []time.Time, at time.Time) bool { return slices.ContainsFunc(list, at.Equal) }

// canRest tells whether nothing is in the way, and notes whether the agent works.
func (h *Hub) canRest(w *way) error {
	for _, t := range w.now {
		x, _ := h.view(t.ID)
		switch {
		case x.Rewinding:
			return errRewinding
		case x.Compacting:
			return errCompacting
		case x.Asking != nil:
			return errors.New("it still answers a question beside its work")
		case x.Running && x.Status.State == status.Blocked && x.Status.Kind != "plan":
			return errors.New("the agent waits for an answer first")
		case x.Running && (x.Status.State == status.Working || x.Status.State == status.Blocked):
			w.view.Working = true
		}
	}
	h.checkMu.Lock()
	defer h.checkMu.Unlock()
	for _, p := range h.places(w.home.ID) {
		if h.checking[p.ID] != nil {
			return errors.New("a check is still going on, wait until it is done")
		}
	}
	return nil
}

func (h *Hub) wayBack(w *way, to BackTo) error {
	at := slices.IndexFunc(w.now, func(t store.Terminal) bool { return t.ID == to.Terminal })
	if at < 0 {
		return errNotFound
	}
	turns, err := h.Result(to.Terminal)
	if err != nil {
		return err
	}
	i := slices.IndexFunc(turns, func(t result.Turn) bool { return t.ID == to.Turn })
	if i < 0 {
		return errors.New("this message is not in the conversation any more")
	}
	w.view.Ask, w.view.Turns = turns[i].Ask, len(turns)-i
	for _, t := range w.now[at+1:] {
		later, err := h.Result(t.ID)
		if err != nil {
			return err
		}
		w.view.Turns += len(later)
	}
	mark, since := w.known.markOf(to.Terminal, turns, i), turns[i].Start
	last := w.now[len(w.now)-1]
	agreed := last // now, if it is not known what it was then
	if mark != nil {
		agreed, since = mark.Lead, mark.At
	}
	switch {
	case i > 0:
		w.next, w.fork = slices.Clone(w.now[:at+1]), to.Turn
	case at > 0: // the agent before goes on, which has all that is needed
		w.next = slices.Clone(w.now[:at])
	default:
		t := w.now[0]
		t.Fresh, t.SessionID, t.Prompt, t.Until, t.Forks, t.Dirs = true, "", "", "", nil, nil
		w.next = []store.Terminal{t}
	}
	t := &w.next[len(w.next)-1]
	t.Plan, t.PlanAt, t.PlanState, t.PlanNote, t.PlanReply = agreed.Plan, agreed.PlanAt, agreed.PlanState, agreed.PlanNote, agreed.PlanReply
	t.Parts, t.Proposal = agreed.Parts, agreed.Proposal
	t.Brief, t.BriefAt, t.DoneWhen = agreed.Brief, agreed.BriefAt, agreed.DoneWhen
	t.Record, t.RecordAt, t.Seen = agreed.Record, agreed.RecordAt, agreed.Seen
	t.Planning, t.Planned = agreed.Planning, agreed.Planned
	if t.PlanState == "pending" {
		dropProposal(t)
	}
	if isLead(last) {
		t.Log, t.Decides, t.AutoModel = last.Log, last.Decides, last.AutoModel
	}
	t.Log = upTo(t.Log, since, func(e store.Event) time.Time { return e.At })
	t.Asides = upTo(t.Asides, since, func(a store.Aside) time.Time { return a.At })
	t.Queued = nil
	for _, m := range w.known.Marks {
		if m.At.Before(since) {
			w.marks = append(w.marks, m)
		}
	}
	switch {
	case w.home.Main:
		w.noFiles = "it works in your folder itself"
	case mark == nil || len(mark.Places) == 0:
		w.noFiles = "they were not kept before this message"
	default:
		w.places = maps.Clone(mark.Places)
		for _, p := range h.places(w.home.ID) {
			if _, ok := w.places[p.ID]; ok {
				continue
			}
			// It came to the conversation later, and nobody has changed it before.
			for _, m := range w.known.Marks {
				if first, ok := m.Places[p.ID]; ok {
					w.places[p.ID] = first
					break
				}
			}
			if _, ok := w.places[p.ID]; !ok {
				w.places, w.noFiles = nil, "they were not kept before this message"
				break
			}
		}
	}
	return nil
}

func upTo[T any](list []T, end time.Time, at func(T) time.Time) (out []T) {
	for _, x := range list {
		if at(x).Before(end) {
			out = append(out, x)
		}
	}
	return
}

// wayForth is how what was put away comes back.
func (h *Hub) wayForth(w *way) error {
	s := w.known.Shelf
	if s == nil {
		return errors.New("there is nothing to bring back")
	}
	w.next, w.places, w.marks = slices.Clone(s.Terminals), s.Places, s.Marks
	there := map[string]bool{}
	for _, t := range w.next {
		turns, err := h.raw(t, w.known)
		if err != nil {
			return err
		}
		if len(turns) == 0 && !t.Fresh {
			return errors.New("the earlier conversation is not there any more")
		}
		for _, x := range turns {
			there[turnKey(t.ID, x.ID, x.Start)] = true
		}
	}
	for _, t := range w.now {
		turns, err := h.Result(t.ID)
		if err != nil {
			return err
		}
		for _, x := range turns {
			if !there[turnKey(t.ID, x.ID, x.Start)] {
				w.view.Turns++
			}
		}
	}
	if s.Places == nil {
		w.noFiles = "they did not go back"
	}
	return nil
}

func turnKey(terminal, id string, start time.Time) string {
	return terminal + " " + id + " " + strconv.FormatInt(start.UnixNano(), 10)
}

// Back tells what it would mean to go back to before a request.
func (h *Hub) Back(id, terminal, turn string) (BackView, error) {
	w, err := h.findWay(id, BackTo{Terminal: terminal, Turn: turn})
	if err != nil {
		return BackView{}, err
	}
	for _, p := range h.places(id) {
		if to, ok := w.places[p.ID]; ok {
			files, err := gitx.Unlike(p.Path, to.Commit)
			if err != nil {
				return BackView{}, err
			}
			w.view.Files += len(files)
		}
	}
	return w.view, nil
}

// GoBack brings a conversation to where it was before a request, or undoes that.
func (h *Hub) GoBack(id string, to BackTo) error {
	h.chatMu.Lock()
	defer h.chatMu.Unlock()
	w, err := h.findWay(id, to)
	if err != nil {
		return err
	}
	files := w.places != nil && (to.Files || to.Turn == "")
	switch {
	case w.view.Working && !to.Stop:
		return errStillWorks
	case to.Files && to.Turn != "" && !files:
		return errors.New("the files cannot go back, " + w.noFiles)
	case files && w.view.Applied && !to.Undo:
		return errApplied
	}
	defer h.changed()
	defer h.rewinds(w.now)()
	h.halt(w.now)
	for range 100 { // what was applied, the latest first
		if w, err = h.findWayAgain(id, to); err != nil {
			return err
		}
		if !files || !w.view.Applied {
			break
		}
		if err := h.UndoAll(id); err != nil {
			return err
		}
	}
	return h.goBack(w, to, files)
}

// rewinds keeps others from the agents until the function it returns is called.
func (h *Hub) rewinds(all []store.Terminal) func() {
	h.mu.Lock()
	for _, t := range all {
		h.besides.rewinding[t.ID] = true
	}
	h.mu.Unlock()
	h.changed()
	return func() {
		h.mu.Lock()
		for _, t := range all {
			delete(h.besides.rewinding, t.ID)
			delete(h.besides.opened, t.ID)
		}
		h.mu.Unlock()
	}
}

// findWayAgain is for when it is us who are in the way.
func (h *Hub) findWayAgain(id string, to BackTo) (*way, error) {
	h.mu.Lock()
	was := maps.Clone(h.besides.rewinding)
	for _, t := range h.talkers(id) {
		delete(h.besides.rewinding, t.ID)
	}
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		maps.Copy(h.besides.rewinding, was)
		h.mu.Unlock()
	}()
	return h.findWay(id, to)
}

// halt lets agents write down what they were doing, and ends them.
func (h *Hub) halt(all []store.Terminal) {
	var ids []string
	for _, t := range all {
		ids = append(ids, t.ID)
		s, err := h.session(t.ID)
		if x, ok := h.view(t.ID); err != nil || !ok || !x.Running || x.Status.State != status.Working && x.Status.State != status.Blocked || s.Interrupt() != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(h.checks, 5*time.Second)
		h.until(ctx, func() bool {
			x, ok := h.view(t.ID)
			return !ok || !x.Running || x.Status.State != status.Working
		})
		cancel()
		h.Result(t.ID)
	}
	h.stopSessions(ids)
}

func (h *Hub) goBack(w *way, to BackTo, files bool) (err error) {
	id := w.home.ID
	s := &shelf{ID: store.NewID(), Turns: w.view.Turns, Marks: w.known.Marks}
	for _, t := range w.now {
		if t, err = h.terminal(t.ID); err != nil { // its session may have been found only now
			return err
		}
		t.Queued = nil
		s.Terminals = append(s.Terminals, h.pinned(t))
	}
	before, err := h.spentIn(s.Terminals, w.known)
	if err != nil {
		return err
	}
	if files {
		if s.Places, err = h.markPlaces(id, s.ID, 2*time.Minute); err != nil {
			return err
		}
	}
	done := false
	made := "" // a conversation that nobody needs if this fails
	defer func() {
		if !done {
			h.dropMark(s.ID, s.Places)
			result.Forget(made)
		}
	}()
	if w.fork != "" {
		last := &w.next[len(w.next)-1]
		last.SessionID = s.Terminals[len(w.next)-1].SessionID
		if to.Text {
			last.Until = w.fork
		} else {
			ctx, cancel := context.WithTimeout(h.checks, 2*time.Minute)
			next, err := h.forkBefore(ctx, *last, w.fork)
			cancel()
			if err != nil {
				return errFork{h.agents.Get(last.Agent).Name, err}
			}
			if *last = next; last.Agent == "claude" {
				made = last.SessionID
			}
		}
	}
	after, err := h.spentIn(w.next, w.known)
	if err != nil {
		return err
	}
	s.Spent = without(before, after)

	next := history{Marks: w.marks, Shelf: s, Spent: w.known.Spent, Undone: w.known.Undone}
	old := w.known.Shelf
	if to.Turn != "" && old != nil {
		next.Spent = append(slices.Clip(next.Spent), old.Spent...) // it cannot come back any more
	}
	if files {
		s.Then = w.places
		if err := h.marks.begin(id, going{s.ID, s.Places, next}); err != nil {
			return err
		}
		defer h.marks.end(id)
		if err := h.turnBack(w.places, next.Undone); err != nil {
			return errors.Join(err, h.turnBack(s.Places, nil))
		}
	}
	rewound := &store.Rewound{At: time.Now(), Turns: s.Turns, Files: files}
	s.At = rewound.At
	if to.Turn == "" && s.Turns == 0 && h.unchanged(s, old) {
		next.Shelf, rewound = nil, nil // the user has only changed their mind
	}
	err = h.store.Update(func(d *store.Data) error {
		at := slices.IndexFunc(d.Terminals, func(t *store.Terminal) bool { return talksIn(t, id) })
		if at < 0 {
			return errNotFound
		}
		rest := store.Remove(d.Terminals, func(t *store.Terminal) bool { return talksIn(t, id) })
		var here []*store.Terminal
		for _, t := range w.next {
			here = append(here, &t)
		}
		d.Terminals = slices.Insert(rest, min(at, len(rest)), here...)
		for _, x := range d.Workspaces {
			if x.ID == id {
				x.Rewound, x.Back = rewound, s.ID
			}
			if files && (x.ID == id || x.With == id) {
				x.Check = nil
			}
		}
		return nil
	})
	if err != nil {
		if files {
			err = errors.Join(err, h.turnBack(s.Places, nil))
		}
		return err
	}
	done = true
	h.settle(id, next, old, s.ID, s.Places)
	h.freshen(append(slices.Clone(w.now), w.next...))
	return nil
}

// pinned is an agent that has ended, with the id of its conversation even if it
// has said nothing in it. Else that is not told from the one that comes next.
func (h *Hub) pinned(t store.Terminal) store.Terminal {
	if t.SessionID != "" || !result.Supported(t.Agent) {
		return t
	}
	t.SessionID = "-"
	if w, _, err := h.workspace(t.WorkspaceID); err == nil {
		if _, id, err := result.Read(result.Query{Agent: t.Agent, Dir: w.Path, Since: t.StartedAt, Now: true}); err == nil && id != "" {
			t.SessionID = id
		}
	}
	return t
}

// spentIn lists all requests in the transcripts of terminals.
func (h *Hub) spentIn(all []store.Terminal, known history) (out []spentTurn, err error) {
	for _, t := range all {
		turns, err := h.raw(t, known)
		if err != nil {
			return nil, err
		}
		for _, x := range turns {
			out = append(out, spentOn(t, x))
		}
	}
	return
}

func without(all, some []spentTurn) (out []spentTurn) {
	key := func(x spentTurn) string { return turnKey(x.From, x.ID, x.Start) }
	there := map[string]bool{}
	for _, x := range some {
		there[key(x)] = true
	}
	return append(out, slices.DeleteFunc(slices.Clone(all), func(x spentTurn) bool { return there[key(x)] })...)
}

func talksIn(t *store.Terminal, workspaceID string) bool {
	return t.WorkspaceID == workspaceID && t.Parent == "" && t.Agent != agent.Shell
}

// unchanged tells whether the files are still as they were right after the user
// went back.
func (h *Hub) unchanged(s, old *shelf) bool {
	for id, p := range s.Places {
		w, _, err := h.workspace(id)
		if err != nil {
			return false
		}
		if files, err := gitx.Changed(w.Path, old.Then[id].Commit, p.Commit); err != nil || len(files) > 0 {
			return false
		}
	}
	return true
}

// settle writes down what the history of a conversation is now, and lets go of
// what nothing in it needs any more. places were marked for that, called name.
func (h *Hub) settle(id string, next history, old *shelf, name string, places map[string]place) {
	was := h.marks.of(id)
	if err := h.marks.edit(id, func(x *history) { *x = next }); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: it was not noted that a conversation went back:", err)
		return
	}
	needed := map[string]bool{}
	keep := slices.Clone(next.Marks)
	if next.Shelf != nil {
		needed[next.Shelf.ID], keep = true, append(keep, next.Shelf.Marks...)
	}
	for _, m := range keep {
		needed[m.ID] = true
	}
	all := append(slices.Clone(was.Marks), &Mark{ID: name, Places: places})
	if old != nil {
		all = append(all, old.Marks...)
		all = append(all, &Mark{ID: old.ID, Places: old.Places})
	}
	for _, m := range all {
		if !needed[m.ID] {
			needed[m.ID] = true // that is, done
			h.dropMark(m.ID, m.Places)
		}
	}
	if old != nil {
		gone := *old
		gone.Terminals = slices.DeleteFunc(slices.Clone(old.Terminals), func(t store.Terminal) bool {
			return next.Shelf != nil && slices.ContainsFunc(next.Shelf.Terminals, func(x store.Terminal) bool { return x.ID == t.ID })
		})
		h.forgetShelved(id, &gone)
	}
	for at, p := range places { // of others, which were marked in case this fails
		if next.Shelf != nil && next.Shelf.ID == name && next.Shelf.Places[at].Commit == "" {
			h.dropMark(name, map[string]place{at: p})
		}
	}
}

// freshen forgets what was known of the latest turn of agents, and looks again.
func (h *Hub) freshen(all []store.Terminal) {
	h.mu.Lock()
	for _, t := range all {
		delete(h.unread, t.ID)
		delete(h.lastSeen, t.ID)
		delete(h.answers, t.ID)
		delete(h.halted, t.ID)
		delete(h.failed, t.ID)
		delete(h.stuck, t.ID)
		delete(h.besides.contexts, t.ID)
		delete(h.besides.spent, t.ID)
	}
	h.mu.Unlock()
	for _, t := range all {
		if t.Agent == "antigravity" {
			h.tokens.rewound(t.ID)
		}
		h.Result(t.ID)
	}
}

// turnBack makes copies what they were in marks.
func (h *Hub) turnBack(places map[string]place, undone []undone) error {
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	return h.turnBackNow(places, undone)
}

// turnBackNow is for who holds teamMu.
func (h *Hub) turnBackNow(places map[string]place, undone []undone) error {
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	for _, id := range slices.Sorted(maps.Keys(places)) {
		p := places[id]
		w, _, err := h.workspace(id)
		if err != nil {
			return err
		}
		if err := gitx.GoBack(w.Path, p.Commit, p.Branch); err != nil {
			return err
		}
		if w.Parent != "" {
			err := h.editWorkspace(id, func(w *store.Workspace) { w.From, w.Merged, w.Took = p.From, p.Merged, p.Took })
			if err != nil {
				return err
			}
		}
		// What was applied then and taken back since is here again. The project
		// must not take that out once more when it is brought up to date.
		for _, u := range undone {
			still := slices.ContainsFunc(w.Applied, func(a store.Applied) bool { return a.At.Equal(u.Applied) })
			if u.Place != id || u.Again == "" || still || !hasTime(p.Applied, u.Applied) {
				continue
			}
			err := gitx.Save(w.Path)
			if err == nil {
				err = gitx.Follow(w.Path, u.Again)
			}
			if err != nil { // the same as in Undo
				fmt.Fprintln(os.Stderr, "tengen: the copy did not follow what was taken back:", err)
			}
		}
	}
	return nil
}

// forkBefore returns a terminal that goes on in a copy of its conversation,
// which ends before a request. It looks whether that is right.
func (h *Hub) forkBefore(ctx context.Context, t store.Terminal, before string) (store.Terminal, error) {
	turns, err := h.readTurns(t)
	if err != nil {
		return t, err
	}
	turns = slices.DeleteFunc(turns, func(x result.Turn) bool { return x.Gone })
	i := slices.IndexFunc(turns, func(x result.Turn) bool { return x.ID == before })
	if i < 1 {
		return t, errors.New("this message is not in the conversation any more")
	}
	next := t
	next.Until = ""
	switch t.Agent {
	case "claude":
		next.SessionID = agent.NewSession()
		err = result.ForkClaude(t.SessionID, before, next.SessionID)
	case "codex":
		w, _, e := h.workspace(t.WorkspaceID)
		if e != nil {
			return t, e
		}
		env, e := h.agents.WithAccount(h.withPrograms(cleanEnv(os.Environ())), t.Agent, t.Account)
		if e != nil {
			return t, e
		}
		next.SessionID, err = h.agents.ForkCodex(ctx, t.SessionID, before, w.Path, env)
	case "antigravity":
		next.SessionID, err = h.forkAgy(ctx, t, turns[i:])
		if err == nil {
			n, _ := strconv.Atoi(before)
			next.Forks = append(slices.Clip(t.Forks), result.Fork{Session: next.SessionID, From: t.SessionID, Before: n})
		}
	default:
		err = errors.New("it has no way for that")
	}
	if err != nil {
		return t, err
	}
	got, err := h.readTurns(next)
	if err == nil {
		got = slices.DeleteFunc(got, func(x result.Turn) bool { return x.Gone })
		if !slices.EqualFunc(got, turns[:i], func(a, b result.Turn) bool { return a.ID == b.ID && a.Ask == b.Ask }) {
			err = fmt.Errorf("its copy has %d messages instead of %d", len(got), i)
		}
	}
	if err != nil && t.Agent == "claude" {
		result.Forget(next.SessionID)
	}
	return next, err
}

// forkAgy opens Antigravity for a moment, because only its own commands can do it.
func (h *Hub) forkAgy(ctx context.Context, t store.Terminal, away []result.Turn) (string, error) {
	defer h.stopSessions([]string{t.ID})
	h.startMu.Lock()
	t.Prompt = ""
	err := h.relaunch(t, true)
	h.startMu.Unlock()
	if err != nil {
		return "", err
	}
	s, err := h.session(t.ID)
	if err != nil {
		return "", err
	}
	if err := s.Settle(30 * time.Second); err != nil {
		return "", err
	}
	var said []string
	for _, x := range away {
		said = append(said, x.Ask)
	}
	opened := func() string {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.besides.opened[t.ID]
	}
	if err := s.ForkBefore(ctx, said, func() bool { return opened() != "" }); err != nil {
		return "", err
	}
	return opened(), nil
}

// beginAgain sends the first message of a conversation in which the user has
// gone back to before the first one.
func (h *Hub) beginAgain(t store.Terminal, m store.Message, planning bool) error {
	w, repo, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return err
	}
	h.mark(t)
	was := t
	t.Agent, t.Model, t.Planning, t.Planned, t.Prompt = m.Agent, m.Model, planning, planning, m.Text
	t.Fresh, t.StartedAt, t.SessionID, t.Account, t.Command = false, time.Now(), "", h.agents.Account(m.Agent), ourName
	t.Briefed = len(h.Tools(t)) > 0
	_, t.Recalled = h.past(t, w, repo)
	if h.agents.PicksSession(t.Agent) {
		t.SessionID = agent.NewSession()
	}
	keep := func(x store.Terminal) error {
		return h.editTerminal(t.ID, func(t *store.Terminal) { *t = x })
	}
	if err := keep(t); err != nil {
		return err
	}
	if err := h.relaunch(t, false); err != nil {
		return errors.Join(err, keep(was))
	}
	return nil
}

// endRewinds puts right what was interrupted when Tengen ended.
func (h *Hub) endRewinds() {
	for id, g := range h.marks.stopped() {
		w, _, err := h.workspace(id)
		if err == nil && w.Back == g.ID {
			next := g.Next
			if w.Rewound == nil {
				next.Shelf = nil
			}
			h.settle(id, next, h.marks.of(id).Shelf, g.ID, g.Before)
		} else if err == nil {
			if err := h.turnBack(g.Before, nil); err != nil {
				fmt.Fprintln(os.Stderr, "tengen: files are half gone back:", err)
				continue
			}
			h.dropMark(g.ID, g.Before)
		}
		h.marks.end(id)
	}
}
