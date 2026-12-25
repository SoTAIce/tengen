package server

import (
	"context"
	"errors"
	"fmt"
	"os"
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
	lookFor     = 20 * time.Second
	waitForUser = 3 * time.Minute // a sign-in can come up
)

// Sync is what clients see of it.
type Sync struct {
	Name    string          `json:"name,omitempty"` // such as owner/name; empty if there is no other place
	Page    string          `json:"page,omitempty"` // of the repository, if it is on GitHub
	Branch  string          `json:"branch,omitempty"`
	Head    string          `json:"head,omitempty"`
	Up      int             `json:"up,omitempty"`   // commits that are only here
	Down    int             `json:"down,omitempty"` // and only there
	Ups     []gitx.Change   `json:"ups,omitempty"`
	Downs   []gitx.Change   `json:"downs,omitempty"`
	Files   int             `json:"files,omitempty"`
	Secrets []string        `json:"secrets,omitempty"`
	Aside   string          `json:"aside,omitempty"`   // the branch there that has all of it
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
	r := gitx.RemoteOf(repo.Path, repo.BaseBranch)
	d, err := gitx.Compare(repo.Path, repo.BaseBranch, r)
	if err != nil {
		return Sync{}, err
	}
	unsaved := 0
	if gitx.CurrentBranch(repo.Path) == repo.BaseBranch {
		unsaved, _ = gitx.Unsaved(repo.Path)
	}
	name, page := "", ""
	if r.Name != "" {
		name, page = r.Place()
	}
	defer h.changed()
	return h.syncs.set(repo.ID, func(x *Sync) {
		*x = Sync{Name: name, Page: page, Branch: r.Branch, Head: d.Head, Up: d.Up, Down: d.Down, Ups: d.Ups, Downs: d.Downs, Files: d.Files, Secrets: d.LikeSecrets, Aside: d.OnABranch, Unsaved: unsaved,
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
	h.syncs.set(id, func(x *Sync) { x.Looking = true })
	h.changed()
	limit := lookFor
	if ask {
		limit = waitForUser
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	err = gitx.Fetch(ctx, repo.Path, gitx.RemoteOf(repo.Path, repo.BaseBranch), ask)
	h.syncs.set(id, func(x *Sync) {
		x.Looking, x.Error = false, nil
		if bad := (*gitx.SyncError)(nil); errors.As(err, &bad) {
			x.Error = bad
		} else if err != nil {
			x.Error = &gitx.SyncError{Code: "other", Detail: err.Error()}
		} else {
			x.At = time.Now()
		}
	})
	return h.compare(repo)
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
	if to.Aside {
		r.Branch = fmt.Sprintf("tengen/%s-%.7s", time.Now().Format("0102"), now.Head)
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), waitForUser) // also if the page is closed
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

// lookAfter is for when the base branch has changed here.
func (h *Hub) lookAfter(repo store.Repo) {
	if repo.Folder || repo.Scratch {
		return
	}
	if _, err := h.compare(repo); err != nil {
		fmt.Fprintln(os.Stderr, "tengen: cannot compare with the remote:", err)
	}
}
