package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// Before every message of the user, Tengen marks how things are: the files,
// the place in the conversation, and what a lead has agreed on. With that the
// user can go back to before the message, see rewind.go. All of it is in a file
// for each conversation, beside the main one, which is written all the time.

// markLimit is how long a message waits until the files are marked.
var markLimit = 10 * time.Second

// history is what is kept of a conversation. What is in it is never changed,
// only replaced.
type history struct {
	Marks []*Mark `json:"marks"`
	Shelf *shelf  `json:"shelf,omitempty"`
	// Spent is what was put away and cannot come back. It was paid for.
	Spent  []spentTurn `json:"spent,omitempty"`
	Undone []undone    `json:"undone,omitempty"`
}

// Mark is how things were before a message.
type Mark struct {
	ID       string           `json:"id"`
	At       time.Time        `json:"at"`
	Terminal string           `json:"terminal"`
	After    string           `json:"after,omitempty"`  // the last request before, empty if it was the first one
	Lead     store.Terminal   `json:"lead"`             // the one the user talks to, without what is long
	Places   map[string]place `json:"places,omitempty"` // by workspace; nil if the files could not be marked
	// All helpers below it, and what it had not read yet from them.
	Crew []member `json:"crew,omitempty"`
	News []string `json:"news,omitempty"`
	// Not a message but a moment in the work of a team: "done" when Helper has
	// handed over, "merge" when the lead has its files.
	Kind   string `json:"kind,omitempty"`
	Helper string `json:"helper,omitempty"`
	// Ask is the request that a helper begins with, or in the midst of which a
	// lead was. Said is what others told it about that until then.
	Ask  string   `json:"ask,omitempty"`
	Said []string `json:"said,omitempty"`
}

// member is how a helper was at a moment. One that was at work is as it was when
// it began with that, because this is where it has to begin again.
type member struct {
	Helper store.Terminal `json:"helper"`
	After  string         `json:"after,omitempty"` // see Mark
	News   []string       `json:"news,omitempty"`
	Works  bool           `json:"works,omitempty"`
	Since  time.Time      `json:"since,omitzero"` // when it began
	Ask    string         `json:"ask,omitempty"`
	Said   []string       `json:"said,omitempty"`
}

// maxNodes is how many moments of a team are kept beside the messages.
const maxNodes = 100

// slim leaves out what is long, and what is not part of how an agent was.
func slim(t store.Terminal) store.Terminal {
	t.Prompt, t.Log, t.Asides, t.News, t.Queued = "", nil, nil, nil, nil
	return t
}

// place is the state of one copy of the files.
type place struct {
	Commit  string      `json:"commit"` // see gitx.Mark
	Branch  string      `json:"branch,omitempty"`
	Applied []time.Time `json:"applied,omitempty"`
	// Of the copy of a helper, see store.Workspace.
	From   string       `json:"from,omitempty"`
	Merged string       `json:"merged,omitempty"`
	Took   []store.Took `json:"took,omitempty"`
}

// shelf has a whole conversation as it was before the user went back, or
// before they undid that.
type shelf struct {
	ID        string           `json:"id"`
	At        time.Time        `json:"at"`
	Turns     int              `json:"turns"`
	Terminals []store.Terminal `json:"terminals"`
	Places    map[string]place `json:"places,omitempty"` // nil if the files stay
	Then      map[string]place `json:"then,omitempty"`   // the files right after going back
	Marks     []*Mark          `json:"marks"`
	Spent     []spentTurn      `json:"spent"` // what is not in the conversation now
	// The last request of each, because the same conversation may go on.
	Ends map[string]string `json:"ends,omitempty"`
	// All helpers that a team had, and what was known of each copy that is still
	// in use, see teamback.go. Who was at work owes an answer.
	Crew   []store.Terminal   `json:"crew,omitempty"`
	Copies []store.Workspace  `json:"copies,omitempty"`
	Known  map[string]history `json:"known,omitempty"`
	// Of a helper that does a piece again, see redo.go, Crew has only the helpers
	// of its own that it had for that. Again is the commit with which its lead has
	// the earlier result again, if it had taken that over, and Took what the lead
	// got from this shelf when the present state came back, and gives up in return.
	Again string       `json:"again,omitempty"`
	Took  []store.Took `json:"took,omitempty"`
}

// spentTurn is a request that is not in the conversation any more.
type spentTurn struct {
	ID       string           `json:"id"`
	From     string           `json:"from"` // the terminal
	Agent    string           `json:"agent,omitempty"`
	Model    string           `json:"model,omitempty"`
	Start    time.Time        `json:"start"`
	End      time.Time        `json:"end"`
	Tokens   *result.Tokens   `json:"tokens,omitempty"`
	Requests []result.Request `json:"requests,omitempty"`
}

func spentOn(t store.Terminal, x result.Turn) spentTurn {
	return spentTurn{x.ID, t.ID, t.Agent, x.Model, x.Start, x.End, x.Tokens, x.Requests}
}

// undone remembers what was applied and taken back: Again is the commit with
// which a copy keeps it nevertheless, see gitx.Undo.
type undone struct {
	Place   string    `json:"place"`
	Applied time.Time `json:"applied"`
	Again   string    `json:"again"`
}

type marks struct {
	dir string
	mu  sync.Mutex
	by  map[string]*history // by the workspace of the conversation

	mended chan struct{} // closed when what was interrupted is right again; nil if nothing was
}

func (m *marks) path(id string) string { return filepath.Join(m.dir, id+".json") }

func (m *marks) of(id string) history {
	m.mu.Lock()
	defer m.mu.Unlock()
	x, err := m.load(id)
	if err != nil {
		return history{}
	}
	return *x
}

func (m *marks) load(id string) (*history, error) {
	if x := m.by[id]; x != nil {
		return x, nil
	}
	x := &history{}
	raw, err := os.ReadFile(m.path(id))
	if err == nil {
		err = json.Unmarshal(raw, x)
	} else if os.IsNotExist(err) {
		err = nil
	}
	if err != nil {
		return nil, err
	}
	m.by[id] = x
	return x, nil
}

// edit changes a history. f gets a copy, whose lists must be replaced and not
// written into.
func (m *marks) edit(id string, f func(*history)) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	old, err := m.load(id)
	if err != nil {
		return err
	}
	x := *old
	x.Marks, x.Spent, x.Undone = slices.Clip(x.Marks), slices.Clip(x.Spent), slices.Clip(x.Undone)
	f(&x)
	raw, err := json.Marshal(x)
	if err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(m.dir, 0o700), store.WriteFile(m.path(id), raw)); err != nil {
		return err
	}
	m.by[id] = &x
	return nil
}

func (m *marks) forget(id string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.by, id)
	os.Remove(m.path(id))
	os.Remove(m.path(id) + ".going")
}

// mark is called right before a message of the user begins a new turn. It never
// keeps the message from being sent: the user cannot go back to there then.
func (h *Hub) mark(t store.Terminal) {
	if t.Parent == "" {
		h.teamMu.Lock()
		defer h.teamMu.Unlock()
		h.markPiece(t, "")
	}
}

// markPiece does so for a helper as well, before it begins with something. The
// caller holds teamMu.
func (h *Hub) markPiece(t store.Terminal, ask string, said ...string) {
	if !result.Supported(t.Agent) {
		return
	}
	m := &Mark{ID: store.NewID(), Terminal: t.ID, Lead: slim(t), Ask: ask, Said: said}
	if _, err := h.terminal(t.ID); err == nil { // else it is only being opened
		turns, err := h.present(t)
		if err != nil {
			return
		}
		if n := len(turns); n > 0 {
			m.After = turns[n-1].ID
		}
	}
	h.keepMark(m, t.WorkspaceID)
}

// present lists the requests in the transcript of an agent that still count.
func (h *Hub) present(t store.Terminal) (out []result.Turn, err error) {
	turns, err := h.readTurns(t)
	for _, x := range turns {
		if x.ID == t.Until && x.ID != "" {
			break
		}
		if !x.Gone {
			out = append(out, x)
		}
	}
	return
}

func (h *Hub) keepMark(m *Mark, workspaceID string) error {
	end := time.Now().Add(markLimit)
	var err error
	if m.Places, err = h.markPlaces(workspaceID, m.ID, markLimit); err == nil && m.Places != nil {
		if err = h.markCrew(m, m.Terminal, end); err != nil {
			h.dropMark(m.ID, m.Places)
			m.Places, m.Crew = nil, nil
		}
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tengen: the files were not marked:", err)
	}
	if m.Kind != "" && m.Places == nil {
		return errUnknown // so it is good for nothing
	}
	h.crew.mu.Lock()
	m.News = append(slices.Clone(h.crew.news[m.Terminal]), m.News...)
	h.crew.mu.Unlock()
	m.At = time.Now()
	err = h.marks.edit(workspaceID, func(x *history) { x.Marks = append(x.Marks, m) })
	if err != nil {
		fmt.Fprintln(os.Stderr, "tengen: a message was not marked:", err)
	}
	return err
}

// markCrew adds to a mark all helpers below an agent.
func (h *Hub) markCrew(m *Mark, id string, end time.Time) error {
	for _, t := range h.helpers(id) {
		w, _, err := h.workspace(t.WorkspaceID)
		if err != nil {
			return err
		}
		if t.ID != m.Helper && h.isActive(t.ID) {
			all := h.marks.of(w.ID).Marks
			if len(all) == 0 || all[len(all)-1].Terminal != t.ID || all[len(all)-1].Places == nil {
				return errUnknown
			}
			p := all[len(all)-1]
			for at, x := range p.Places {
				if err := gitx.Keep(w.Path, at+"/"+m.ID, x.Commit); err != nil {
					return err
				}
				m.Places[at] = x
			}
			m.Crew = append(m.Crew, member{Helper: p.Lead, After: p.After, News: p.News, Works: true, Since: p.At, Ask: p.Ask, Said: p.Said})
			m.Crew = append(m.Crew, p.Crew...)
			continue
		}
		if !result.Supported(t.Agent) {
			return errUnknown
		}
		turns, err := h.present(t)
		if err != nil {
			return err
		}
		if t, err = h.terminal(t.ID); err != nil { // with the conversation that was found
			return err
		}
		x := member{Helper: slim(t)}
		if n := len(turns); n > 0 {
			x.After = turns[n-1].ID
		}
		h.crew.mu.Lock()
		x.News = slices.Clone(h.crew.news[t.ID])
		h.crew.mu.Unlock()
		m.Crew = append(m.Crew, x)
		if w.Parent != "" {
			if m.Places[w.ID], err = h.markPlace(w, m.ID, time.Until(end)); err != nil {
				return err
			}
		}
		if err := h.markCrew(m, t.ID, end); err != nil {
			return err
		}
	}
	return nil
}

// markNode keeps a moment in the work of a team, right after it was noted. news
// is what the lead is about to hear of that. The caller holds teamMu.
func (h *Hub) markNode(kind, lead, id string, news ...string) {
	t, err := h.terminal(lead)
	if err != nil || t.Parent != "" || !isLead(t) || !result.Supported(t.Agent) {
		return
	}
	turns, err := h.present(t)
	if err != nil {
		return
	}
	m := &Mark{ID: store.NewID(), Terminal: t.ID, Lead: slim(t), Kind: kind, Helper: id, News: news}
	n := len(turns)
	if x, ok := h.view(lead); ok && x.Running && (x.Status.State == status.Working || x.Status.State == status.Blocked) {
		if n--; n < 0 || turns[n].Answer != "" && !turns[n].Unfinished && !turns[n].Between {
			return // what it is at work on is not in its transcript yet
		}
		m.Ask = turns[n].Ask
		for _, s := range turns[n].Steps {
			if s.Kind == "you" {
				m.Said = append(m.Said, s.Text)
			}
		}
	}
	if n > 0 {
		m.After = turns[n-1].ID
	}
	if h.keepMark(m, t.WorkspaceID) != nil {
		return
	}
	var old *Mark
	h.marks.edit(t.WorkspaceID, func(x *history) {
		n, first := 0, -1
		for i, m := range x.Marks {
			if m.Kind != "" {
				if n++; first < 0 {
					first = i
				}
			}
		}
		if n > maxNodes {
			if x.Shelf == nil { // else it may need this one, see settle
				old = x.Marks[first]
			}
			x.Marks = slices.Delete(slices.Clone(x.Marks), first, first+1)
		}
	})
	if old != nil {
		h.dropMark(old.ID, old.Places)
	}
	h.editTerminal(lead, func(t *store.Terminal) {
		for i := range slices.Backward(t.Log) {
			if e := &t.Log[i]; e.Kind == kind && e.Helper == id {
				e.Mark = m.ID
				return
			}
		}
	})
}

// markPlaces keeps the files of a conversation, in all its copies or in none.
func (h *Hub) markPlaces(id, name string, limit time.Duration) (map[string]place, error) {
	end, out := time.Now().Add(limit), map[string]place{}
	for _, w := range h.places(id) {
		if w.Main {
			return nil, nil // the folder of the user is not ours to turn back
		}
		p, err := h.markPlace(w, name, time.Until(end))
		if err != nil {
			h.dropMark(name, out)
			return nil, err
		}
		out[w.ID] = p
	}
	return out, nil
}

func (h *Hub) markPlace(w store.Workspace, name string, limit time.Duration) (place, error) {
	commit, err := gitx.Mark(w.Path, w.ID+"/"+name, limit)
	if err != nil {
		return place{}, err
	}
	p := place{Commit: commit, Branch: gitx.CurrentBranch(w.Path), From: w.From, Merged: w.Merged, Took: w.Took}
	for _, a := range w.Applied {
		p.Applied = append(p.Applied, a.At)
	}
	return p, nil
}

func (h *Hub) dropMark(name string, places map[string]place) {
	for id := range places {
		if _, repo, err := h.workspace(id); err == nil {
			gitx.DropMarks(h.gitDir(repo), id+"/"+name)
		}
	}
}

// holds is what histories need: marks, by workspace and name, and shelves.
type holds struct {
	marks   map[[2]string]place
	shelves map[string]*shelf
	of      map[string]string // the workspace whose shelf it is
}

func newHolds() holds {
	return holds{map[[2]string]place{}, map[string]*shelf{}, map[string]string{}}
}

func (x holds) places(name string, places map[string]place) {
	for id, p := range places {
		x.marks[[2]string{id, name}] = p
	}
}

func (x holds) add(id string, y history) {
	for _, m := range y.Marks {
		x.places(m.ID, m.Places)
	}
	if s := y.Shelf; s != nil {
		x.shelves[s.ID], x.of[s.ID] = s, id
		x.places(s.ID, s.Places)
		x.add(id, history{Marks: s.Marks})
		for id, y := range s.Known {
			x.add(id, y)
		}
	}
}

// shelved lists the terminals and copies on all shelves.
func (x holds) shelved() map[string]bool {
	out := map[string]bool{}
	for _, s := range x.shelves {
		for _, t := range slices.Concat(s.Terminals, s.Crew) {
			out[t.ID] = true
		}
		for _, w := range s.Copies {
			out[w.ID] = true
		}
	}
	return out
}

// family is what a whole conversation holds, with the helpers of w.
func (h *Hub) family(w store.Workspace) holds {
	out := newHolds()
	for w.Parent != "" {
		up, _, err := h.workspace(w.Parent)
		if err != nil {
			break
		}
		w = up
	}
	for ids := []string{w.ID}; len(ids) > 0; ids = append(ids[1:], h.copies(ids[0])...) {
		out.add(ids[0], h.marks.of(ids[0]))
	}
	return out
}

// forgetMarks is for when a workspace is removed.
func (h *Hub) forgetMarks(w store.Workspace, repo store.Repo) {
	was := newHolds()
	was.add(w.ID, h.marks.of(w.ID))
	h.marks.forget(w.ID)
	needed := h.family(w).shelved()
	for id, s := range was.shelves {
		h.forgetShelved(was.of[id], s, needed)
	}
	gitx.DropMarks(h.gitDir(repo), w.ID+"/")
}

// forgetShelved drops what is known of terminals that only this shelf still has,
// and their copies of the files.
func (h *Hub) forgetShelved(workspaceID string, s *shelf, needed map[string]bool) {
	for _, t := range slices.Concat(s.Terminals, s.Crew) {
		if needed[t.ID] {
			continue
		}
		if _, err := h.terminal(t.ID); err != nil {
			h.tokens.forget(t.ID)
			h.feed.forget(t.ID)
			os.RemoveAll(h.looksOf(t.ID))
		}
	}
	for _, w := range s.Copies {
		if needed[w.ID] {
			continue
		}
		repo, err := h.repo(w.RepoID)
		if _, _, there := h.workspace(w.ID); there == nil || err != nil {
			continue
		}
		h.forgetMarks(w, repo)
		h.removeGuard(w.ID)
		h.repoMu.Lock()
		_, err = gitx.RemoveWorktree(h.gitDir(repo), w.Path, w.Branch, w.Base, true)
		gitx.DeleteBranch(h.gitDir(repo), w.Branch)
		h.repoMu.Unlock()
		if err != nil {
			fmt.Fprintln(os.Stderr, "tengen: the copy of a helper was not removed:", err)
		}
	}
	if s.Again != "" {
		if _, repo, err := h.workspace(workspaceID); err == nil {
			gitx.DropMarks(h.gitDir(repo), workspaceID+"/"+s.ID+againMark)
		}
	}
}

// apart takes what is not in a conversation any more out of the turns in its
// transcript. gone is all of that, with what was put away before, and spent
// what it took. The first terminal of a conversation, which always stays,
// answers for what terminals took that are put away themselves.
func (h *Hub) apart(t store.Terminal, turns []result.Turn) (kept []result.Turn, gone []spentTurn, spent *result.Tokens) {
	var x history
	first := true
	if t.Parent == "" && t.Agent != agent.Shell {
		x = h.marks.of(t.WorkspaceID)
		all := h.talkers(t.WorkspaceID)
		first = len(all) == 0 || all[0].ID == t.ID
	} else if h.hasCopy(t) {
		x = h.marks.of(t.WorkspaceID)
	}
	away := x.Spent
	if x.Shelf != nil {
		away = append(slices.Clip(away), x.Shelf.Spent...)
	}
	if t.Agent == "antigravity" {
		turns = h.spreadAgy(t, turns, away)
	}
	over := false
	for _, turn := range turns {
		over = over || t.Until != "" && turn.ID == t.Until
		if turn.Gone || over {
			g := spentOn(t, turn)
			g.Agent = ""
			gone = append(gone, g)
		} else {
			kept = append(kept, turn)
		}
	}
	if first {
		for _, g := range away {
			if g.Agent == t.Agent {
				g.Agent = ""
			}
			gone = append(gone, g)
		}
	}
	for _, g := range gone {
		spent = spent.Add(g.Tokens)
	}
	return
}

// spreadAgy tells which turn of Antigravity took what. Its numbers have only a
// time, so those that are put away have to be looked at as well.
func (h *Hub) spreadAgy(t store.Terminal, turns []result.Turn, away []spentTurn) []result.Turn {
	type mixed struct {
		result.Turn
		at int // in turns, or -1
	}
	var all []mixed
	for i, x := range turns {
		all = append(all, mixed{x, i})
	}
	for _, g := range away {
		if g.From == t.ID {
			all = append(all, mixed{result.Turn{Start: g.Start}, -1})
		}
	}
	slices.SortStableFunc(all, func(a, b mixed) int { return a.Start.Compare(b.Start) })
	list := make([]result.Turn, len(all))
	for i, x := range all {
		list[i] = x.Turn
	}
	result.Spread(list, h.tokens.of(t.ID))
	out := make([]result.Turn, len(turns))
	for i, x := range all {
		if x.at >= 0 {
			out[x.at] = list[i]
		}
	}
	return out
}

// before finds the mark that was made right before a request. Without a known
// place in the conversation the time would not be enough: the user can also have
// typed something in the terminal.
func (x history) before(terminal, after string, since, start time.Time) *Mark {
	for _, m := range slices.Backward(x.Marks) {
		if m.Kind == "" && m.Terminal == terminal && m.After == after && !m.At.Before(since) && !m.At.After(start.Add(2*time.Second)) {
			return m
		}
	}
	return nil
}

// markOf finds the mark for the i-th of the requests that a terminal shows.
func (x history) markOf(terminal string, turns []result.Turn, i int) *Mark {
	if i == 0 {
		return x.before(terminal, "", time.Time{}, turns[i].Start)
	}
	return x.before(terminal, turns[i-1].Last, turns[i-1].Start.Truncate(time.Second), turns[i].Start)
}

// showBack notes which requests of a conversation the user can go back to.
func (h *Hub) showBack(workspaceID string, talk []ChatTurn) {
	x := h.marks.of(workspaceID)
	talkers := map[string]bool{}
	for _, t := range h.talkers(workspaceID) {
		talkers[t.ID] = true
	}
	var turns []result.Turn
	for i := range talk {
		if i > 0 && talk[i-1].Terminal != talk[i].Terminal {
			turns = nil
		}
		turns = append(turns, talk[i].Turn)
		if talk[i].ID == "" || !talkers[talk[i].Terminal] {
			continue
		}
		talk[i].Back = "talk"
		if m := x.markOf(talk[i].Terminal, turns, len(turns)-1); m != nil && len(m.Places) > 0 {
			talk[i].Back = "files"
		}
	}
}

// going notes that files are being turned back, in case Tengen ends meanwhile.
type going struct {
	ID     string           `json:"id"` // that the workspace gets when all is done
	Before map[string]place `json:"before"`
	Next   history          `json:"next"`
	// Of a team: what is known of the copies of its helpers then, and who is only
	// there if all gets done.
	Crew map[string]history `json:"crew,omitempty"`
	Lent []string           `json:"lent,omitempty"`
}

func (m *marks) begin(id string, g going) error {
	raw, err := json.Marshal(g)
	if err != nil {
		return err
	}
	return errors.Join(os.MkdirAll(m.dir, 0o700), store.WriteFile(m.path(id)+".going", raw))
}

func (m *marks) end(id string) { os.Remove(m.path(id) + ".going") }

// stopped lists the conversations where that has happened.
func (m *marks) stopped() (out map[string]going) {
	paths, _ := filepath.Glob(filepath.Join(m.dir, "*.json.going"))
	for _, p := range paths {
		var g going
		if raw, err := os.ReadFile(p); err != nil || json.Unmarshal(raw, &g) != nil {
			continue
		}
		if out == nil {
			out = map[string]going{}
		}
		out[strings.TrimSuffix(filepath.Base(p), ".json.going")] = g
	}
	return
}
