// Package server is the daemon: it owns repositories, workspaces and running
// terminals, and serves them to the web UI and the CLI.
package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
	"tengen/internal/term"
	"tengen/internal/tools"
)

var errNotFound = errors.New("not found")

const maxFanOut = 8

type Hub struct {
	home   string
	store  *store.Store
	agents *agent.Registry

	repoMu     sync.Mutex // git worktree and merge commands on one repository must not overlap
	startMu    sync.Mutex // two restarts of one terminal must not overlap
	findMu     sync.Mutex // a conversation must not be matched to two terminals
	delegateMu sync.Mutex // counting delegated agents and starting one is a single step

	chatMu    sync.Mutex // messages of all conversations are sent one after the other
	scratchMu sync.Mutex
	recordMu  sync.Mutex // the records of projects
	tokens    *tokens
	checkMu   sync.Mutex
	checking  map[string]chan struct{} // by workspace, while its check runs
	feed      *feed
	FeedToken string          // without one there is no feed
	checks    context.Context // ends with the daemon
	endChecks context.CancelFunc
	pages     pages
	prep      *prep // Git, when it has to be fetched first
	quit      chan struct{}
	jobMu     sync.Mutex
	jobs      map[string]*job // agents that are being installed
	screens   atomic.Int32    // open web pages

	sideMu sync.Mutex // one repository after the other is added to a conversation
	marks  *marks
	teamMu sync.Mutex // the copies of a lead and its helpers change one at a time
	crew   *crew

	push   atomic.Pointer[push]
	remote *remote
	syncs  *syncs

	cloneMu   sync.Mutex // nothing is downloaded twice
	downloads *downloads
	gitHub    *gitHub

	mu       sync.Mutex
	logins   map[string]Login // by agent
	sessions map[string]*term.Session
	unread   map[string]bool
	lastSeen map[string]status.State
	answers  map[string]string      // first line of the latest answer
	halted   map[string]bool        // interrupted by the user, and not asked anything since
	failed   map[string]result.Turn // the latest one, if the agent could not go on or is in the middle of it
	stuck    map[string]*Stuck
	besides  besides
	closing  bool
	watches  sync.WaitGroup // of helpers, until their answers are written down

	subMu sync.Mutex
	subs  map[chan struct{}]struct{}
}

func NewHub(home string) (*Hub, error) {
	st, err := store.Open(home)
	if err != nil {
		return nil, err
	}
	agents, err := agent.Load(home)
	if err != nil {
		return nil, err
	}
	return newHub(home, st, agents)
}

func newHub(home string, st *store.Store, agents *agent.Registry) (*Hub, error) {
	h := &Hub{syncs: newSyncs(), downloads: newDownloads(home), gitHub: newGitHub(), feed: newFeed(), tokens: newTokens(home), home: home, store: st, agents: agents, crew: newCrew(), jobs: map[string]*job{}, logins: map[string]Login{}, quit: make(chan struct{}, 1), sessions: map[string]*term.Session{}, unread: map[string]bool{},
		lastSeen: map[string]status.State{}, answers: map[string]string{}, halted: map[string]bool{}, failed: map[string]result.Turn{}, stuck: map[string]*Stuck{}, besides: newBesides(), subs: map[chan struct{}]struct{}{}}
	h.push.Store(newPush(home, h))
	h.remote = newRemote(home, h)
	h.marks = &marks{dir: filepath.Join(home, "marks"), by: map[string]*history{}}
	if h.marks.stopped() != nil {
		h.chatMu.Lock() // until endRewinds has put that right
		h.marks.mended = make(chan struct{})
	}
	err := errors.Join(h.recallNews(), h.knowGot())
	if err != nil {
		return nil, err
	}
	h.checking = map[string]chan struct{}{}
	h.checks, h.endChecks = context.WithCancel(context.Background())
	h.findGit()
	h.refreshModels()
	go h.watchUsage()
	go h.watchQuiet()
	go func() {
		err := h.prep.wait()
		if h.marks.mended != nil {
			if err == nil {
				h.endRewinds()
			}
			close(h.marks.mended)
			h.chatMu.Unlock()
		}
		if err == nil {
			h.compareAll()
		}
	}()
	err = st.Update(func(d *store.Data) error {
		for _, t := range d.Terminals {
			if t.PlanState == "pending" { // whoever asked is gone
				dropProposal(t)
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	go func() {
		defer func() {
			go h.watchFeed()
			go h.push.Load().watch()
			go h.push.Load().send()
			go h.remote.speak()
			go h.remote.listen()
		}() // when it is known what there was before
		var ids []string
		st.View(func(d *store.Data) {
			for _, t := range d.Terminals {
				ids = append(ids, t.ID)
			}
		})
		for _, id := range ids {
			h.Result(id)
		}
	}()
	return h, nil
}

// ---- change notification ----

func (h *Hub) subscribe() (chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.subMu.Lock()
	h.subs[ch] = struct{}{}
	h.subMu.Unlock()
	return ch, func() {
		h.subMu.Lock()
		delete(h.subs, ch)
		h.subMu.Unlock()
	}
}

func (h *Hub) changed() {
	h.subMu.Lock()
	defer h.subMu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// ---- snapshot ----

type TerminalView struct {
	store.Terminal
	Title      string       `json:"title"`
	Running    bool         `json:"running"`
	ExitCode   *int         `json:"exitCode"` // null while running and after a daemon restart
	Status     term.Status  `json:"status"`
	Unread     bool         `json:"unread"`
	Answer     string       `json:"answer"` // first line of the latest answer
	Halted     bool         `json:"halted,omitempty"`
	Failed     string       `json:"failed,omitempty"`     // why the CLI could not go on
	Limit      bool         `json:"limit,omitempty"`      // because its plan is used up
	Unfinished bool         `json:"unfinished,omitempty"` // Answer is what it said in the middle of the work
	Stuck      *Stuck       `json:"stuck,omitempty"`
	Context    *Context     `json:"context,omitempty"`
	Compacting bool         `json:"compacting,omitempty"` // its context is being summarized because the user wants that
	Asking     *store.Aside `json:"asking,omitempty"`     // a question beside its work that has no answer yet
	Rewinding  bool         `json:"rewinding,omitempty"`  // it goes back to an earlier message
	// Spent is what went into the part of the conversation that is put away.
	Spent    *result.Tokens `json:"spent,omitempty"`
	Question string         `json:"question,omitempty"` // what a helper wants to know from its lead
	Menu     *term.Prompt   `json:"menu,omitempty"`     // the menu it waits in, if it can be answered here
	Next     string         `json:"next,omitempty"`     // what it thinks the user may say next
	// Judge is "lead" while the lead decides on a permission. Otherwise it tells
	// why the user has to: "risk", "late", or what the lead said about it.
	Judge string `json:"judge,omitempty"`
}

type State struct {
	Home       string            `json:"home"`
	Preparing  string            `json:"preparing,omitempty"` // what is being fetched before work can begin
	PrepError  string            `json:"prepError,omitempty"`
	Agents     []agent.Info      `json:"agents"`
	Repos      []store.Repo      `json:"repos"`
	Workspaces []store.Workspace `json:"workspaces"`
	Terminals  []TerminalView    `json:"terminals"`
	Notes      []store.Note      `json:"notes"`
	Accounts   []AgentAccounts   `json:"accounts"`
	Checking   []string          `json:"checking,omitempty"` // workspaces whose check runs now
	Sync       map[string]Sync   `json:"sync"`               // of repositories, as far as somebody has looked
	Downloads  []Download        `json:"downloads,omitempty"`
	DownloadTo string            `json:"downloadTo"`       // the folder for them
	GitHub     string            `json:"github,omitempty"` // the account whose repositories can be chosen
}

func (h *Hub) Snapshot() State {
	st := State{Home: h.home, Agents: h.agents.List(), Repos: []store.Repo{}, Workspaces: []store.Workspace{},
		Terminals: []TerminalView{}, Notes: []store.Note{}}
	h.store.View(func(d *store.Data) {
		for _, r := range d.Repos {
			st.Repos = append(st.Repos, *r)
		}
		for _, w := range d.Workspaces {
			st.Workspaces = append(st.Workspaces, *w)
		}
		for _, t := range d.Terminals {
			st.Terminals = append(st.Terminals, TerminalView{Terminal: *t})
		}
		for _, n := range d.Notes {
			st.Notes = append(st.Notes, *n)
		}
	})
	st.Preparing, st.PrepError = h.prep.state()
	st.Accounts = h.accounts()
	st.Sync = h.syncs.all()
	st.Downloads, st.DownloadTo, st.GitHub = h.downloads.all(), h.downloadDir(st.Repos), h.downloads.get().Login
	h.checkMu.Lock()
	for id := range h.checking {
		st.Checking = append(st.Checking, id)
	}
	h.checkMu.Unlock()
	slices.Sort(st.Checking)
	h.mu.Lock()
	defer h.mu.Unlock()
	for i := range st.Terminals {
		t := &st.Terminals[i]
		t.Status.State = status.Idle
		t.Unread, t.Answer, t.Halted = h.unread[t.ID], h.answers[t.ID], h.halted[t.ID]
		if s := h.sessions[t.ID]; s != nil {
			info := s.Info()
			t.Title, t.Running, t.Status, t.Menu, t.Next = info.Title, !info.Exited, info.Status, info.Prompt, info.Next
			if info.Exited {
				t.ExitCode = &info.ExitCode
				t.Status = exitStatus(info)
			}
		}
		t.Context, t.Compacting, t.Asking = h.contextOf(t.Terminal), h.besides.compacting[t.ID] != nil, h.besides.asking[t.ID]
		t.Rewinding, t.Spent = h.besides.rewinding[t.ID], h.besides.spent[t.ID]
		last := h.failed[t.ID]
		t.Failed, t.Limit, t.Unfinished = last.Failed, last.Limit, last.Unfinished
		switch s := &t.Status; {
		case s.State == status.Error:
			t.Failed = cmp.Or(s.Msg, last.Failed)
			s.Msg, t.Limit = t.Failed, last.Limit || result.UsedUp(s.Msg)
		case last.Failed != "" && !t.Halted && (t.Running || t.ExitCode != nil) && (s.State == status.Done || s.State == status.Idle):
			*s = term.Status{State: status.Error, Msg: last.Failed, Reported: true} // some call that done
		}
		if t.Running && t.Status.State == status.Working {
			t.Stuck, t.Failed, t.Limit = h.stuck[t.ID], "", false
		}
		if asks(*t) && t.Menu != nil && !t.Menu.Cut && doubtful(t.Menu, t.Status.Msg) {
			menu := *t.Menu
			menu.Cut, t.Menu = true, &menu
		}
		t.Question, t.Judge = h.crew.question(t.ID), h.crew.judge(t.ID, asks(*t))
		if t.PlanState == "pending" && t.Running {
			t.Status = term.Status{State: status.Blocked, Kind: "plan", Reported: true}
			t.Menu = nil
		}
	}
	return st
}

func exitStatus(i term.Info) term.Status {
	if i.ExitCode != 0 && i.Status.State != status.Done {
		return term.Status{State: status.Error, Msg: i.Status.Msg}
	}
	return term.Status{State: status.Done, Msg: i.Status.Msg}
}

// ---- repositories ----

// begin is for one without any commit, which gets an empty first one.
func (h *Hub) AddRepo(path string, begin bool) (store.Repo, error) {
	if !filepath.IsAbs(path) {
		return store.Repo{}, errors.New("give the full path of the folder")
	}
	if err := h.prep.wait(); err != nil {
		return store.Repo{}, err
	}
	root, err := gitx.MainRoot(path)
	if errors.Is(err, gitx.ErrNotRepo) {
		return h.addFolder(path)
	}
	if err == nil && gitx.IsHidden(root) { // called from a worktree of a plain folder
		return h.repo(gitx.HiddenID(root))
	}
	if err != nil {
		return store.Repo{}, err
	}
	if !gitx.HasCommits(root) {
		if !begin {
			return store.Repo{}, &gitx.SyncError{Code: "empty"}
		}
		if err := gitx.Begin(root, "Start"); err != nil {
			return store.Repo{}, err
		}
	}
	base := gitx.CurrentBranch(root)
	if base == "" {
		return store.Repo{}, errors.New("this repository is on a detached HEAD, check out a branch first")
	}
	return h.keepRepo(h.asBefore(store.Repo{ID: store.NewID(), Name: filepath.Base(root), Path: root, BaseBranch: base}))
}

// addFolder registers a folder without Git.
func (h *Hub) addFolder(path string) (store.Repo, error) {
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		return store.Repo{}, err
	}
	var old *store.Repo
	h.store.View(func(d *store.Data) {
		if r := store.Find(d.Repos, func(r *store.Repo) bool { return r.Path == root }); r != nil {
			c := *r
			old = &c
		}
	})
	if old != nil {
		return *old, nil
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		return store.Repo{}, errors.New("this is not a folder")
	}
	if h.tooBroad(root) {
		return store.Repo{}, errors.New("this folder is too broad, pick one inside it with just the files for your tasks")
	}
	if real, err := filepath.EvalSymlinks(h.home); err == nil && within(real, root) {
		return store.Repo{}, errors.New("this folder belongs to Tengen itself")
	}
	return h.initFolder(h.asBefore(store.Repo{ID: store.NewID(), Name: filepath.Base(root), Path: root, Folder: true}))
}

// asBefore gives a folder that was on the list before its settings and its
// record back.
func (h *Hub) asBefore(repo store.Repo) store.Repo {
	h.store.View(func(d *store.Data) {
		if old := store.Find(d.Removed, func(r *store.Repo) bool { return r.Path == repo.Path && r.Folder == repo.Folder }); old != nil {
			repo.ID, repo.Got, repo.Setup, repo.NoRecord, repo.Check, repo.Ask = old.ID, old.Got, old.Setup, old.NoRecord, old.Check, old.Ask
		}
	})
	return repo
}

func (h *Hub) initFolder(repo store.Repo) (store.Repo, error) {
	var err error
	if repo.BaseBranch, err = gitx.InitFolder(h.gitDir(repo), repo.Path); err != nil {
		return store.Repo{}, err
	}
	kept, err := h.keepRepo(repo)
	if err != nil || kept.ID != repo.ID {
		gitx.RemoveHidden(h.gitDir(repo))
	}
	return kept, err
}

// tooBroad is true for folders that hold all files of the user or of Tengen, and
// for whole drives.
func (h *Hub) tooBroad(root string) bool {
	if filepath.Dir(root) == root {
		return true
	}
	user, _ := os.UserHomeDir()
	for _, own := range []string{user, h.home} {
		if real, err := filepath.EvalSymlinks(own); err == nil && within(root, real) {
			return true
		}
	}
	return false
}

// within tells whether path is dir or lies inside it.
func within(dir, path string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// gitDir is where git commands about the repository itself run.
func (h *Hub) gitDir(r store.Repo) string {
	if r.Folder {
		return gitx.HiddenPath(filepath.Join(h.home, "folders"), r.ID, r.Name)
	}
	return r.Path
}

// gitAt is where git commands about a workspace run.
func (h *Hub) gitAt(w store.Workspace, r store.Repo) string {
	if w.Main {
		return h.gitDir(r)
	}
	return w.Path
}

func (h *Hub) keepRepo(repo store.Repo) (store.Repo, error) {
	root := repo.Path
	err := h.store.Update(func(d *store.Data) error {
		if old := store.Find(d.Repos, func(r *store.Repo) bool { return r.Path == root }); old != nil {
			repo = *old
			return nil
		}
		kept := repo
		d.Repos = append(d.Repos, &kept)
		d.Removed = store.Remove(d.Removed, func(r *store.Repo) bool { return r.Path == root })
		d.Workspaces = append(d.Workspaces, &store.Workspace{ID: store.NewID(), RepoID: repo.ID, Name: repo.Name,
			Path: root, Main: true, CreatedAt: time.Now()})
		return nil
	})
	h.changed()
	return repo, err
}

// RepoEdit is what the user sets for a project. What is nil stays as it is.
type RepoEdit struct {
	BaseBranch, Setup string
	Check, Ask        *string
}

func (h *Hub) EditRepo(id string, e RepoEdit) error {
	repo, err := h.repo(id)
	if err != nil {
		return err
	}
	if err := gitx.CheckBranch(h.gitDir(repo), e.BaseBranch); err != nil {
		return err
	}
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		r := store.Find(d.Repos, func(r *store.Repo) bool { return r.ID == id })
		if r == nil {
			return errNotFound
		}
		r.BaseBranch, r.Setup = e.BaseBranch, e.Setup
		if e.Check != nil {
			r.Check = strings.TrimSpace(*e.Check)
		}
		if e.Ask != nil {
			r.Ask = strings.TrimSpace(*e.Ask)
		}
		return nil
	})
}

// RemoveRepo forgets a repository. It never touches the checkout itself.
func (h *Hub) RemoveRepo(id string) error {
	repo, err := h.repo(id)
	if err != nil {
		return err
	}
	var main string
	linked := 0
	h.store.View(func(d *store.Data) {
		for _, w := range d.Workspaces {
			if w.RepoID == id && w.Main {
				main = w.ID
			} else if w.RepoID == id {
				linked++
			}
		}
	})
	if linked > 0 {
		return fmt.Errorf("remove its %d workspace(s) first", linked)
	}
	h.stopWorkspace(main)
	if w, repo, err := h.workspace(main); err == nil {
		h.forgetMarks(w, repo)
	}
	defer h.changed()
	err = h.store.Update(func(d *store.Data) error {
		dropWorkspace(d, main)
		d.Repos = store.Remove(d.Repos, func(r *store.Repo) bool { return r.ID == id })
		d.Removed = append(store.Remove(d.Removed, func(r *store.Repo) bool { return r.Path == repo.Path }), &repo)
		return nil
	})
	if err == nil {
		h.syncs.forget(id)
	}
	if err == nil && repo.Folder {
		err = gitx.RemoveHidden(h.gitDir(repo))
	}
	return err
}

func (h *Hub) repo(id string) (out store.Repo, err error) {
	err = errNotFound
	h.store.View(func(d *store.Data) {
		if r := store.Find(d.Repos, func(r *store.Repo) bool { return r.ID == id }); r != nil {
			out, err = *r, nil
		}
	})
	return
}

func (h *Hub) workspace(id string) (w store.Workspace, r store.Repo, err error) {
	err = errNotFound
	h.store.View(func(d *store.Data) {
		if x := store.Find(d.Workspaces, func(x *store.Workspace) bool { return x.ID == id }); x != nil {
			w, err = *x, nil
		}
	})
	if err == nil {
		r, err = h.repo(w.RepoID)
	}
	return
}

// ---- workspaces ----

type AgentCount struct {
	Agent string `json:"agent"`
	Count int    `json:"count"`
	Model string `json:"model"`
}

type NewTask struct {
	RepoID    string       `json:"repoId"`
	More      []string     `json:"more"` // other repositories that it is about
	Name      string       `json:"name"`
	Prompt    string       `json:"prompt"`
	Agents    []AgentCount `json:"agents"`
	Subagents bool         `json:"subagents"`
	Delegate  bool         `json:"delegate"`
	Planning  bool         `json:"planning"` // only make a plan, until the user approves it
	// With a lead there is one workspace: the lead splits the task among the team.
	Lead      *store.Member  `json:"lead"`
	Team      []store.Member `json:"team"`
	PlanFirst bool           `json:"planFirst"`
	Decides   bool           `json:"decides"`   // the lead answers most permissions of its helpers
	AutoModel bool           `json:"autoModel"` // the lead chooses models, where the user has not
	// Levels is how deep helpers may nest: 1 if only the lead may start some.
	Levels int `json:"levels"`
}

// CreateTask starts one workspace per requested agent, all with the same prompt.
func (h *Hub) CreateTask(req NewTask) ([]store.Workspace, error) {
	var repo store.Repo
	var err error
	if req.RepoID == Scratch {
		repo, err = h.scratch()
	} else {
		repo, err = h.repo(req.RepoID)
	}
	if err != nil {
		return nil, err
	}
	var plan []string
	var models []string
	for _, a := range req.Agents {
		if err := h.agents.Check(a.Agent); err != nil {
			return nil, err
		}
		if err := h.agents.CheckModel(a.Agent, a.Model); err != nil {
			return nil, err
		}
		if req.Planning && !h.agents.CanPlan(a.Agent) {
			return nil, fmt.Errorf("%s cannot be kept from changing files while it plans", h.agents.Get(a.Agent).Name)
		}
		if a.Count < 1 || len(plan)+a.Count > maxFanOut {
			return nil, fmt.Errorf("start between 1 and %d agents", maxFanOut)
		}
		for range a.Count {
			plan, models = append(plan, a.Agent), append(models, a.Model)
		}
	}
	var lead store.Terminal
	if req.Lead != nil {
		if len(plan) > 0 || len(req.Team) == 0 {
			return nil, errors.New("a team needs one lead and at least one member")
		}
		for _, m := range append([]store.Member{*req.Lead}, req.Team...) {
			if err := h.agents.CheckMember(m); err != nil {
				return nil, err
			}
		}
		if strings.TrimSpace(req.Prompt) == "" {
			return nil, errors.New("describe the task")
		}
		for i, m := range req.Team {
			req.Team[i].As = shorten(strings.Join(strings.Fields(m.As), "-"), 60)
		}
		go h.refreshUsage(agent.Watched)
		plan = []string{req.Lead.Agent}
		lead = store.Terminal{Model: req.Lead.Model, Team: req.Team, PlanFirst: req.PlanFirst, Decides: req.Decides, AutoModel: req.AutoModel, Levels: min(max(req.Levels, 1), maxLevels)}
	}
	if len(plan) == 0 {
		plan = []string{agent.Shell}
	}
	prompt := strings.TrimSpace(req.Prompt)
	name := strings.TrimSpace(req.Name)
	named := name != ""
	if name == "" {
		first, _, _ := strings.Cut(prompt, "\n")
		name = shorten(first, 60)
	}
	seed := slug(name)
	if seed == "" {
		seed = randomName()
	}
	if name == "" {
		name = seed
	}
	made, task := []store.Workspace{}, store.NewID()
	for i, id := range plan {
		w, err := h.createWorkspace(repo, store.Workspace{TaskID: task, Name: name, Named: named, Base: repo.BaseBranch}, seed)
		if err != nil {
			return made, err
		}
		made = append(made, w)
		for _, other := range req.More {
			if _, err := h.AddSide(w.ID, other); err != nil {
				return made, err
			}
		}
		p := prompt
		if id == agent.Shell {
			p = ""
		}
		t := lead
		if i < len(models) {
			t.Model = models[i]
		}
		t.WorkspaceID, t.Agent, t.Prompt, t.Subagents, t.Delegate, t.Planning = w.ID, id, p, req.Subagents, req.Delegate, req.Planning && req.Lead == nil
		if _, err := h.OpenTerminal(t, repo.Setup); err != nil {
			return made, err
		}
	}
	return made, nil
}

// createWorkspace makes a new copy of the files for w, whose base is set.
func (h *Hub) createWorkspace(repo store.Repo, w store.Workspace, seed string) (store.Workspace, error) {
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	if repo.Folder && w.Parent == "" {
		if err := gitx.Snapshot(h.gitDir(repo)); err != nil {
			return store.Workspace{}, err
		}
	}
	dir := filepath.Join(h.home, "worktrees", repo.Name+"-"+repo.ID)
	branch, path := "", ""
	for i := 1; ; i++ {
		s := seed
		if i > 1 {
			s = fmt.Sprintf("%s-%d", seed, i)
		}
		branch, path = "nw/"+s, filepath.Join(dir, s)
		if _, err := os.Lstat(path); os.IsNotExist(err) && !gitx.BranchExists(h.gitDir(repo), branch) {
			break
		}
	}
	if err := gitx.AddWorktree(h.gitDir(repo), path, branch, w.Base); err != nil {
		return store.Workspace{}, err
	}
	w.ID, w.RepoID, w.Branch, w.Path, w.CreatedAt = store.NewID(), repo.ID, branch, path, time.Now()
	kept := w
	err := h.store.Update(func(d *store.Data) error { d.Workspaces = append(d.Workspaces, &kept); return nil })
	h.changed()
	return w, err
}

// RemoveWorkspace reports whether the branch was kept because it holds commits
// that its base does not have.
func (h *Hub) RemoveWorkspace(id string, force bool) (keptBranch bool, err error) {
	w, repo, err := h.workspace(id)
	if err != nil {
		return false, err
	}
	if w.Main {
		return false, errors.New("the main checkout cannot be removed, remove the repository instead")
	}
	if !force {
		// Look before stopping the agents, so a refusal leaves everything running.
		for _, p := range h.places(id) {
			if _, err := os.Stat(p.Path); err != nil {
				continue
			}
			dirty, err := gitx.Dirty(p.Path)
			if err != nil {
				return false, err
			}
			if dirty {
				return false, errors.New("the workspace has uncommitted changes")
			}
			if r, err := h.repo(p.RepoID); err != nil {
				return false, err
			} else if r.Folder { // nobody could find a branch that is left behind
				if d, err := gitx.Diff(p.Path, p.Base); err != nil || d.Commits > 0 {
					return false, errors.Join(err, errors.New("the workspace has results that were not applied"))
				}
			}
		}
	}
	if !force && !w.Accepted { // what the lead has left out of an applied result is its decision
		var left []string
		for _, t := range h.crewIn(id) {
			if files := h.unmerged(t); len(files) > 0 {
				left = append(left, t.Name+" ("+strings.Join(files, ", ")+")")
			}
		}
		if len(left) > 0 {
			return false, errors.New("helpers have results that were not taken over: " + strings.Join(left, "; "))
		}
	}
	h.stopWorkspace(id)
	h.store.View(func(d *store.Data) {
		for _, t := range d.Terminals {
			if t.WorkspaceID == id {
				os.RemoveAll(h.looksOf(t.ID))
				h.tokens.forget(t.ID)
				h.feed.forget(t.ID)
			}
		}
	})
	for _, c := range h.copies(id) { // the lead has taken from them what it wanted
		if _, err := h.RemoveWorkspace(c, true); err != nil {
			return false, err
		}
	}
	left := false
	for _, s := range h.sides(id) {
		kept, err := h.RemoveWorkspace(s.ID, force)
		if err != nil {
			return false, err
		}
		left = left || kept
	}
	h.removeGuard(id)
	h.forgetMarks(w, repo)
	h.repoMu.Lock()
	keptBranch, err = gitx.RemoveWorktree(h.gitDir(repo), w.Path, w.Branch, w.Base, force)
	if err == nil && keptBranch && (repo.Folder || w.Parent != "") {
		keptBranch, err = false, gitx.DeleteBranch(h.gitDir(repo), w.Branch)
	}
	h.repoMu.Unlock()
	defer h.changed()
	if err != nil {
		return false, err
	}
	return keptBranch || left, h.store.Update(func(d *store.Data) error { dropWorkspace(d, id); return nil })
}

// copies lists the workspaces of the helpers that belong to a workspace.
func (h *Hub) copies(id string) (ids []string) {
	h.store.View(func(d *store.Data) {
		for _, w := range d.Workspaces {
			if w.Parent == id {
				ids = append(ids, w.ID)
			}
		}
	})
	return
}

func dropWorkspace(d *store.Data, id string) {
	d.Workspaces = store.Remove(d.Workspaces, func(w *store.Workspace) bool { return w.ID == id })
	d.Terminals = store.Remove(d.Terminals, func(t *store.Terminal) bool { return t.WorkspaceID == id })
	d.Notes = store.Remove(d.Notes, func(n *store.Note) bool { return n.WorkspaceID == id })
}

func (h *Hub) stopWorkspace(id string) {
	var ids []string
	h.store.View(func(d *store.Data) {
		for _, t := range d.Terminals {
			if t.WorkspaceID == id {
				ids = append(ids, t.ID)
			}
		}
	})
	h.stopSessions(ids)
}

func (h *Hub) stopSessions(ids []string) {
	var wg sync.WaitGroup
	for _, id := range ids {
		h.mu.Lock()
		s := h.sessions[id]
		h.mu.Unlock()
		if s != nil {
			wg.Go(s.Stop)
		}
	}
	wg.Wait()
	h.mu.Lock()
	for _, id := range ids {
		delete(h.sessions, id)
		delete(h.unread, id)
		delete(h.lastSeen, id)
		delete(h.answers, id)
		delete(h.halted, id)
	}
	h.mu.Unlock()
}

// Close stops every terminal.
func (h *Hub) Close() {
	h.mu.Lock()
	h.closing = true
	h.endChecks()
	var ids []string
	for id := range h.sessions {
		ids = append(ids, id)
	}
	h.mu.Unlock()
	told := make(chan struct{})
	go func() { h.push.Load().leave(); close(told) }()
	h.stopSessions(ids)
	h.closePages()
	<-told
	h.syncs.soon.Wait()
	// What helpers have answered in this moment is not lost.
	kept := make(chan struct{})
	go func() { h.watches.Wait(); close(kept) }()
	select {
	case <-kept:
	case <-time.After(5 * time.Second):
	}
	h.store.Close()
}

// ---- terminals ----

// OpenTerminal starts t, of which the caller sets what to run and where.
func (h *Hub) OpenTerminal(t store.Terminal, setup string) (store.Terminal, error) {
	w, repo, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return store.Terminal{}, err
	}
	now := time.Now()
	if t.ID == "" {
		t.ID = store.NewID()
	}
	t.Prompt, t.CreatedAt, t.StartedAt = strings.TrimSpace(t.Prompt), now, now
	h.unarchive(t.WorkspaceID)
	t.Planned, t.Account = t.Planning, h.agents.Account(t.Agent)
	t.Briefed = t.Prompt != "" && len(h.Tools(t)) > 0
	t.Command = ourName
	_, t.Recalled = h.past(t, w, repo)
	if h.agents.PicksSession(t.Agent) {
		t.SessionID = agent.NewSession()
	}
	if t.Prompt != "" {
		h.mark(t)
	}
	if err := h.launch(t, w, repo, setup, false); err != nil {
		return t, err
	}
	t.Dirs, _ = h.more(w)
	kept := t // the store may change its record while the caller reads t
	err = h.store.Update(func(d *store.Data) error { d.Terminals = append(d.Terminals, &kept); return nil })
	if err != nil {
		h.stopSessions([]string{t.ID})
	}
	h.changed()
	return t, err
}

// The setup script is trusted: the user typed it into the repository settings.
// It arrives in the environment, never spliced into this text.
const setupWrapper = `printf '\033[2m[tengen] running setup…\033[0m\n'
"$TENGEN_SH" -ec "$TENGEN_SETUP" || { code=$?; printf '\033[31m[tengen] setup failed (exit %s)\033[0m\n' "$code"; exit "$code"; }
unset TENGEN_SETUP TENGEN_SH
exec "$@"`

// suggestVar lets Claude Code suggest what the user may say next.
const suggestVar = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"

const ourName = "tengen"

const agyReportsVar = "AGY_CLI_OSC7501"

func (h *Hub) launch(t store.Terminal, w store.Workspace, repo store.Repo, setup string, resume bool) error {
	start := agent.Start{Agent: t.Agent, Prompt: t.Prompt, Session: t.SessionID, Resume: resume, Worktree: !w.Main, Model: t.Model, Subagents: t.Subagents && !resume, Planning: t.Planning, Planned: t.Planned}
	if !resume {
		start.Role, start.Team, start.PlanFirst = h.role(t), t.Team, t.PlanFirst
		start.Usage = h.agents.TeamUsage(t.Team)
		if start.Role == agent.Helper {
			start.Context = h.teamContext(t, false)
		} else if isLead(t) {
			start.PlanFirst, start.Agreed = t.PlanFirst, t.PlanState == "approved"
			start.Context = h.stands(t)
			start.Records = h.recorded(t)
			start.Models = h.modelChoices(t)
		}
		if left := max(maxPrompt-len([]rune(t.Prompt)), 1000); len([]rune(start.Context)) > left {
			start.Context = cutAt(start.Context, left) + "\n\n[Tengen] Cut off here. Read all of it with brief."
		}
	}
	if !resume {
		start.Past, _ = h.past(t, w, repo)
		start.Check, start.AskFirst = repo.Check, repo.Ask
		start.Remote = !repo.Folder && !repo.Scratch && gitx.RemoteOf(repo.Path, repo.BaseBranch).Name != ""
	}
	dirs, about := h.more(w)
	start.Dirs = dirs
	if !resume { // else it has been told, or the message says what is new
		start.Repos = about
	}
	ask, checkouts, guarded := repo.Ask, []string{h.gitAt(w, repo)}, cmp.Or(repo.ID, "none")
	for _, dir := range dirs {
		checkouts, guarded = append(checkouts, dir), w.ID
		for _, r := range about {
			if r.Dir == dir {
				ask = strings.TrimSpace(ask + "\n" + r.AskFirst)
			}
		}
	}
	setup, prepared := h.setupOf(w.ID, setup)
	useful := len(h.Tools(t)) > 0
	start.Extra = h.agents.Connect(t.Agent, map[string]string{"TENGEN_HOME": h.home, "TENGEN_TERMINAL_ID": t.ID, "TENGEN_REPO_PATH": repo.Path}, w.Path, useful, t.Planning)
	start.Extra = append(start.Extra, h.agents.AskFirst(t.Agent, ask)...)
	start.Extra = append(start.Extra, h.agents.CompactArgs(t.Agent, t.CompactAt)...)
	start.Extra = append(start.Extra, h.agents.EffortArgs(t.Agent, t.Effort)...)
	start.Delegate = useful && (!resume || !t.Briefed && !isLead(t) && t.Parent == "")
	if start.Delegate && t.Prompt != "" && !t.Briefed {
		if err := h.editTerminal(t.ID, func(t *store.Terminal) { t.Briefed = true }); err != nil {
			return err
		}
	}
	if resume && t.Agent == "antigravity" && useful && t.Command == "" && t.Prompt != "" {
		start.Prompt += agent.Renamed // it runs our program by a name that it was told in the beginning
		if err := h.editTerminal(t.ID, func(x *store.Terminal) { x.Command = ourName }); err != nil {
			return err
		}
	}
	argv, err := h.agents.Argv(start)
	if err != nil {
		return err
	}
	env := append(cleanEnv(os.Environ()), "TERM=xterm-256color", "COLORTERM=truecolor", "TERM_PROGRAM=tengen",
		"TENGEN_HOME="+h.home, "TENGEN_WORKSPACE_ID="+w.ID, "TENGEN_TERMINAL_ID="+t.ID, "TENGEN_REPO_PATH="+repo.Path,
		"NARWHAL_REPO_PATH="+repo.Path) // for setup scripts from before the program had this name
	if t.Agent != agent.Shell { // what the user starts there by hand is not a conversation of Tengen
		env = append(env, "TENGEN_AGENT="+t.Agent)
		guard := filepath.Join(h.home, "guards", guarded+".gitconfig")
		if err := gitx.Guard(checkouts, guard); err != nil {
			fmt.Fprintln(os.Stderr, "tengen: agents can upload by themselves:", err)
		} else {
			env = append(env, "GIT_CONFIG_SYSTEM="+guard)
		}
	}
	suggests := t.Agent == "claude" && t.Parent == ""
	if _, set := os.LookupEnv(suggestVar); suggests && !set {
		env = append(env, suggestVar+"=true")
	}
	// It asks first whether the terminal wants its reports, and the console of
	// Windows can lose the answer.
	if _, set := os.LookupEnv(agyReportsVar); t.Agent == "antigravity" && !set {
		env = append(env, agyReportsVar+"=on")
	}
	if exe, err := os.Executable(); err == nil {
		// Lets agents call the tengen CLI to start and watch other agents. The
		// downloaded Node.js comes last, so it never replaces the user's own.
		sep := string(os.PathListSeparator)
		env = append(env, "PATH="+os.Getenv("PATH")+sep+filepath.Dir(exe)+sep+h.programs())
	}
	if env, err = h.agents.WithAccount(env, t.Agent, t.Account); err != nil {
		return err
	}
	if strings.TrimSpace(setup) != "" {
		sh, err := tools.Shell(gitx.Program())
		if err != nil {
			return err
		}
		env = append(env, "TENGEN_SETUP="+setup, "TENGEN_SH="+sh)
		argv = append([]string{sh, "-c", setupWrapper, "tengen"}, argv...)
	}
	h.tokens.restart(t.ID, resume)
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return errors.New("the daemon is shutting down")
	}
	s, err := term.Start(term.Options{Argv: argv, Dir: w.Path, Env: env, Agent: t.Agent != agent.Shell,
		Task: t.Prompt != "" && h.agents.Get(t.Agent).Reports,
		Answered: func() bool {
			turns, err := h.Result(t.ID)
			return err == nil && len(turns) > 0 && (turns[len(turns)-1].Answer != "" || turns[len(turns)-1].Failed != "") && len(turns[len(turns)-1].Open) == 0
		},
		Asked:    func(p *term.Prompt, msg string) (string, string, string) { return h.whatAsked(t.ID, p, msg) },
		Suggests: suggests,
		OnChange: func() { h.sessionChanged(t.ID, t.Parent != "") }})
	if err != nil {
		return fmt.Errorf("start %s: %w", t.Agent, err)
	}
	h.sessions[t.ID] = s
	delete(h.unread, t.ID)
	delete(h.lastSeen, t.ID)
	return errors.Join(h.setReady(true, prepared...), h.store.Update(func(d *store.Data) error {
		if x := store.Find(d.Terminals, func(x *store.Terminal) bool { return x.ID == t.ID }); x != nil {
			x.Dirs, x.CompactSet, x.EffortSet = dirs, t.CompactAt, t.Effort
		}
		return nil
	}))
}

// programs are the folders with what Tengen has downloaded.
func (h *Hub) programs() string {
	return tools.NodeBin(h.home) + string(os.PathListSeparator) + filepath.Dir(gitx.Program())
}

func (h *Hub) withPrograms(env []string) []string {
	return append(env, "PATH="+os.Getenv("PATH")+string(os.PathListSeparator)+h.programs())
}

// cleanEnv drops markers of an agent that the daemon itself was started from;
// they would make a child agent believe it is nested.
func cleanEnv(env []string) []string {
	var out []string
	for _, kv := range env {
		switch k, _, _ := strings.Cut(kv, "="); k {
		case "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CLAUDE_CODE_SESSION_ID", "CLAUDE_CODE_CHILD_SESSION",
			"TMUX", "TMUX_PANE", "TERM", "COLORTERM", "TERM_PROGRAM", "TERM_PROGRAM_VERSION",
			"TENGEN_WORKSPACE_ID", "TENGEN_TERMINAL_ID", "TENGEN_AGENT", "TENGEN_SETUP", "TENGEN_SH", "TENGEN_REPO_PATH", "TENGEN_HOME",
			"NARWHAL_WORKSPACE_ID", "NARWHAL_TERMINAL_ID", "NARWHAL_REPO_PATH", "NARWHAL_HOME":
		default:
			out = append(out, kv)
		}
	}
	return out
}

// A delegated agent is quiet: only its questions are news to the user.
func (h *Hub) sessionChanged(id string, quiet bool) {
	h.mu.Lock()
	if s := h.sessions[id]; s != nil {
		info := s.Info()
		st := info.Status
		if info.Exited {
			st = exitStatus(info)
		}
		if st.State != h.lastSeen[id] {
			h.lastSeen[id] = st.State
			delete(h.stuck, id)
			quiet := quiet || h.besides.compacting[id] != nil || h.besides.rewinding[id]
			h.unread[id] = st.State == status.Blocked || !quiet && (st.State == status.Done || st.State == status.Error)
			if t, err := h.terminal(id); err == nil && (isLead(t) && t.Parent == "" || h.checked(t)) && st.State == status.Done && !info.Exited && !quiet {
				h.unread[id] = false // until it is sure
				go h.checkEnd(id)
			}
			if st.State == status.Done || st.State == status.Idle || st.State == status.Error {
				go h.sendQueued(id)
			}
			sure := h.unread[id] && st.State == status.Done && !info.Exited
			if sure {
				h.unread[id] = false // until the transcript says that it did not fail
			}
			if st.State != status.Working {
				go func() {
					h.Result(id)
					if sure {
						h.mu.Lock()
						h.unread[id] = h.lastSeen[id] == status.Done || h.unread[id]
						h.mu.Unlock()
						h.changed()
					}
					// Some agents report first and write their transcript right after.
					time.Sleep(700 * time.Millisecond)
					h.Result(id)
				}()
			}
		}
	}
	h.mu.Unlock()
	h.changed()
}

func (h *Hub) session(id string) (*term.Session, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if s := h.sessions[id]; s != nil {
		return s, nil
	}
	return nil, errors.New("this terminal is not running")
}

func (h *Hub) MarkSeen(id string) {
	h.mu.Lock()
	was := h.unread[id]
	delete(h.unread, id)
	h.mu.Unlock()
	if was {
		h.changed()
	}
}

func (h *Hub) terminal(id string) (out store.Terminal, err error) {
	err = errNotFound
	h.store.View(func(d *store.Data) {
		if t := store.Find(d.Terminals, func(t *store.Terminal) bool { return t.ID == id }); t != nil {
			out, err = *t, nil
		}
	})
	return
}

// Result returns the conversation of an agent, as far as it can be read.
func (h *Hub) Result(id string) ([]result.Turn, error) {
	t, err := h.terminal(id)
	if err != nil {
		return nil, err
	}
	if !result.Supported(t.Agent) {
		return []result.Turn{}, nil
	}
	turns, err := h.readTurns(t)
	if err != nil {
		return nil, err
	}
	kept, gone, spent := h.apart(t, turns)
	turns = withoutNotes(kept)
	h.feed.count(id, turns, gone...)
	var last result.Turn
	if len(turns) > 0 {
		last = turns[len(turns)-1]
	}
	answer, failed := headline(last.Answer), result.Turn{Failed: last.Failed, Limit: last.Limit, Unfinished: last.Unfinished}
	if last.Failed != "" {
		answer = ""
	}
	h.mu.Lock()
	was := h.failed[id]
	changed := h.answers[id] != answer || was.Failed != failed.Failed || was.Unfinished != failed.Unfinished
	h.answers[id], h.failed[id] = answer, failed
	now := result.Turn{Holds: last.Holds, Room: last.Room, Compacted: last.Compacted, Model: last.Model}
	if before := h.besides.contexts[id]; now.Holds != before.Holds || now.Room != before.Room || now.Compacted != before.Compacted {
		h.besides.contexts[id], changed = now, true
	}
	h.besides.spent[id] = spent
	h.mu.Unlock()
	if changed {
		h.changed()
	}
	return append([]result.Turn{}, turns...), nil
}

// readTurns returns all requests in the transcript of an agent, also those that
// the user has gone back behind.
func (h *Hub) readTurns(t store.Terminal) ([]result.Turn, error) {
	if t.Fresh { // what it said before is another conversation
		return nil, nil
	}
	id := t.ID
	w, _, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return nil, err
	}
	h.findMu.Lock()
	defer h.findMu.Unlock()
	taken := map[string]bool{}
	h.store.View(func(d *store.Data) {
		for _, x := range d.Terminals {
			if x.ID != id && x.SessionID != "" {
				taken[x.SessionID] = true
			}
		}
	})
	q := result.Query{Agent: t.Agent, Dir: w.Path, Session: t.SessionID, Since: t.StartedAt, Taken: taken, Forks: t.Forks}
	if t.Parent != "" && w.Parent == "" {
		q.Ask = t.Prompt // several can start at once in one folder
	}
	turns, session, err := result.Read(q)
	if err != nil {
		return nil, err
	}
	if session != t.SessionID {
		if err := h.editTerminal(id, func(x *store.Terminal) { x.SessionID = session }); err != nil {
			return nil, err
		}
	}
	return turns, nil
}

// withoutNotes hides what Tengen itself said to the agent.
func withoutNotes(turns []result.Turn) (out []result.Turn) {
	for _, t := range turns {
		if rest, ok := strings.CutPrefix(t.Ask, "[Narwhal] "); ok { // our name in older conversations
			t.Ask = "[Tengen] " + rest
		}
		if n := len(out); n > 0 && (agent.WithoutNote(t.Ask) == wakeText || strings.HasPrefix(t.Ask, compactedText) || strings.HasPrefix(t.Ask, notYet)) {
			if t.Answer != "" {
				out[n-1].Answer = t.Answer
			}
			out[n-1].Failed, out[n-1].Limit, out[n-1].Unfinished, out[n-1].Open = t.Failed, t.Limit, t.Unfinished, t.Open
			out[n-1].Steps, out[n-1].End, out[n-1].Last = append(out[n-1].Steps, t.Steps...), t.End, t.Last
			out[n-1].Tokens, out[n-1].Requests = out[n-1].Tokens.Add(t.Tokens), append(out[n-1].Requests, t.Requests...)
			out[n-1].Holds, out[n-1].Room, out[n-1].Compacted = t.Holds, t.Room, t.Compacted
			continue
		}
		t.Ask = agent.WithoutNote(t.Ask)
		out = append(out, t)
	}
	return
}

var mdLink = regexp.MustCompile(`!?\[([^\]\n]*)\]\([^)\n]*\)`)

// headline is the first line of Markdown that reads as a sentence.
func headline(s string) string {
	s = mdLink.ReplaceAllString(s, "$1")
	for _, line := range strings.Split(s, "\n") {
		line = strings.TrimSpace(strings.NewReplacer("**", "", "`", "").Replace(line))
		if line = strings.TrimLeft(line, "#>-* "); line != "" && !strings.HasPrefix(line, "|") {
			return shorten(line, 160)
		}
	}
	return ""
}

func (h *Hub) editTerminal(id string, f func(*store.Terminal)) error {
	return h.store.Update(func(d *store.Data) error {
		t := store.Find(d.Terminals, func(t *store.Terminal) bool { return t.ID == id })
		if t == nil {
			return errNotFound
		}
		f(t)
		return nil
	})
}

// canContinue tells whether a conversation can be opened again.
func (h *Hub) canContinue(t store.Terminal) error {
	if t.Fresh || t.Until != "" {
		return errSaySomething
	}
	if turns, err := h.Result(t.ID); err != nil || result.Supported(t.Agent) && len(turns) == 0 {
		return errors.Join(err, errors.New("this agent stopped before its conversation began, start it over"))
	}
	t, err := h.terminal(t.ID) // with the id that was found
	if err != nil {
		return err
	}
	if t.SessionID == "" || !h.agents.CanResume(t.Agent) {
		return errors.New("this agent has stopped and cannot continue its conversation")
	}
	return nil
}

// Send types a message into an agent. One that has stopped is started again
// with its old conversation, so the message is never lost on a dead terminal.
func (h *Hub) Send(id, text string) error {
	if s, err := h.session(id); err == nil && !s.Info().Exited {
		return s.Send(text)
	}
	h.startMu.Lock()
	defer h.startMu.Unlock()
	if s, err := h.session(id); err == nil && !s.Info().Exited {
		return s.Send(text) // another message was faster
	}
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	if err := h.canContinue(t); err != nil {
		return err
	}
	if t, err = h.terminal(id); err != nil {
		return err
	}
	if t.Prompt = strings.TrimSpace(text); t.Prompt == "" {
		return errors.New("empty message")
	}
	if !h.agents.TypedOnly(t.Agent) || !agent.IsCommand(text) {
		return h.relaunch(t, true)
	}
	t.Prompt = ""
	if err := h.relaunch(t, true); err != nil {
		return err
	}
	s, err := h.session(id)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(h.checks, 30*time.Second)
	defer cancel()
	if err := h.settled(ctx, id, s); err != nil {
		return err
	}
	return s.Send(text)
}

// settled waits until an agent that was just opened takes messages.
func (h *Hub) settled(ctx context.Context, id string, s *term.Session) error {
	return h.until(ctx, func() bool {
		x, ok := h.view(id)
		return !ok || !x.Running || s.Settle(2*time.Second) == nil
	})
}

func (h *Hub) relaunch(t store.Terminal, resume bool) error {
	w, repo, err := h.workspace(t.WorkspaceID)
	if err != nil {
		return err
	}
	h.stopSessions([]string{t.ID})
	defer h.changed()
	t.Account = h.agents.Account(t.Agent)
	h.unarchive(t.WorkspaceID)
	if err := h.editTerminal(t.ID, func(x *store.Terminal) { x.Account = t.Account }); err != nil {
		return err
	}
	setup := ""
	if !resume && !w.Main { // it begins anew, and may not have got through before
		setup = repo.Setup
		for _, s := range h.sides(w.ID) {
			if err := h.setReady(false, s.ID); err != nil {
				return err
			}
		}
	}
	if err := h.launch(t, w, repo, setup, resume); err != nil {
		return err
	}
	h.crew.mu.Lock()
	news := len(h.crew.news[t.ID]) > 0
	h.crew.mu.Unlock()
	if news { // from before it stopped
		h.tell(t.ID, "")
	}
	return nil
}

// Restart runs a stopped terminal again, either reopening its conversation or
// from the beginning.
func (h *Hub) Restart(id string, resume bool) error {
	h.teamMu.Lock() // before the other one, as everywhere
	defer h.teamMu.Unlock()
	h.startMu.Lock()
	defer h.startMu.Unlock()
	t, err := h.terminal(id)
	if err != nil {
		return err
	}
	if t.Fresh || t.Until != "" {
		return errSaySomething
	}
	if resume {
		t.Prompt = "" // the conversation already has it
		return h.relaunch(t, true)
	}
	h.stopSessions([]string{id})
	t.StartedAt, t.SessionID = time.Now(), ""
	if h.agents.PicksSession(t.Agent) {
		t.SessionID = agent.NewSession() // an id can only be used for one new conversation
	}
	if err := h.editTerminal(id, func(x *store.Terminal) { x.StartedAt, x.SessionID = t.StartedAt, t.SessionID }); err != nil {
		return err
	}
	if t.Prompt != "" && t.Parent == "" {
		h.markPiece(t, "")
	}
	return h.relaunch(t, false)
}

func (h *Hub) CloseTerminal(id string) error {
	if _, err := h.terminal(id); err != nil {
		return err
	}
	ids := []string{id}
	for _, t := range h.crewOf(id) {
		ids = append(ids, t.ID)
	}
	h.stopSessions(ids)
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		d.Terminals = store.Remove(d.Terminals, func(t *store.Terminal) bool { return t.ID == id })
		return nil
	})
}

// ---- review ----

func (h *Hub) AddNote(n store.Note) (store.Note, error) {
	if _, _, err := h.workspace(n.WorkspaceID); err != nil {
		return n, err
	}
	n.Body = strings.TrimSpace(n.Body)
	if n.Body == "" || n.File == "" || n.Line < 1 || (n.Side != "new" && n.Side != "old") {
		return n, errors.New("a note needs a file, a line and a text")
	}
	n.ID = store.NewID()
	defer h.changed()
	return n, h.store.Update(func(d *store.Data) error { d.Notes = append(d.Notes, &n); return nil })
}

func (h *Hub) RemoveNote(id string) error {
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		d.Notes = store.Remove(d.Notes, func(n *store.Note) bool { return n.ID == id })
		return nil
	})
}

// SendNotes hands all notes of a workspace to an agent and clears them.
func (h *Hub) SendNotes(workspaceID, terminalID string) error {
	t, err := h.terminal(terminalID)
	if err != nil {
		return err
	}
	var notes []store.Note
	for i, p := range h.places(t.WorkspaceID) {
		if p.ID != workspaceID && workspaceID != t.WorkspaceID {
			continue
		}
		h.store.View(func(d *store.Data) {
			for _, n := range d.Notes {
				if n.WorkspaceID == p.ID {
					note := *n
					if i > 0 { // it is not where the agent runs
						note.File = filepath.Join(p.Path, filepath.FromSlash(n.File))
					}
					notes = append(notes, note)
				}
			}
		})
	}
	if len(notes) == 0 {
		return errors.New("there are no notes to send")
	}
	s, err := h.session(terminalID)
	if err != nil {
		return err
	}
	if s.Info().Status.State != status.Working {
		h.mark(t)
	}
	if err := s.Send(formatNotes(notes)); err != nil {
		return err
	}
	sent := map[string]bool{}
	for _, n := range notes {
		sent[n.ID] = true
	}
	defer h.changed()
	return h.store.Update(func(d *store.Data) error {
		d.Notes = store.Remove(d.Notes, func(n *store.Note) bool { return sent[n.ID] })
		return nil
	})
}

func formatNotes(notes []store.Note) string {
	var b strings.Builder
	fmt.Fprintf(&b, "I reviewed your changes. Please address each of the %d review note(s) below:\n", len(notes))
	for i, n := range notes {
		where := ""
		if n.Side == "old" {
			where = " (removed line, old numbering)"
		}
		fmt.Fprintf(&b, "\n%d. %s:%d%s\n", i+1, n.File, n.Line, where)
		if code := strings.TrimSpace(n.Code); code != "" {
			fmt.Fprintf(&b, "   > %s\n", shorten(code, 200))
		}
		b.WriteString("   " + strings.ReplaceAll(n.Body, "\n", "\n   ") + "\n")
	}
	return b.String()
}

func (h *Hub) merge(w store.Workspace, repo store.Repo) (before string, err error) {
	if w.Main {
		return "", errors.New("this is the main checkout")
	}
	dirty, err := gitx.Dirty(w.Path)
	if err != nil {
		return "", err
	}
	if dirty {
		return "", errors.New("commit the changes in this workspace first")
	}
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	if repo.Folder {
		if err := gitx.Snapshot(h.gitDir(repo)); err != nil {
			return "", err
		}
		if err := gitx.Update(w.Path, w.Base); err != nil {
			return "", err
		}
	}
	if before, err = gitx.Head(h.gitDir(repo)); err != nil {
		return "", err
	}
	return before, gitx.Merge(h.gitDir(repo), w.Branch, w.Base)
}

// deliver applies the work of a team as one commit, without the many small
// ones that lead and helpers passed around.
func (h *Hub) deliver(w store.Workspace, repo store.Repo, title string) (before string, err error) {
	h.teamMu.Lock() // always before repoMu
	defer h.teamMu.Unlock()
	h.repoMu.Lock()
	defer h.repoMu.Unlock()
	if repo.Folder {
		if err := gitx.Snapshot(h.gitDir(repo)); err != nil {
			return "", err
		}
	}
	if before, err = gitx.Head(h.gitDir(repo)); err != nil {
		return "", err
	}
	return before, gitx.Deliver(h.gitDir(repo), w.Path, w.Base, title)
}

func (h *Hub) commitAndMerge(w store.Workspace, repo store.Repo, title string) (before string, err error) {
	dirty, err := gitx.Dirty(w.Path)
	if err != nil {
		return "", err
	}
	if dirty {
		if err := gitx.Commit(w.Path, title); err != nil {
			return "", err
		}
	}
	// What was added and taken out again would stay in the history for all to
	// read. One commit with the result does not have it.
	if hidden, err := gitx.Buried(w.Path, w.Base); err == nil && len(hidden) > 0 {
		return h.deliver(w, repo, title)
	}
	return h.merge(w, repo)
}

// accept commits whatever a workspace has and merges it into its base branch.
// If the project has a check it has to pass, unless the user wants it anyway.
func (h *Hub) accept(id string, anyway bool, now time.Time) (out AcceptResult, err error) {
	w, repo, err := h.workspace(id)
	if err != nil {
		return out, err
	}
	if w.Main {
		return out, errors.New("this is the main checkout")
	}
	if repo.Scratch {
		return out, errors.New("this conversation has no folder, download its files instead")
	}
	if anyway {
		if w.Check != nil && w.Check.Command == strings.TrimSpace(repo.Check) {
			out.Check = w.Check
		}
	} else if out.Check, err = h.passes(w, repo); err != nil || out.Check != nil && !out.Check.OK {
		return out, err
	}
	made := h.outcome(w)
	title := made.titled(w)
	made.check = out.Check
	before := ""
	if len(h.copies(id)) > 0 {
		before, err = h.deliver(w, repo, title)
	} else {
		before, err = h.commitAndMerge(w, repo, title)
	}
	if err != nil {
		return out, err
	}
	entry, err := h.keepRecord(w, repo, made, title, now)
	if err != nil { // the files are where they belong, and that is what counts
		fmt.Fprintln(os.Stderr, "tengen: the record of the project was not written:", err)
	}
	after, err := gitx.Head(h.gitDir(repo))
	if err != nil {
		return out, err
	}
	out.Accepted = true
	defer h.changed()
	defer h.lookSoon(repo) // when it is noted down
	return out, h.store.Update(func(d *store.Data) error {
		if w := store.Find(d.Workspaces, func(w *store.Workspace) bool { return w.ID == id }); w != nil {
			w.Accepted, w.AcceptedAt, w.Undone = true, &now, ""
			if before != after {
				w.Applied = append(w.Applied, store.Applied{At: now, Before: before, After: after, Entry: entry, Title: title})
			}
		}
		return nil
	})
}

// ---- names ----

var notSlug = regexp.MustCompile(`[^a-z0-9]+`)

func slug(s string) string {
	s = strings.Trim(notSlug.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if len(s) > 32 {
		s = s[:32]
		if i := strings.LastIndexByte(s, '-'); i > 12 {
			s = s[:i]
		}
	}
	return strings.Trim(s, "-")
}

func shorten(s string, n int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= n {
		return string(r)
	}
	return string(r[:n-1]) + "…"
}

func randomName() string {
	a := []string{"amber", "brisk", "calm", "coral", "dusky", "early", "foggy", "gentle", "lunar", "misty", "polar", "quiet", "silver", "swift", "tidal"}
	b := []string{"bay", "cove", "current", "delta", "fjord", "gull", "harbor", "isle", "kelp", "lagoon", "otter", "reef", "shoal", "tide", "wave"}
	return a[rand.IntN(len(a))] + "-" + b[rand.IntN(len(b))]
}
