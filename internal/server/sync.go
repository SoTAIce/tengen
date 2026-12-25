package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"sync"
	"time"

	"tengen/internal/gitx"
	"tengen/internal/store"
)

// What is on GitHub, or wherever a repository comes from, and what is only here.
// Tengen looks when somebody is about to need it. It changes nothing by itself:
// to bring new things here, and to upload, are decisions of the user. No agent
// can take them.

const (
	lookAgain   = time.Minute // not more often than that, unless the user asks
	lookFor     = time.Minute
	waitForUser = 5 * time.Minute // a sign-in can come up
	uploadFor   = 30 * time.Minute
)

// Sync is what clients see of it.
type Sync struct {
	Name    string          `json:"name,omitempty"` // such as owner/name; empty if there is no other place
	Page    string          `json:"page,omitempty"` // of the repository, if it is on GitHub
	Branch  string          `json:"branch,omitempty"`
	Here    string          `json:"here,omitempty"` // the branch on this computer, if it has another name
	To      string          `json:"to,omitempty"`   // where an upload goes, if that is another repository
	Head    string          `json:"head,omitempty"`
	Up      int             `json:"up,omitempty"`   // commits that are only here
	Down    int             `json:"down,omitempty"` // and only there
	Ups     []gitx.Change   `json:"ups,omitempty"`
	Downs   []gitx.Change   `json:"downs,omitempty"`
	Files   int             `json:"files,omitempty"`
	Secrets []string        `json:"secrets,omitempty"`
	Buried  []string        `json:"buried,omitempty"`  // files like those that are only in the history
	Aside   string          `json:"aside,omitempty"`   // the branch there that has all of it
	Of      []string        `json:"of,omitempty"`      // the workspaces whose results are among Up
	Unsaved int             `json:"unsaved,omitempty"` // files that no commit has, and so no copy either
	At      time.Time       `json:"at,omitzero"`       // when it was last asked
	Error   *gitx.SyncError `json:"error,omitempty"`   // why it could not be asked
	Looking bool            `json:"looking,omitempty"`
}

type syncs struct {
	mu    sync.Mutex
	by    map[string]*Sync
	tried map[string]time.Time
	busy  map[string]*sync.Mutex // two at a time get in each other's way
	soon  sync.WaitGroup         // what the program must not end in the middle of
}

func newSyncs() *syncs {
	return &syncs{by: map[string]*Sync{}, tried: map[string]time.Time{}, busy: map[string]*sync.Mutex{}}
}

func (s *syncs) all() map[string]Sync {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Sync{}
	for id, x := range s.by {
		out[id] = *x
	}
	return out
}

func (s *syncs) forget(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.by, id)
	delete(s.tried, id)
}

func (s *syncs) turn(id string) *sync.Mutex {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy[id] == nil {
		s.busy[id] = &sync.Mutex{}
	}
	return s.busy[id]
}

func (s *syncs) set(id string, f func(x *Sync)) Sync {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.by[id] == nil {
		s.by[id] = &Sync{}
	}
	f(s.by[id])
	return *s.by[id]
}

func (h *Hub) syncable(id string) (store.Repo, error) {
	repo, err := h.repo(id)
	if err == nil && (repo.Folder || repo.Scratch) {
		err = errors.New("this folder is not a Git repository")
	}
	return repo, err
}

// compare looks at what is known here, without asking anybody.
func (h *Hub) compare(repo store.Repo) (Sync, error) {
	if !gitx.BranchExists(repo.Path, repo.BaseBranch) {
		bad := &gitx.SyncError{Code: "nobase", Detail: gitx.CurrentBranch(repo.Path)}
		defer h.changed()
		return h.syncs.set(repo.ID, func(x *Sync) { *x = Sync{Here: repo.BaseBranch, Error: bad} }), bad
	}
	r := gitx.RemoteOf(repo.Path, repo.BaseBranch)
	d, err := gitx.Compare(repo.Path, repo.BaseBranch, r)
	if err != nil {
		return Sync{}, err
	}
	unsaved := 0
	if gitx.CurrentBranch(repo.Path) == repo.BaseBranch {
		unsaved, _ = gitx.Unsaved(repo.Path)
	}
	name, page, to, here := "", "", "", ""
	if r.Name != "" {
		name, page = r.Place()
	}
	if r.To != "" {
		to, _ = gitx.Remote{URL: r.To}.Place()
	}
	if r.Branch != repo.BaseBranch {
		here = repo.BaseBranch
	}
	var of []string
	if d.Up > 0 {
		waits, err := gitx.Waiting(repo.Path, repo.BaseBranch, r)
		if err != nil {
			return Sync{}, err
		}
		h.store.View(func(data *store.Data) {
			for _, w := range data.Workspaces {
				if n := len(w.Applied); w.RepoID == repo.ID && (n > 0 && slices.Contains(waits, w.Applied[n-1].After) || w.Undone != "" && slices.Contains(waits, w.Undone)) {
					of = append(of, w.ID)
				}
			}
		})
	}
	defer h.changed()
	return h.syncs.set(repo.ID, func(x *Sync) {
		if x.Error != nil && x.Error.Code == "nobase" {
			x.Error = nil
		}
		*x = Sync{Name: name, Page: page, Branch: r.Branch, Here: here, To: to, Buried: d.Buried, Head: d.Head, Up: d.Up, Down: d.Down, Ups: d.Ups, Downs: d.Downs, Files: d.Files, Secrets: d.LikeSecrets, Aside: d.OnABranch, Of: of, Unsaved: unsaved,
			At: x.At, Error: x.Error, Looking: x.Looking}
	}), nil
}

// Look finds out what there is on the remote. With ask the user waits for it,
// so that it is asked in any case, and a sign-in may come up.
func (h *Hub) Look(ctx context.Context, id string, ask bool) (Sync, error) {
	repo, err := h.syncable(id)
	if err != nil {
		return Sync{}, err
	}
	turn := h.syncs.turn(id)
	turn.Lock()
	defer turn.Unlock()
	now, err := h.compare(repo)
	if err != nil || now.Name == "" {
		return now, err
	}
	h.syncs.mu.Lock()
	recent := time.Since(h.syncs.tried[id]) < lookAgain
	if !recent || ask {
		h.syncs.tried[id] = time.Now()
	}
	h.syncs.mu.Unlock()
	if recent && !ask {
		return now, nil
	}
	h.fetch(ctx, repo, ask)
	return h.compare(repo)
}

// fetch asks the remote and keeps what came of it. Whoever calls it has the
// turn of the repository.
func (h *Hub) fetch(ctx context.Context, repo store.Repo, ask bool) error {
	h.syncs.set(repo.ID, func(x *Sync) { x.Looking = true })
	h.changed()
	limit := lookFor
	if ask {
		limit = waitForUser
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), limit) // also if the page is closed
	defer cancel()
	err := gitx.Fetch(ctx, repo.Path, gitx.RemoteOf(repo.Path, repo.BaseBranch), ask)
	h.syncs.set(repo.ID, func(x *Sync) {
		x.Looking, x.Error = false, nil
		if bad := (*gitx.SyncError)(nil); errors.As(err, &bad) {
			x.Error = bad
		} else if err != nil {
			x.Error = &gitx.SyncError{Code: "other", Detail: err.Error()}
		} else {
			x.At = time.Now()
		}
	})
	return err
}

// Follow puts right that a branch has got another name, here or there. to is
// the name that the user was shown.
func (h *Hub) Follow(ctx context.Context, id, to string) (Sync, error) {
	repo, err := h.syncable(id)
	if err != nil {
		return Sync{}, err
	}
	turn := h.syncs.turn(id)
	turn.Lock()
	if !gitx.BranchExists(repo.Path, repo.BaseBranch) {
		err = gitx.CheckBranch(repo.Path, to)
		if err == nil {
			err = h.store.Update(func(d *store.Data) error {
				for _, r := range d.Repos {
					if r.ID == id {
						r.BaseBranch = to
					}
				}
				for _, w := range d.Workspaces { // what is under way ends up there as well
					if w.RepoID == id && w.Base == repo.BaseBranch {
						w.Base = to
					}
				}
				return nil
			})
			h.changed()
		}
	} else {
		err = gitx.Track(repo.Path, repo.BaseBranch, gitx.RemoteOf(repo.Path, repo.BaseBranch), to)
	}
	turn.Unlock()
	if err != nil {
		return Sync{}, err
	}
	return h.Look(ctx, id, true)
}

// Update brings what is new there into the folder of the user.
func (h *Hub) Update(id string) (Sync, error) {
	repo, err := h.syncable(id)
	if err != nil {
		return Sync{}, err
	}
	for _, t := range h.Snapshot().Terminals {
		if w, _, err := h.workspace(t.WorkspaceID); err == nil && w.Main && w.RepoID == id && t.Agent != "shell" && t.Running && (t.Status.State == "working" || t.Status.State == "blocked") {
			return Sync{}, &gitx.SyncError{Code: "busy"}
		}
	}
	h.repoMu.Lock()
	err = gitx.Forward(repo.Path, repo.BaseBranch, gitx.RemoteOf(repo.Path, repo.BaseBranch))
	h.repoMu.Unlock()
	now, err2 := h.compare(repo)
	return now, errors.Join(err, err2)
}

// UploadTo is what the user has decided. Head is what they saw.
type UploadTo struct {
	Head  string `json:"head"`
	Aside bool   `json:"aside"` // to a branch of its own
}

// Upload puts what is only here on the remote.
func (h *Hub) Upload(ctx context.Context, id string, to UploadTo) (Sync, error) {
	repo, err := h.syncable(id)
	if err != nil {
		return Sync{}, err
	}
	turn := h.syncs.turn(id)
	turn.Lock()
	defer turn.Unlock()
	now, err := h.compare(repo)
	if err != nil {
		return now, err
	}
	r := gitx.RemoteOf(repo.Path, repo.BaseBranch)
	switch {
	case r.Name == "":
		return now, &gitx.SyncError{Code: "missing"}
	case now.Head != to.Head:
		return now, &gitx.SyncError{Code: "changed"}
	case now.Up == 0:
		return now, nil
	case now.Down > 0 && !to.Aside:
		return now, &gitx.SyncError{Code: "both"}
	}
	// What is there may be new, or gone, since somebody has looked.
	if err := h.fetch(ctx, repo, true); err != nil {
		if bad := (*gitx.SyncError)(nil); !to.Aside || !errors.As(err, &bad) || bad.Code != "gone" {
			return now, err
		}
	}
	if now, err = h.compare(repo); err != nil {
		return now, err
	} else if now.Head != to.Head || now.Up == 0 {
		return now, &gitx.SyncError{Code: "changed"}
	} else if now.Down > 0 && !to.Aside {
		return now, &gitx.SyncError{Code: "behind"}
	}
	if to.Aside {
		r.Branch = fmt.Sprintf("tengen/%s-%.7s", time.Now().Format("0102"), now.Head)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), uploadFor) // also if the page is closed
	defer cancel()
	if err := gitx.Upload(ctx, repo.Path, now.Head, r); err != nil {
		if bad := (*gitx.SyncError)(nil); errors.As(err, &bad) && bad.Code == "behind" { // somebody was faster
			h.syncs.mu.Lock()
			delete(h.syncs.tried, id)
			h.syncs.mu.Unlock()
		}
		return now, err
	}
	h.syncs.set(id, func(x *Sync) { x.Error = nil })
	return h.compare(repo)
}

// compareAll finds out what is only here as far as it is known without asking
// anybody, so that it is not forgotten after a restart.
func (h *Hub) compareAll() {
	var repos []store.Repo
	h.store.View(func(d *store.Data) {
		for _, r := range d.Repos {
			repos = append(repos, *r)
		}
	})
	for _, r := range repos {
		h.lookSoon(r)
	}
}

// lookSoon is for when the base branch has changed here.
func (h *Hub) lookSoon(repo store.Repo) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if !h.closing {
		h.syncs.soon.Go(func() { h.lookAfter(repo) })
	}
}

func (h *Hub) lookAfter(repo store.Repo) {
	if repo.Folder || repo.Scratch {
		return
	}
	if _, err := h.compare(repo); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: cannot compare with the remote:", err)
	}
}
