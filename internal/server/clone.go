package server

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"tengen/internal/gitx"
	"tengen/internal/store"
	"tengen/internal/sys"
)

// A repository that is not on this computer yet can be downloaded. That happens
// in the background; the clients see how far it is.

const (
	downloadFor = 12 * time.Hour // it ends by itself long before if nothing arrives
	keepDone    = 10 * time.Minute
	mostBeside  = 500 // folders to look at next to those that are known
)

// Download is what clients see of one.
type Download struct {
	ID     string          `json:"id"`
	From   string          `json:"from"` // its address
	Name   string          `json:"name"`
	For    []string        `json:"for,omitempty"` // conversations that want to work on it
	At     int             `json:"percent"`
	Size   string          `json:"size,omitempty"`
	Path   string          `json:"path,omitempty"`   // when it is there
	RepoID string          `json:"repoId,omitempty"` // when it is in the list as well
	Error  *gitx.SyncError `json:"error,omitempty"`
}

// repoPrefs is what the user has set for all repositories.
type repoPrefs struct {
	Downloads string `json:"downloads,omitempty"` // where to
	GitHub    bool   `json:"github,omitempty"`    // Tengen may ask for the list of repositories
	Login     string `json:"login,omitempty"`
}

type downloads struct {
	mu    sync.Mutex
	list  []*Download
	stop  map[string]context.CancelFunc
	ended map[string]time.Time
	file  string
	prefs repoPrefs
	usual string // where to if nothing is set
}

func newDownloads(home string) *downloads {
	d := &downloads{stop: map[string]context.CancelFunc{}, ended: map[string]time.Time{}, file: filepath.Join(home, "repos.json")}
	if raw, err := os.ReadFile(d.file); err == nil {
		json.Unmarshal(raw, &d.prefs) // what cannot be read is as if nothing was set
	}
	if dir, err := sys.Documents(); err == nil {
		d.usual = filepath.Join(dir, "Tengen")
	}
	return d
}

func (d *downloads) get() repoPrefs {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.prefs
}

func (d *downloads) set(f func(p *repoPrefs)) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	now := d.prefs
	f(&now)
	raw, err := json.Marshal(now)
	if err == nil {
		err = store.WriteFile(d.file, raw)
	}
	if err == nil {
		d.prefs = now
	}
	return err
}

// downloadDir is where downloads go: where the user has said, or else next to
// the folder of the user's own that was added last.
func (h *Hub) downloadDir(repos []store.Repo) string {
	if set := h.downloads.get().Downloads; set != "" {
		return set
	}
	for _, r := range slices.Backward(repos) {
		if r.Got || r.Scratch {
			continue
		}
		if up := filepath.Dir(r.Path); h.canHold(up) {
			return up
		}
	}
	return h.downloads.usual
}

// canHold tells whether new repositories can be put into a folder. It is asked
// often, so it only looks at a few names.
func (h *Hub) canHold(dir string) bool {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() || within(h.home, dir) {
		return false
	}
	for at := dir; ; at = filepath.Dir(at) {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			return false
		}
		if filepath.Dir(at) == at {
			return at != dir || runtime.GOOS == "windows" // where every drive has such a folder
		}
	}
}

// knowGot marks what older versions have downloaded: all that is in the folder
// where they put it if the user had not said otherwise.
func (h *Hub) knowGot() error {
	dir, err := filepath.EvalSymlinks(h.downloads.usual)
	is := func(r *store.Repo) bool { return !r.Got && !r.Folder && !r.Scratch && filepath.Dir(r.Path) == dir }
	if err != nil || !slices.ContainsFunc(h.allRepos(), func(r store.Repo) bool { return is(&r) }) {
		return nil
	}
	return h.store.Update(func(d *store.Data) error {
		for _, r := range d.Repos {
			r.Got = r.Got || is(r)
		}
		return nil
	})
}

func (d *downloads) all() []Download {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.list = slices.DeleteFunc(d.list, func(x *Download) bool {
		at, ended := d.ended[x.ID]
		old := ended && x.Error == nil && time.Since(at) > keepDone
		if old {
			delete(d.ended, x.ID)
		}
		return old
	})
	out := []Download{}
	for _, x := range d.list {
		c := *x
		c.For = slices.Clone(x.For)
		out = append(out, c)
	}
	return out
}

func (d *downloads) change(id string, f func(x *Download)) {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, x := range d.list {
		if x.ID == id {
			f(x)
		}
	}
}

// DownloadTo sets where downloads go. Empty is where downloadDir says.
func (h *Hub) DownloadTo(dir string) error {
	if dir = strings.TrimSpace(dir); dir != "" {
		if !filepath.IsAbs(dir) {
			return errors.New("give the full path of the folder")
		}
		if err := h.prep.wait(); err != nil {
			return err
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		real, err := filepath.EvalSymlinks(dir)
		if err != nil {
			return err
		}
		if home, err := filepath.EvalSymlinks(h.home); err == nil && within(home, real) {
			return errors.New("this folder belongs to Tengen itself")
		}
		if _, err := gitx.MainRoot(real); err == nil {
			return errors.New("this folder is inside of a repository")
		}
		dir = real
	}
	defer h.changed()
	return h.downloads.set(func(p *repoPrefs) { p.Downloads = dir })
}

// comesFrom is where a repository in the list was cloned from.
func comesFrom(repo store.Repo) string {
	if repo.Folder || repo.Scratch {
		return ""
	}
	if at := gitx.OriginOf(repo.Path); at != "" {
		return gitx.Key(at)
	}
	return ""
}

func (h *Hub) allRepos() (out []store.Repo) {
	h.store.View(func(d *store.Data) {
		for _, r := range d.Repos {
			out = append(out, *r)
		}
	})
	return
}

// beside looks for a repository that the user has downloaded before, in the
// folder for downloads and next to the repositories that are known. It does not
// search anywhere else.
func (h *Hub) beside(key string) (found []string) {
	repos := h.allRepos()
	dirs := []string{h.downloadDir(repos)}
	if usual := h.downloads.usual; !slices.Contains(dirs, usual) {
		dirs = append(dirs, usual)
	}
	for _, r := range repos {
		if up := filepath.Dir(r.Path); !r.Scratch && !slices.Contains(dirs, up) {
			dirs = append(dirs, up)
		}
	}
	for _, dir := range dirs {
		all, _ := os.ReadDir(dir)
		for i, e := range all {
			if i == mostBeside {
				break
			}
			if p := filepath.Join(dir, e.Name()); e.IsDir() && !strings.HasPrefix(e.Name(), ".") {
				if at := gitx.OriginOf(p); at != "" && gitx.Key(at) == key {
					found = append(found, p)
				}
			}
		}
	}
	return
}

// Get is a repository that the user wants to have here.
type Get struct {
	From  string `json:"from"` // an address, or owner/name
	For   string `json:"for"`  // the conversation that wants to work on it
	Ask   bool   `json:"ask"`  // a window to sign in can come up
	Begin bool   `json:"begin"`
}

// Got has the repository if it was here already, or else the download.
type Got struct {
	Repo     *store.Repo `json:"repo,omitempty"`
	Download *Download   `json:"download,omitempty"`
}

// Get downloads a repository unless it is on this computer already.
func (h *Hub) Get(in Get) (Got, error) {
	from, err := gitx.ParseAddress(in.From)
	if err != nil {
		return Got{}, err
	}
	if in.For != "" {
		if _, _, err := h.workspace(in.For); err != nil {
			return Got{}, err
		}
	}
	if err := h.prep.wait(); err != nil {
		return Got{}, err
	}
	h.cloneMu.Lock()
	defer h.cloneMu.Unlock()
	key := gitx.Key(from.URL)
	have := func(repo store.Repo) (Got, error) {
		if in.For != "" {
			if _, err := h.AddSide(in.For, repo.ID); err != nil {
				return Got{}, err
			}
		}
		return Got{Repo: &repo}, nil
	}
	for _, r := range h.allRepos() {
		at := comesFrom(r)
		if at == "" && !r.Folder && !r.Scratch { // its remote may have another name
			at = gitx.Key(gitx.RemoteOf(r.Path, r.BaseBranch).URL)
		}
		if at == key {
			return have(r)
		}
	}
	for _, dir := range h.beside(key) {
		repo, err := h.AddRepo(dir, in.Begin)
		if err == nil {
			h.lookSoon(repo)
			return have(repo)
		}
		if bad := (*gitx.SyncError)(nil); errors.As(err, &bad) { // empty, about which the user decides
			return Got{}, err
		}
	}

	d := h.downloads
	d.mu.Lock()
	for _, x := range d.list {
		if _, runs := d.stop[x.ID]; runs && gitx.Key(x.From) == key { // twice the same
			if in.For != "" && !slices.Contains(x.For, in.For) {
				x.For = append(x.For, in.For)
			}
			c := *x
			d.mu.Unlock()
			return Got{Download: &c}, nil
		}
	}
	x := &Download{ID: store.NewID(), From: from.URL, Name: from.Name}
	d.list = slices.DeleteFunc(d.list, func(o *Download) bool { // tried again
		again := o.Error != nil && gitx.Key(o.From) == key
		if again {
			x.For = append(x.For, o.For...)
			delete(d.ended, o.ID)
		}
		return again
	})
	if in.For != "" && !slices.Contains(x.For, in.For) {
		x.For = append(x.For, in.For)
	}
	ctx, cancel := context.WithTimeout(h.checks, downloadFor)
	d.list, d.stop[x.ID] = append(d.list, x), cancel
	c := *x
	d.mu.Unlock()

	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		cancel()
		return Got{}, errors.New("the daemon is shutting down")
	}
	h.syncs.soon.Go(func() {
		defer cancel()
		h.download(ctx, c.ID, from, in.Ask)
	})
	return Got{Download: &c}, nil
}

func (h *Hub) download(ctx context.Context, id string, from gitx.Address, ask bool) {
	d := h.downloads
	h.changed()
	var told time.Time
	path, err := gitx.Clone(ctx, from, h.downloadDir(h.allRepos()), ask, func(p gitx.Progress) {
		d.change(id, func(x *Download) { x.At, x.Size = p.Percent, p.Size })
		if time.Since(told) > 300*time.Millisecond {
			told = time.Now()
			h.changed()
		}
	})
	var repo store.Repo
	if err == nil {
		repo, err = h.AddRepo(path, false)
	}
	if err == nil {
		h.store.Update(func(d *store.Data) error {
			if r := store.Find(d.Repos, func(r *store.Repo) bool { return r.ID == repo.ID }); r != nil {
				r.Got = true
			}
			return nil
		})
	}
	defer h.changed()
	if err == nil {
		h.lookSoon(repo)
		var wanted []string
		d.change(id, func(x *Download) { wanted = slices.Clone(x.For) })
		for _, w := range wanted {
			if _, e := h.AddSide(w, repo.ID); e != nil && !errors.Is(e, errNotFound) { // the conversation may be gone
				err = e
			}
		}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	delete(d.stop, id)
	if errors.Is(err, context.Canceled) { // the user does not want it any more
		d.list = slices.DeleteFunc(d.list, func(x *Download) bool { return x.ID == id })
		return
	}
	d.ended[id] = time.Now()
	for _, x := range d.list {
		if x.ID != id {
			continue
		}
		x.Path, x.RepoID = path, repo.ID
		if bad := (*gitx.SyncError)(nil); errors.As(err, &bad) {
			x.Error = bad
		} else if err != nil {
			x.Error = &gitx.SyncError{Code: "other", Detail: err.Error()}
		} else {
			x.At = 100
		}
	}
}

// Forget ends a download, or takes one that has ended off the list. What has
// arrived completely stays.
func (h *Hub) Forget(id string) {
	d := h.downloads
	d.mu.Lock()
	defer h.changed()
	defer d.mu.Unlock()
	if stop := d.stop[id]; stop != nil {
		stop() // it is taken off when it has cleaned up
		return
	}
	delete(d.ended, id)
	d.list = slices.DeleteFunc(d.list, func(x *Download) bool { return x.ID == id })
}
