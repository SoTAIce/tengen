package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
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

const (
	maxActive  = 4  // helpers of one lead at work at the same time
	maxWorking = 8  // the same for a whole task, with the helpers of helpers
	maxHelpers = 16 // copies of the files one task may cause
	maxLevels  = 4  // how deep helpers may nest
)

// wakeAfter is how long a lead may rest while there is news for it.
var wakeAfter = 4 * time.Second

const wakeText = "[Tengen] There is news from your helpers. Call wait to read it, then continue."

// userNewsText begins a request of its own: what the lead answered before stays
// as it is.
const userNewsText = "[Tengen] The user has talked to one of your helpers. Call wait to read what was said and what came of it. Then tell the user briefly in their language what changes, if anything."

// crew holds what is going on between leads and helpers right now. Keys are
// terminal ids.
type crew struct {
	mu      sync.Mutex
	news    map[string][]string // for a lead, not read yet
	reading map[string]int      // calls of a lead that wait for news
	waking  map[string]bool
	active  map[string]bool // helpers that owe their lead an answer
	asks    map[string]*question
	said    map[string][]string // by the user to a helper at work, which it may not have read yet
	guarded map[string]bool     // helpers whose lead decides
	judging map[string]*pending // permissions that helpers ask for now
	stopped map[string]bool     // helpers that their lead has stopped
	redoing map[string]bool     // helpers whose work is put away, so nobody is told how it ended
	spoken  map[string][]string // by the user to a lead that waits for its helpers
	starts  map[string]bool     // leads to start again for news, because the user is involved
	back    map[string]bool     // leads whose whole team goes back just now
	had     map[string][]string // names of helpers that a lead may start twice by mistake, by workspace
}

type question struct {
	text   string
	answer chan string // the sentence for the helper
}

func newCrew() *crew {
	return &crew{news: map[string][]string{}, reading: map[string]int{}, waking: map[string]bool{}, active: map[string]bool{}, asks: map[string]*question{}, said: map[string][]string{}, starts: map[string]bool{}, stopped: map[string]bool{}, redoing: map[string]bool{}, spoken: map[string][]string{}, judging: map[string]*pending{}, guarded: map[string]bool{}, back: map[string]bool{}, had: map[string][]string{}}
}

func (c *crew) question(id string) string {
	c.mu.Lock()
	defer c.mu.Unlock()
	if q := c.asks[id]; q != nil {
		return q.text
	}
	return ""
}

// note keeps what happens in a team, for the user to follow.
func (h *Hub) note(lead, helper, kind, text string) { h.noteWith(lead, helper, kind, text, "") }

func (h *Hub) noteWith(lead, helper, kind, text, with string) {
	h.mu.Lock()
	closing := h.closing
	h.mu.Unlock()
	if closing {
		return // helpers that end now were stopped by us, not by a failure
	}
	switch kind {
	case "you", "you-reply", "you-more", "redo", "answer": // the words of the user, which others are told
		text = cutAt(strings.TrimSpace(text), 20000)
	default:
		text = shorten(strings.Join(strings.Fields(text), " "), 400)
	}
	h.editTerminal(lead, func(t *store.Terminal) {
		t.Log = append(t.Log, store.Event{At: time.Now(), Kind: kind, Helper: helper, Text: text, With: with})
		if n := len(t.Log) - 300; n > 0 {
			t.Log = t.Log[n:]
		}
	})
	h.changed()
}

func isLead(t store.Terminal) bool { return len(t.Team) > 0 }

// role is what part t plays in a team, if any.
func (h *Hub) role(t store.Terminal) string {
	if p, err := h.terminal(t.Parent); err == nil && isLead(p) {
		return agent.Helper // who may lead helpers of its own as well
	}
	if isLead(t) {
		return agent.Lead
	}
	return ""
}

// crewOf lists all helpers below a terminal, at any depth.
func (h *Hub) crewOf(id string) (out []store.Terminal) {
	for _, t := range h.helpers(id) {
		out = append(append(out, t), h.crewOf(t.ID)...)
	}
	return
}

// top returns the lead that the user talks to.
func (h *Hub) top(t store.Terminal) store.Terminal {
	for t.Parent != "" {
		p, err := h.terminal(t.Parent)
		if err != nil {
			break
		}
		t = p
	}
	return t
}

// leading is true while a helper has to go on because of its own helpers.
func (h *Hub) leading(id string) bool {
	all := h.helpers(id)
	h.crew.mu.Lock()
	defer h.crew.mu.Unlock()
	if len(h.crew.news[id]) > 0 {
		return true
	}
	for _, t := range all {
		if h.crew.active[t.ID] {
			return true
		}
	}
	return false
}

// until calls ready after every change until it says so or ctx ends.
func (h *Hub) until(ctx context.Context, ready func() bool) error {
	changes, unsubscribe := h.subscribe()
	defer unsubscribe()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for !ready() {
		select {
		case <-changes:
		case <-tick.C:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	return nil
}

// ---- helpers ----

func (h *Hub) helpers(lead string) (out []store.Terminal) {
	h.store.View(func(d *store.Data) {
		for _, t := range d.Terminals {
			if t.Parent == lead {
				out = append(out, *t)
			}
		}
	})
	return
}

func (h *Hub) helper(lead, id string) (store.Terminal, error) {
	var names []string
	for _, t := range h.helpers(lead) {
		if t.ID == id {
			return t, nil
		}
		names = append(names, label(t))
	}
	return store.Terminal{}, fmt.Errorf("no helper %q, you have: %s", id, strings.Join(names, "; "))
}

func label(t store.Terminal) string { return t.ID + " (" + t.Agent + ", " + t.Name + ")" }

// goesBack tells whether the whole team of an agent goes back just now.
func (h *Hub) goesBack(t store.Terminal) bool {
	top := h.top(t).ID
	h.crew.mu.Lock()
	defer h.crew.mu.Unlock()
	return h.crew.back[top]
}

func (h *Hub) isActive(id string) bool {
	h.crew.mu.Lock()
	defer h.crew.mu.Unlock()
	return h.crew.active[id]
}

// claim marks a helper as busy. startMu of the crew is its lock, so two calls
// cannot both pass the limit.
func (h *Hub) claim(lead store.Terminal, id string) error {
	top := h.top(lead).ID
	all, everyone := h.helpers(lead.ID), h.crewOf(top)
	h.crew.mu.Lock()
	defer h.crew.mu.Unlock()
	if h.crew.back[top] {
		return errRewinding
	}
	busy := 0
	for _, t := range all {
		if h.crew.active[t.ID] {
			busy++
		}
	}
	if h.crew.active[id] {
		return errors.New("this helper is still working, wait for it first")
	}
	if busy >= maxActive {
		return fmt.Errorf("%d helpers are at work, wait for one of them first", busy)
	}
	busy = 0
	for _, t := range everyone {
		if h.crew.active[t.ID] {
			busy++
		}
	}
	if busy >= maxWorking {
		return fmt.Errorf("%d helpers are at work on this task, do this part yourself or try again later", busy)
	}
	h.crew.active[id] = true
	h.owes(true, id)
	return nil
}

// owes keeps which helpers have not answered yet, so that their lead can be told
// if Tengen ends before they do.
func (h *Hub) owes(on bool, ids ...string) {
	h.store.Update(func(d *store.Data) error {
		for _, t := range d.Terminals {
			if slices.Contains(ids, t.ID) {
				t.Owes = on
			}
		}
		return nil
	})
}

// setNews replaces what a lead has not read yet, here and in the store. The
// caller holds the lock of the crew.
func (h *Hub) setNews(lead string, news []string) {
	if h.crew.news[lead] = news; len(news) == 0 {
		delete(h.crew.news, lead)
	}
	h.editTerminal(lead, func(t *store.Terminal) { t.News = slices.Clone(news) })
}

const stoppedByUser = "The user has stopped it"

const interrupted = "Tengen was closed while it worked"

// recallNews takes up what was left when Tengen ended the last time.
func (h *Hub) recallNews() error {
	return h.store.Update(func(d *store.Data) error {
		for _, t := range d.Terminals {
			lead := store.Find(d.Terminals, func(x *store.Terminal) bool { return x.ID == t.Parent })
			if t.Owes && lead != nil {
				noteInterrupted(lead, *t, interrupted)
			}
			t.Owes = false
		}
		for _, t := range d.Terminals {
			if len(t.News) > 0 {
				h.crew.news[t.ID] = slices.Clone(t.News)
			}
		}
		return nil
	})
}

func noteInterrupted(lead *store.Terminal, t store.Terminal, why string) {
	lead.Log = append(slices.Clip(lead.Log), store.Event{At: time.Now(), Kind: "failed", Helper: t.ID, Text: why})
	lead.News = append(slices.Clip(lead.News), "Helper "+label(t)+" was interrupted: "+why+", so it has not answered. Its files are as it left them. Let it go on with message, or give the part to another one.")
}

// follow makes another terminal the lead of a team. What is under way goes on
// and is reported to the new one.
func (h *Hub) follow(from, to string) error {
	c := h.crew
	c.mu.Lock()
	defer c.mu.Unlock()
	err := h.store.Update(func(d *store.Data) error {
		for _, t := range d.Terminals {
			if t.Parent == from {
				t.Parent = to
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	if news := c.news[from]; len(news) > 0 {
		c.news[to] = news
		h.setNews(from, nil)
	}
	if c.starts[from] {
		c.starts[to] = true
		delete(c.starts, from)
	}
	return nil
}

func (h *Hub) release(id string) {
	h.crew.mu.Lock()
	delete(h.crew.active, id)
	delete(h.crew.asks, id)
	delete(h.crew.said, id)
	h.owes(false, id)
	h.crew.mu.Unlock()
}

func (h *Hub) startHelper(lead store.Terminal, a ToolArgs) (string, error) {
	if lead.PlanFirst && lead.PlanState != "approved" {
		return "", errors.New("submit a plan first and wait until the user approves it")
	}
	if a.Task == "" {
		return "", errors.New("describe the task")
	}
	number, member := 0, store.Member{}
	var err error
	if len(lead.Parts) > 0 && lead.PlanFirst {
		number, member, err = h.agreedPart(lead, &a)
	} else {
		member, err = h.memberFor(lead, a.Agent, a.Model)
		if err == nil && a.Model != "" && a.Model != "default" && a.Why == "" && h.choosesModel(lead, a.Agent) {
			err = errors.New("say with why, in a few words in the language of the user, why this model suits this part")
		}
	}
	if err != nil {
		return "", err
	}
	if names := h.repoNames(lead.WorkspaceID); names != nil && a.Repo == "" {
		return "", errors.New("say with repo in which repository this helper works: " + strings.Join(names, ", "))
	} else if names == nil {
		a.Repo = ""
	}
	if _, _, err := h.place(lead.WorkspaceID, a.Repo); err != nil {
		return "", err
	}
	after, err := h.buildsOn(lead, a.After)
	if err != nil {
		return "", err
	}
	go h.refreshUsage(agent.Watched)
	if room, ok := h.agents.Room(member.Agent, member.Model); ok && room.Full() {
		text := fmt.Sprintf("%s cannot work now, its plan is used up (%s). Give this part to another helper with more left (agent), or do it yourself", member.Agent, room)
		if member.As != "" {
			text += ". The user has chosen it for a part, so say in your answer who did it instead"
		}
		if usage := h.agents.TeamUsage(lead.Team); usage != "" {
			text += ". Usage now: " + usage
		}
		return "", errors.New(text)
	}
	if a.Name == "" {
		first, _, _ := strings.Cut(a.Task, "\n")
		a.Name = first
	}
	a.Name = shorten(a.Name, 40)
	if h.hadAlready(lead, a.Name) {
		return "", fmt.Errorf("a helper %q was started for this already, before the user went back. See with brief what it has done or does, and use that. If you really need another one, call start once more", a.Name)
	}
	h.teamMu.Lock() // the copies of the lead and its helpers change one at a time
	defer h.teamMu.Unlock()
	if len(h.crewOf(h.top(lead).ID)) >= maxHelpers {
		return "", fmt.Errorf("this task has had %d helpers already, give further work to one of yours with message or do it yourself", maxHelpers)
	}
	id := store.NewID()
	if err := h.claim(lead, id); err != nil {
		return "", err
	}
	t, err := h.openHelper(lead, id, member, after, a, number)
	if err != nil {
		h.release(id)
		return "", err
	}
	h.note(lead.ID, t.ID, "start", a.Task)
	if a.Why != "" {
		h.editTerminal(lead.ID, func(x *store.Terminal) {
			for i := range x.Log {
				if e := &x.Log[i]; e.Kind == "start" && e.Helper == t.ID {
					e.With = cmp.Or(t.Model, "default") + " " + t.Why
				}
			}
		})
	}
	h.watches.Go(func() { h.watch(lead.ID, t, 0) })
	usage := h.agents.TeamUsage(lead.Team)
	if usage != "" {
		usage = " Usage of plans now: " + usage + "."
	}
	missing := ""
	if now, err := h.terminal(lead.ID); err == nil && now.Brief == "" {
		missing = " Your team has no brief yet. Write it now with brief: helpers read it before they finish."
	} else if err == nil && h.outdated(now) {
		missing = " The brief it was given is from before the latest request of the user. Write a new one with brief if anything in it is not right any more, and new conditions for being done."
	}
	in := ""
	if a.Repo != "" {
		in = " of " + a.Repo
	}
	return "Started helper " + label(t) + ". It works in its own copy" + in + " with your files as they are now. Call wait for its answer; you may start others first." + missing + usage, nil
}

// hadAlready tells a lead once, after its team went back, that it has a helper
// of this name.
func (h *Hub) hadAlready(lead store.Terminal, name string) bool {
	c := h.crew
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.Index(c.had[lead.WorkspaceID], name)
	if i >= 0 {
		c.had[lead.WorkspaceID] = slices.Delete(c.had[lead.WorkspaceID], i, i+1)
	}
	return i >= 0
}

// choosesModel tells whether a lead may choose among the models of an agent. The
// user has the first word: whoever is named with an @ or has a model stays so.
func (h *Hub) choosesModel(lead store.Terminal, id string) bool {
	return lead.AutoModel && slices.ContainsFunc(lead.Team, func(m store.Member) bool { return m.Agent == id && m.Model == "" && m.As == "" }) && h.agents.Choices(id) != nil
}

// modelChoices tells a lead what it may choose from. It is empty if the user
// has settled that already.
func (h *Hub) modelChoices(lead store.Terminal) string {
	var out []string
	seen := map[string]bool{}
	for _, m := range lead.Team {
		if !seen[m.Agent] && h.choosesModel(lead, m.Agent) {
			seen[m.Agent] = true
			out = append(out, "Models of "+m.Agent+": "+agent.Describe(h.agents.Choices(m.Agent))+".")
		}
	}
	if len(out) == 0 {
		return ""
	}
	return "A light one for looking things up, sorting, small edits and running tests; one in between for ordinary features and their tests, and for a check that goes through a list, such as trying each function of a page; the default for core logic, for the design of what people look at, and for a check that has to find its own proof. How hard the part is counts, not how important it is or how late it comes: whoever checks a list needs a complete list more than a strong model. In doubt between two take the stronger of these two, not the default at once. " + strings.Join(out, " ") + " Others only if the user names them."
}

func (h *Hub) openHelper(lead store.Terminal, id string, m store.Member, after []string, a ToolArgs, number int) (store.Terminal, error) {
	w, repo, err := h.place(lead.WorkspaceID, a.Repo)
	if err != nil {
		return store.Terminal{}, err
	}
	if err := gitx.Save(w.Path); err != nil {
		return store.Terminal{}, err
	}
	seed := filepath.Base(w.Path) + "-h"
	copied, err := h.createWorkspace(repo, store.Workspace{TaskID: w.TaskID, Name: a.Name, Base: w.Branch, Parent: w.ID}, seed)
	if err != nil {
		return store.Terminal{}, err
	}
	if err := h.markStart(copied); err != nil {
		return store.Terminal{}, err
	}
	x := store.Terminal{ID: id, WorkspaceID: copied.ID, Agent: m.Agent, Model: m.Model, Prompt: a.Task, Name: a.Name, Parent: lead.ID, After: after, Owes: true, Part: number, Why: shorten(a.Why, 80)}
	if lead.CompactAt > 0 && h.agents.CanCompactAt(x.Agent) {
		x.CompactAt = lead.CompactAt
	}
	if lead.Levels > 1 {
		x.Team, x.Levels, x.Decides, x.AutoModel = slices.Clone(lead.Team), lead.Levels-1, lead.Decides, lead.AutoModel
		for i := range x.Team {
			x.Team[i].As = "" // the parts are given out
		}
	}
	h.markPiece(x, a.Task)
	t, err := h.OpenTerminal(x, repo.Setup)
	if err != nil {
		h.RemoveWorkspace(copied.ID, true)
	}
	return t, err
}

// markStart notes that a helper begins with the files as they are in w, by
// default its own copy, so that its changes stay visible after a merge.
func (h *Hub) markStart(w store.Workspace, helper ...string) error {
	head, err := gitx.Head(w.Path)
	if err != nil {
		return err
	}
	id := w.ID
	if len(helper) > 0 {
		id = helper[0]
	}
	return h.editWorkspace(id, func(x *store.Workspace) { x.From = head })
}

func (h *Hub) editWorkspace(id string, f func(*store.Workspace)) error {
	return h.store.Update(func(d *store.Data) error {
		if x := store.Find(d.Workspaces, func(x *store.Workspace) bool { return x.ID == id }); x != nil {
			f(x)
		}
		return nil
	})
}

// diff shows what was done in a workspace.
func (h *Hub) diff(w store.Workspace, r store.Repo) (*gitx.DiffResult, error) {
	if w.From != "" {
		return gitx.DiffFrom(w.Path, w.From)
	}
	return gitx.Diff(h.gitAt(w, r), w.Base)
}

// watch waits until a helper has answered and tells its lead.
func (h *Hub) watch(lead string, t store.Terminal, seen int) {
	ctx, over := context.WithCancel(context.Background())
	go h.guard(ctx, t)
	answer, err := h.finish(context.Background(), t.ID, seen)
	over()
	if x, err := h.terminal(t.ID); err == nil {
		lead = x.Parent // which may be another one by now
	}
	h.mu.Lock()
	closing := h.closing
	h.mu.Unlock()
	if err != nil && closing {
		return // it did not fail, see recallNews
	}
	h.crew.mu.Lock()
	if h.crew.redoing[t.ID] {
		delete(h.crew.redoing, t.ID)
		delete(h.crew.asks, t.ID)
		delete(h.crew.said, t.ID)
		h.crew.mu.Unlock()
		h.changed()
		return
	}
	stopped := h.crew.stopped[t.ID] && err != nil
	if stopped { // else stopHelper sees that it was too late
		delete(h.crew.stopped, t.ID)
	}
	h.crew.mu.Unlock()
	text := ""
	if stopped { // the lead knows
		h.stopCrew(t.ID)
		h.tell(lead, "", t.ID)
		return
	} else if v, ok := h.view(t.ID); err != nil && ok && v.Halted {
		text = fmt.Sprintf("The user has stopped helper %s. Its files are as it left them. Do not go on with this part unless the user wants it.", label(t))
		h.note(lead, t.ID, "failed", stoppedByUser)
		h.stopCrew(t.ID)
	} else if err != nil {
		text = fmt.Sprintf("Helper %s failed: %v. This is no answer; its files are as it left them. ", label(t), strings.TrimRight(err.Error(), "."))
		h.note(lead, t.ID, "failed", err.Error())
		if usedUp(err) {
			h.editTerminal(lead, func(x *store.Terminal) {
				if n := len(x.Log); n > 0 && x.Log[n-1].Helper == t.ID {
					x.Log[n-1].With = "limit"
				}
			})
			go h.refreshUsage(agent.Watched)
			text += "Its plan is used up, so give this part to another agent of your team (start, with agent), or do it yourself. Merge this helper first if what it has made so far is worth keeping."
		} else {
			text += "Let it go on with message, or give the part to another one."
		}
		h.stopCrew(t.ID)
	} else {
		text = fmt.Sprintf("Helper %s has finished. Its answer:\n%s", label(t), answer)
		h.note(lead, t.ID, "done", headline(answer))
		if w, repo, err := h.workspace(t.WorkspaceID); err == nil {
			if d, err := h.diff(w, repo); err == nil && len(d.Files) > 0 {
				var names []string
				for _, f := range d.Files {
					names = append(names, f.Path+" ("+f.Status+")")
				}
				text += "\n\nFiles changed in its copy: " + strings.Join(names, ", ") + "\nMerge this helper to take them over."
			}
		}
		h.teamMu.Lock()
		h.markNode("done", lead, t.ID, text)
		h.teamMu.Unlock()
	}
	h.tell(lead, text, t.ID)
}

// stopCrew ends the helpers of one that will not read their answers any more.
func (h *Hub) stopCrew(id string) {
	var ids []string
	for _, t := range h.crewOf(id) {
		ids = append(ids, t.ID)
	}
	h.stopSessions(ids)
}

// tell queues news for a lead. A lead that rests is woken up.
// A helper that is done is released in the same step, so that its lead never
// looks as if it had nothing to wait for.
func (h *Hub) tell(lead, text string, done ...string) {
	c := h.crew
	c.mu.Lock()
	for _, id := range done {
		delete(c.active, id)
		delete(c.asks, id)
		delete(c.said, id)
	}
	if len(done) > 0 {
		h.owes(false, done...)
	}
	if text != "" { // or it is there already
		h.setNews(lead, append(c.news[lead], text))
	}
	wake := !c.waking[lead]
	c.waking[lead] = true
	c.mu.Unlock()
	h.changed()
	if wake {
		go h.wake(lead)
	}
}

func (h *Hub) wake(lead string) {
	c := h.crew
	for tries := 0; ; {
		time.Sleep(wakeAfter)
		x, ok := h.view(lead)
		c.mu.Lock()
		idle := c.reading[lead] == 0
		stopped := ok && !x.Running
		quiet := ok && (x.Halted || x.Limit) && !c.starts[lead] // the user has stopped it, or it cannot work
		if ok && x.Rewinding {
			c.mu.Unlock()
			continue
		}
		if !ok || quiet || stopped && !c.starts[lead] || len(c.news[lead]) == 0 || tries == 3 {
			if !ok {
				h.setNews(lead, nil)
			} // or it is told again when the user speaks to it, see tellAgain
			delete(c.waking, lead)
			delete(c.starts, lead)
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		if stopped || idle && !x.Compacting && (x.Status.State == status.Done || x.Status.State == status.Idle || x.Status.State == status.Error) {
			text := wakeText
			if c.byUser(lead) {
				text = userNewsText
			}
			h.Send(lead, text)
			tries++
			time.Sleep(wakeAfter) // until it shows as working
		}
	}
}

// tellAgain wakes a lead for what it has not read, after the user has spoken to
// it again.
func (h *Hub) tellAgain(id string) {
	h.crew.mu.Lock()
	news := len(h.crew.news[id]) > 0
	h.crew.mu.Unlock()
	if news {
		h.tell(id, "")
	}
}

func (c *crew) byUser(lead string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.starts[lead]
}

func (h *Hub) wait(ctx context.Context, lead store.Terminal) (string, error) {
	c := h.crew
	c.mu.Lock()
	c.reading[lead.ID]++
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		if c.reading[lead.ID]--; c.reading[lead.ID] == 0 {
			delete(c.reading, lead.ID)
		}
		c.mu.Unlock()
	}()
	var news, busy, said []string
	err := h.until(ctx, func() bool {
		all := h.helpers(lead.ID)
		c.mu.Lock()
		defer c.mu.Unlock()
		busy = nil
		for _, t := range all {
			if c.active[t.ID] && c.asks[t.ID] == nil {
				busy = append(busy, label(t))
			}
		}
		news, said = c.news[lead.ID], c.spoken[lead.ID]
		if len(news) == 0 && len(said) == 0 && len(busy) > 0 || ctx.Err() != nil {
			return false
		}
		if len(news) > 0 {
			h.setNews(lead.ID, nil)
		}
		delete(c.spoken, lead.ID)
		return true
	})
	if err != nil {
		return "", err
	}
	if len(said) > 0 {
		news = append([]string{"The user has written to you while you were waiting:\n" + strings.Join(said, "\n\n") + "\nYou get this as a message of its own as well; act on it once. If it changes what helpers at work should do, tell them (message) or stop them (stop)."}, news...)
	}
	text := strings.Join(news, "\n\n---\n\n")
	if len(busy) > 0 {
		return text + "\n\n---\n\nStill at work: " + strings.Join(busy, "; ") + ". Call wait again for them.", nil
	}
	if text != "" {
		return text + "\n\n---\n\nNo other helper is at work. Once you need nothing more from them, merge what you want, check it, and end with the final report for the user.", nil
	}
	text = "No helper is at work and there is no news. This is only the first line of what each has handed over; brief with its id gives you all of it."
	for _, t := range h.helpers(lead.ID) {
		x, _ := h.view(t.ID)
		said := x.Answer
		if x.Failed != "" {
			said = "failed: " + x.Failed
		} else if x.Unfinished && said != "" {
			said = "has not finished. It said last: " + said
		}
		text += "\n" + label(t) + ": " + said
		if x.Question != "" {
			text += " It waits for your answer to: " + x.Question
		}
	}
	return text, nil
}

// spoke lets a lead that waits read at once what the user has said to it.
func (h *Hub) spoke(lead, text string) {
	c := h.crew
	c.mu.Lock()
	if c.reading[lead] > 0 {
		c.spoken[lead] = append(c.spoken[lead], text)
	}
	c.mu.Unlock()
	h.changed()
}

// stopHelper ends the work of a helper because its lead wants that. It answers
// nothing then, so there is no news about it.
func (h *Hub) stopHelper(ctx context.Context, lead store.Terminal, id, why string) (string, error) {
	t, err := h.helper(lead.ID, id)
	if err != nil {
		return "", err
	}
	c := h.crew
	c.mu.Lock()
	if !c.active[id] {
		c.mu.Unlock()
		return "", errors.New("this helper is not at work")
	}
	c.stopped[id] = true
	c.mu.Unlock()
	h.mu.Lock()
	if stop := h.besides.compacting[id]; stop != nil {
		stop()
	}
	h.mu.Unlock()
	h.note(lead.ID, id, "stop", why)
	h.stopSessions([]string{id})
	if err := h.until(ctx, func() bool { return !h.isActive(id) }); err != nil {
		return "", err
	}
	c.mu.Lock()
	_, late := c.stopped[id] // it had finished just before
	delete(c.stopped, id)
	c.mu.Unlock()
	if late {
		return "The helper " + label(t) + " had just finished. Call wait for its answer.", nil
	}
	return "The helper " + label(t) + " has stopped. Its files are as it left them: merge them, let it go on with message, or leave them.", nil
}

func (h *Hub) messageHelper(ctx context.Context, lead store.Terminal, a ToolArgs) (string, error) {
	id, text := a.Helper, a.Message
	t, err := h.helper(lead.ID, id)
	if err != nil {
		return "", err
	}
	if text == "" {
		return "", errors.New("the message is empty")
	}
	model := t.Model
	if a.Model != "" {
		if _, model = h.agents.Named(t.Agent, a.Model); model == "default" {
			model = h.agents.Default(t.Agent) // by its name, or the conversation would go on with the one it had
		}
		if err := h.agents.CheckModel(t.Agent, model); err != nil {
			return "", err
		}
	}
	c := h.crew
	c.mu.Lock()
	q := c.asks[id]
	delete(c.asks, id)
	c.mu.Unlock()
	if q != nil {
		q.answer <- "The lead answers: " + text
		h.note(lead.ID, id, "reply", text)
		return "The helper has your answer and goes on. Call wait.", nil
	}
	if err := h.until(ctx, func() bool { return !h.compacts(id) }); err != nil {
		return "", err
	}
	if h.isActive(id) {
		x, _ := h.view(id)
		switch {
		case x.Running && x.Status.State == status.Blocked:
			return "", errors.New("this helper waits for a permission or an answer first")
		case x.Running && model != t.Model:
			return "", errors.New("this helper is at work. Stop it before you give it another model")
		case x.Running:
			c.mu.Lock()
			c.said[id] = append(c.said[id], text)
			c.mu.Unlock()
			if err := h.Send(id, text); err != nil {
				return "", err
			}
			h.note(lead.ID, id, "tell", text)
			return "The helper is at work and reads that after its present step. Call wait.", nil
		}
		if err := h.until(ctx, func() bool { return !h.isActive(id) }); err != nil { // it is just ending
			return "", err
		}
	}
	if err := h.claim(lead, id); err != nil {
		return "", err
	}
	if model != t.Model {
		err := h.editTerminal(id, func(x *store.Terminal) { x.Model, x.Why = model, shorten(a.Why, 80) })
		if err != nil {
			h.release(id)
			return "", err
		}
		h.note(lead.ID, id, "model", strings.TrimSpace(cmp.Or(model, "default")+" "+a.Why))
	}
	note, err := h.followUp(lead, t, text)
	if err != nil {
		h.release(id)
		return "", err
	}
	h.note(lead.ID, id, "more", text)
	return "The helper goes on with that." + note + " Call wait for its answer.", nil
}

// TellHelper passes on what the user says to a helper: an answer to its
// question, a remark while it works, or more to do. Its lead gets to know it.
func (h *Hub) TellHelper(id, text string) error {
	if text = strings.TrimSpace(text); text == "" {
		return errors.New("empty message")
	}
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	lead, err := h.terminal(t.Parent)
	if t.Parent == "" || err != nil {
		return errors.New("this agent is nobody's helper")
	}
	x, _ := h.view(id)
	switch {
	case x.Rewinding:
		return errRewinding
	case x.Running && x.Status.State == status.Blocked:
		return errors.New("the agent waits for an answer first")
	case x.Compacting:
		return errCompacting
	case agent.IsCommand(text) && (x.Question != "" || x.Running && x.Status.State == status.Working):
		return errors.New("it takes commands only when its present work is done")
	}
	inform := func(news string) {
		if !isLead(lead) {
			return // it called the other agent and gets nothing but the answer
		}
		c := h.crew
		c.mu.Lock()
		c.starts[lead.ID] = true
		c.mu.Unlock()
		h.tell(lead.ID, news)
	}
	c := h.crew
	c.mu.Lock()
	q, busy := c.asks[id], c.active[id] || x.Running && x.Status.State == status.Working
	delete(c.asks, id)
	if q == nil && busy {
		c.said[id] = append(c.said[id], text)
	}
	c.mu.Unlock()
	h.setHalted(id, false)
	switch {
	case q != nil:
		q.answer <- "The user answers: " + text
		h.note(lead.ID, id, "you-reply", text)
		inform("The user has answered the question of helper " + label(t) + " in your place: " + text + "\nDo not answer it again.")
		return nil
	case busy:
		if err := h.Send(id, text); err != nil {
			return err
		}
		h.spoke(id, text)
		h.note(lead.ID, id, "you", text)
		inform("The user told helper " + label(t) + ", which is still at work: " + text + "\nTake this into account when you check its result.")
		return nil
	case !isLead(lead):
		turns, err := h.Result(id)
		if err != nil {
			return err
		}
		if err := h.Send(id, text); err != nil {
			return err
		}
		h.note(lead.ID, id, "you-more", text)
		go func() {
			if answer, err := h.finish(context.Background(), id, len(turns)); err != nil {
				h.note(lead.ID, id, "failed", err.Error())
			} else {
				h.note(lead.ID, id, "done", headline(answer))
			}
		}()
		return nil
	}
	if err := h.claim(lead, id); err != nil {
		return err
	}
	if _, err := h.followUp(lead, t, text); err != nil {
		h.release(id)
		return err
	}
	h.note(lead.ID, id, "you-more", text)
	inform("The user gave helper " + label(t) + " more to do: " + text + "\nCall wait for its answer, then decide whether your own result changes.")
	return nil
}

// missed tells whether the user has said something that a helper did not read.
func (h *Hub) missed(id string, turns []result.Turn) bool {
	h.crew.mu.Lock()
	defer h.crew.mu.Unlock()
	return slices.ContainsFunc(h.crew.said[id], func(s string) bool { return !result.Heard(turns, s) })
}

// followUp gives a helper that has finished more to do, on the lead's files as
// they are now.
func (h *Hub) followUp(lead, t store.Terminal, text string) (note string, err error) {
	copied, _, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return "", err
	}
	w, _, err := h.workspace(copied.Parent)
	if err != nil {
		return "", err
	}
	h.teamMu.Lock()
	err = func() error {
		if err := errors.Join(gitx.Save(w.Path), gitx.Save(copied.Path)); err != nil {
			return err
		}
		head, err := gitx.Head(copied.Path)
		if err != nil {
			return err
		}
		if head == copied.Merged { // the lead has all of it, so there is nothing to keep
			return errors.Join(gitx.Reset(copied.Path, w.Branch), h.markStart(w, copied.ID))
		}
		conflicts, err := gitx.Bring(copied.Path, w.Branch, false)
		if len(conflicts) > 0 {
			note = " Its copy does not have your latest changes, because both of you changed " + strings.Join(conflicts, ", ") + "."
			return err
		}
		return errors.Join(err, h.markStart(w, copied.ID))
	}()
	h.teamMu.Unlock()
	if err != nil {
		return "", err
	}
	turns, err := h.Result(t.ID)
	if err != nil {
		return "", err
	}
	if now, err := h.terminal(t.ID); err == nil {
		h.teamMu.Lock()
		h.markPiece(now, text)
		h.teamMu.Unlock()
	}
	if now, err := h.terminal(lead.ID); err == nil {
		text += h.changedBrief(now, t, time.Now())
	}
	if err := h.Send(t.ID, text); err != nil {
		return "", err
	}
	h.watches.Go(func() { h.watch(lead.ID, t, len(turns)) })
	return note, nil
}

func (h *Hub) mergeHelper(lead store.Terminal, id string) (string, error) {
	t, err := h.helper(lead.ID, id)
	if err != nil {
		return "", err
	}
	if h.isActive(id) {
		return "", errors.New("this helper is still working, wait for it first")
	}
	copied, _, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return "", err
	}
	w, _, err := h.workspace(copied.Parent)
	if err != nil {
		return "", err
	}
	h.teamMu.Lock()
	defer h.teamMu.Unlock()
	if h.goesBack(lead) {
		return "", errRewinding
	}
	if err := errors.Join(gitx.Save(w.Path), gitx.Save(copied.Path)); err != nil {
		return "", err
	}
	before, err := gitx.Head(w.Path)
	if err != nil {
		return "", err
	}
	conflicts, err := gitx.Bring(w.Path, copied.Branch, true)
	if err != nil {
		return "", err
	}
	head, err := gitx.Head(copied.Path)
	if err != nil {
		return "", err
	}
	took := store.Took{At: time.Now(), Before: before, Head: head}
	if len(conflicts) == 0 {
		if took.After, err = gitx.Head(w.Path); err != nil {
			return "", err
		}
		gitx.Keep(w.Path, copied.ID+"/took-"+took.After, took.After)
	}
	err = h.editWorkspace(copied.ID, func(x *store.Workspace) {
		if x.Merged = head; took.After != before {
			x.Took = append(slices.Clip(x.Took), took)
		}
	})
	h.changed()
	if err != nil {
		return "", err
	}
	if len(conflicts) > 0 {
		h.note(lead.ID, id, "merge", strings.Join(conflicts, ", "))
		in := "in your folder"
		if w.With != "" {
			in = "in " + w.Path
		}
		return "The files of the helper are " + in + " now, but these were changed on both sides: " + strings.Join(conflicts, ", ") +
			". Resolve the conflict markers in them before you go on.", nil
	}
	files, err := gitx.Changed(w.Path, before, "HEAD")
	if err != nil {
		return "", err
	}
	if len(files) == 0 {
		return "This helper has no changes that you do not have already.", nil
	}
	h.note(lead.ID, id, "merge", strings.Join(files, ", "))
	h.markNode("merge", lead.ID, id)
	text := "Now in your folder: " + strings.Join(files, ", ")
	if w.With != "" {
		text = "Now in " + w.Path + ": " + strings.Join(files, ", ")
	}
	if slices.ContainsFunc(files, seenByPeople.MatchString) {
		text += "\nPeople will look at this. Once its parts are together, see it with look before you report."
	}
	return text, nil
}

func (h *Hub) askLead(ctx context.Context, t store.Terminal, text string) (string, error) {
	if text == "" {
		return "", errors.New("the question is empty")
	}
	q := &question{text: text, answer: make(chan string, 1)}
	c := h.crew
	c.mu.Lock()
	if !c.active[t.ID] || c.asks[t.ID] != nil {
		c.mu.Unlock()
		return "", errors.New("the lead is not waiting for you, decide yourself")
	}
	// In one step, or the lead could find nobody at work and no news.
	c.asks[t.ID] = q
	h.setNews(t.Parent, append(c.news[t.Parent], "Helper "+label(t)+" asks: "+text+"\nAnswer with message."))
	c.mu.Unlock()
	h.note(t.Parent, t.ID, "ask", text)
	h.tell(t.Parent, "")
	select {
	case a := <-q.answer:
		return a, nil
	case <-ctx.Done():
		c.mu.Lock()
		if c.asks[t.ID] == q {
			delete(c.asks, t.ID)
		}
		c.mu.Unlock()
		h.changed()
		return "", ctx.Err()
	}
}
