package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"sync"
	"time"

	"tengen/internal/gitx"
)

// The repositories of the user's account on GitHub, so that one can be chosen
// instead of looking for its address. Git does the sign-in, with its own window,
// and keeps it. Tengen asks git for it when it reads the list, and neither keeps
// nor shows it. Nothing is asked before the user has said so once.

const (
	listAgain  = 5 * time.Minute
	mostPages  = 10 // of 100 each
	gitHubAPI  = "https://api.github.com"
	gitHubSays = 20 * time.Second
)

// GitHubRepo is one that the account can see.
type GitHubRepo struct {
	Name     string    `json:"name"` // owner/name
	Private  bool      `json:"private,omitempty"`
	Fork     bool      `json:"fork,omitempty"`
	Archived bool      `json:"archived,omitempty"`
	About    string    `json:"about,omitempty"`
	Pushed   time.Time `json:"pushed,omitzero"`
	RepoID   string    `json:"repoId,omitempty"` // if it is on this computer
}

// GitHub is what clients see of the account.
type GitHub struct {
	On    bool            `json:"on"`
	Login string          `json:"login,omitempty"`
	Repos []GitHubRepo    `json:"repos,omitempty"` // what was changed last is first
	More  bool            `json:"more,omitempty"`  // not all of them are in Repos
	At    time.Time       `json:"at,omitzero"`
	Error *gitx.SyncError `json:"error,omitempty"` // why there is nothing newer
	Busy  bool            `json:"busy,omitempty"`
}

type gitHub struct {
	turn sync.Mutex // one asks at a time
	mu   sync.Mutex
	now  GitHub
	api  string
}

func newGitHub() *gitHub {
	g := &gitHub{api: gitHubAPI}
	if at := os.Getenv("TENGEN_GITHUB_API"); at != "" { // for tests, and so only on this computer
		if u, err := url.Parse(at); err == nil && u.Scheme == "http" && u.Hostname() == "127.0.0.1" {
			g.api = at
		}
	}
	return g
}

// GitHub lists the repositories. It opens no window.
func (h *Hub) GitHub(ctx context.Context, fresh bool) GitHub {
	g := h.gitHub
	if !h.downloads.get().GitHub {
		return GitHub{}
	}
	if !g.turn.TryLock() {
		return h.gitHubNow(true)
	}
	defer g.turn.Unlock()
	g.mu.Lock()
	recent := time.Since(g.now.At) < listAgain && g.now.Error == nil
	g.mu.Unlock()
	if !recent || fresh {
		h.readGitHub(ctx, false)
	}
	return h.gitHubNow(false)
}

func (h *Hub) gitHubNow(busy bool) GitHub {
	p := h.downloads.get()
	h.gitHub.mu.Lock()
	out := h.gitHub.now
	h.gitHub.mu.Unlock()
	if out.On, out.Login, out.Busy = p.GitHub, p.Login, busy; !out.On {
		return GitHub{Busy: busy}
	}
	here := map[string]string{}
	for _, r := range h.allRepos() {
		if k := comesFrom(r); k != "" {
			here[k] = r.ID
		}
	}
	list := make([]GitHubRepo, len(out.Repos))
	for i, r := range out.Repos {
		r.RepoID = here[gitx.Key("https://github.com/"+r.Name)]
		list[i] = r
	}
	out.Repos = list
	return out
}

// Connect lets the user sign in, with a window if git does not know them yet.
// With other, git forgets the account that it has before.
func (h *Hub) Connect(ctx context.Context, other bool) (GitHub, error) {
	if err := h.prep.wait(); err != nil {
		return GitHub{}, err
	}
	g := h.gitHub
	if !g.turn.TryLock() {
		return GitHub{}, &gitx.SyncError{Code: "twice"}
	}
	defer g.turn.Unlock()
	ctx, cancel := context.WithTimeout(ctx, waitForUser)
	defer cancel()
	if other {
		if c, err := gitx.SignIn(ctx, h.home, false); err == nil {
			if err := c.Forget(ctx, h.home); err != nil {
				return GitHub{}, err
			}
		}
		if err := h.leaveGitHub(); err != nil {
			return GitHub{}, err
		}
	}
	if err := h.readGitHub(ctx, true); err != nil {
		return GitHub{}, err
	}
	return h.gitHubNow(false), nil
}

// Disconnect makes Tengen stop asking. Git keeps the sign-in, for uploads and
// for what the user does without Tengen.
func (h *Hub) Disconnect() error { return h.leaveGitHub() }

func (h *Hub) leaveGitHub() error {
	defer h.changed()
	h.gitHub.mu.Lock()
	h.gitHub.now = GitHub{}
	h.gitHub.mu.Unlock()
	return h.downloads.set(func(p *repoPrefs) { p.GitHub, p.Login = false, "" })
}

// readGitHub gets the list. Whoever calls it has the turn.
func (h *Hub) readGitHub(ctx context.Context, ask bool) error {
	g := h.gitHub
	now, err := h.askGitHub(ctx, ask)
	if bad := (*gitx.SyncError)(nil); err != nil {
		if !errors.As(err, &bad) {
			bad = &gitx.SyncError{Code: "other", Detail: err.Error()}
		}
		g.mu.Lock()
		g.now.Error = bad
		g.mu.Unlock()
		return err
	}
	before := h.downloads.get()
	if !ask && !before.GitHub { // the user has disconnected meanwhile
		return nil
	}
	g.mu.Lock()
	g.now = now
	g.mu.Unlock()
	if !before.GitHub || before.Login != now.Login {
		err = h.downloads.set(func(p *repoPrefs) { p.GitHub, p.Login = true, now.Login })
		h.changed()
	}
	return err
}

func (h *Hub) askGitHub(ctx context.Context, ask bool) (GitHub, error) {
	var client *http.Client
	for again := false; ; again = true {
		c, err := gitx.SignIn(ctx, h.home, ask)
		if err != nil {
			return GitHub{}, err
		}
		if client == nil {
			client = h.webClient()
			defer client.CloseIdleConnections()
		}
		now, err := h.gitHub.list(ctx, client, c.Password)
		if err == nil {
			return now, c.Keep(ctx, h.home)
		}
		if bad := (*gitx.SyncError)(nil); !errors.As(err, &bad) || bad.Code != "login" {
			return GitHub{}, err
		}
		c.Forget(ctx, h.home) // as git does with one that is not accepted
		if again || !ask {
			return GitHub{}, err
		}
	}
}

// webClient uses the proxy of git if the system names none.
func (h *Hub) webClient() *http.Client {
	set := gitx.ProxyFor(h.home, "https://github.com")
	return &http.Client{
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }, // the sign-in goes nowhere else
		Transport: &http.Transport{TLSHandshakeTimeout: gitHubSays, Proxy: func(r *http.Request) (*url.URL, error) {
			if u, err := http.ProxyFromEnvironment(r); u != nil || err != nil || set == "" || r.URL.Hostname() == "127.0.0.1" {
				return u, err
			}
			return url.Parse(set)
		}},
	}
}

func (g *gitHub) list(ctx context.Context, client *http.Client, token string) (GitHub, error) {
	now := GitHub{On: true, At: time.Now(), Repos: []GitHubRepo{}}
	var me struct{ Login string }
	if err := g.read(ctx, client, token, "/user", &me); err != nil {
		return now, err
	}
	now.Login = me.Login
	seen := map[string]bool{}
	for page := 1; ; page++ {
		var some []struct {
			FullName    string    `json:"full_name"`
			Private     bool      `json:"private"`
			Fork        bool      `json:"fork"`
			Archived    bool      `json:"archived"`
			Description string    `json:"description"`
			PushedAt    time.Time `json:"pushed_at"`
		}
		if err := g.read(ctx, client, token, fmt.Sprintf("/user/repos?per_page=100&sort=pushed&direction=desc&page=%d", page), &some); err != nil {
			return now, err
		}
		for _, r := range some {
			if !seen[r.FullName] { // the pages move while somebody uploads
				seen[r.FullName] = true
				now.Repos = append(now.Repos, GitHubRepo{Name: r.FullName, Private: r.Private, Fork: r.Fork, Archived: r.Archived, About: r.Description, Pushed: r.PushedAt})
			}
		}
		if len(some) < 100 {
			return now, nil
		}
		if page == mostPages {
			now.More = true
			return now, nil
		}
	}
}

func (g *gitHub) read(ctx context.Context, client *http.Client, token, path string, into any) error {
	ctx, cancel := context.WithTimeout(ctx, gitHubSays)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", g.api+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	req.Header.Set("User-Agent", "tengen")
	res, err := client.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return context.Canceled
		}
		return &gitx.SyncError{Code: "offline"}
	}
	defer res.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(res.Body, 16<<20))
	if err != nil {
		return &gitx.SyncError{Code: "offline"}
	}
	switch {
	case res.StatusCode == http.StatusOK:
		if err := json.Unmarshal(raw, into); err != nil {
			return &gitx.SyncError{Code: "offline", Detail: "this was not GitHub"} // as in a hotel that wants a sign-in first
		}
		return nil
	case res.StatusCode == http.StatusUnauthorized:
		return &gitx.SyncError{Code: "login"}
	case res.StatusCode == http.StatusTooManyRequests, res.StatusCode == http.StatusForbidden && res.Header.Get("X-RateLimit-Remaining") == "0":
		return &gitx.SyncError{Code: "limited"}
	}
	var said struct{ Message string }
	json.Unmarshal(raw, &said)
	if len(said.Message) > 200 {
		said.Message = said.Message[:200]
	}
	return &gitx.SyncError{Code: "other", Detail: fmt.Sprintf("GitHub: %d %s", res.StatusCode, said.Message)}
}
