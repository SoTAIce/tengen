package gitx

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"tengen/internal/sys"
)

// This is about the place from which a repository was cloned, most often
// GitHub. Nothing is ever forced: the base branch here only moves forward, and
// so does the one there.

// SyncError says what stands in the way. The page has the words for each code.
type SyncError struct {
	// Code is offline, login, denied, missing, timeout, behind, both, dirty,
	// covers, elsewhere, merging, parts or other.
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

func (e *SyncError) Error() string { return strings.TrimSpace(e.Code + " " + e.Detail) }

// Remote is a branch in another place.
type Remote struct {
	Name, Branch string
	URL          string // never with a password in it
}

// Ref is what is known here about it.
func (r Remote) Ref() string { return "refs/remotes/" + r.Name + "/" + r.Branch }

var (
	password = regexp.MustCompile(`(\w+://)[^/@\s'"]+@`)
	scpLike  = regexp.MustCompile(`^(?:[^@/\s]+@)?([^:/\s]+):([^\\].*)$`)
)

func hidePassword(s string) string { return password.ReplaceAllString(s, "$1") }

// RemoteOf finds where a branch comes from and goes to. The name is empty if
// the repository is only here.
func RemoteOf(repo, branch string) Remote {
	r := Remote{Branch: branch}
	r.Name, _ = git(repo, "config", "branch."+branch+".remote")
	if merge, _ := git(repo, "config", "branch."+branch+".merge"); r.Name != "" && strings.HasPrefix(merge, "refs/heads/") {
		r.Branch = strings.TrimPrefix(merge, "refs/heads/")
	}
	remotes, _ := git(repo, "remote")
	if !contains(strings.Fields(remotes), r.Name) { // none, or a branch of this repository
		r.Name, r.Branch = "", branch
		if remotes != "" {
			r.Name = remoteOf(repo)
		}
	}
	if r.Name != "" {
		r.URL, _ = git(repo, "config", "remote."+r.Name+".url") // as the user knows it, also if it is fetched by way of a mirror
		r.URL = hidePassword(r.URL)
	}
	return r
}

// Place is what people call the repository, and its page if it is on GitHub.
func (r Remote) Place() (name, page string) {
	host, path := "", r.URL
	if u, err := url.Parse(r.URL); err == nil && u.Host != "" {
		host, path = u.Hostname(), u.Path
	} else if m := scpLike.FindStringSubmatch(r.URL); m != nil && len(m[1]) > 1 { // not a drive
		host, path = m[1], m[2]
	}
	name = strings.TrimSuffix(strings.Trim(path, "/"), ".git")
	if strings.EqualFold(host, "github.com") || strings.EqualFold(host, "ssh.github.com") {
		return name, "https://github.com/" + name
	}
	if host == "" {
		name = name[strings.LastIndexAny(name, `/\\:`)+1:]
	}
	return name, ""
}

// Change is a commit, for people.
type Change struct {
	Subject string    `json:"subject"`
	At      time.Time `json:"at"`
}

// Distance is how far a branch and its remote are apart.
type Distance struct {
	Head        string
	Known       bool // that branch was seen there
	Up, Down    int
	Ups, Downs  []Change // the latest of them
	OnABranch   string   // of the remote, that has all of Up already
	Files       int      // that are different in Up
	LikeSecrets []string // files among them that may have passwords in them
}

const mostChanges = 5

var secrets = regexp.MustCompile(`(?i)(^|/)(\.env(\.[\w.-]+)?|id_(rsa|dsa|ecdsa|ed25519)|[^/]*\.(pem|p12|pfx|jks|keystore|ppk)|\.npmrc|\.netrc|\.pypirc|credentials(\.json)?|secrets?\.(json|ya?ml|toml))$`)
var examples = regexp.MustCompile(`(?i)\.(example|sample|template|dist)$`)

// Compare only looks at what is known here.
func Compare(repo, base string, r Remote) (d Distance, err error) {
	if d.Head, err = git(repo, "rev-parse", "refs/heads/"+base); err != nil {
		return d, err
	}
	if r.Name == "" {
		return d, nil
	}
	here := "refs/heads/" + base
	up := []string{here, "--not", "--remotes=" + r.Name}
	if d.Known = refExists(repo, r.Ref()); d.Known {
		up = []string{r.Ref() + ".." + here}
		if d.Down, d.Downs, err = changes(repo, here+".."+r.Ref()); err != nil {
			return d, err
		}
	}
	if d.Up, d.Ups, err = changes(repo, up...); err != nil || d.Up == 0 {
		return d, err
	}
	refs, _ := git(repo, "for-each-ref", "--contains", d.Head, "--format=%(refname)", "refs/remotes/"+r.Name+"/")
	for _, ref := range strings.Split(refs, "\n") {
		if ref = strings.TrimSpace(ref); ref != "" && ref != r.Ref() && !strings.HasSuffix(ref, "/HEAD") {
			d.OnABranch = strings.TrimPrefix(ref, "refs/remotes/"+r.Name+"/")
		}
	}
	from := "4b825dc642cb6eb9a060e54bf8d69288fbee4904" // nothing
	if d.Known {
		if from, err = git(repo, "merge-base", here, r.Ref()); err != nil {
			return d, nil // they have nothing in common
		}
	}
	files, err := list(repo, "diff", "--name-only", "--no-renames", "--diff-filter=d", "-z", from, here)
	d.Files = len(files)
	for _, f := range files {
		if secrets.MatchString(f) && !examples.MatchString(f) && len(d.LikeSecrets) < 3 {
			d.LikeSecrets = append(d.LikeSecrets, f)
		}
	}
	return d, err
}

func changes(repo string, which ...string) (n int, out []Change, err error) {
	count, err := git(repo, append([]string{"rev-list", "--count"}, which...)...)
	if err != nil {
		return 0, nil, err
	}
	if n, _ = strconv.Atoi(count); n == 0 {
		return 0, nil, nil
	}
	text, err := git(repo, append([]string{"log", "-" + strconv.Itoa(mostChanges), "--format=%ct %s"}, which...)...)
	for _, l := range strings.Split(text, "\n") {
		at, subject, _ := strings.Cut(l, " ")
		sec, _ := strconv.ParseInt(at, 10, 64)
		out = append(out, Change{subject, time.Unix(sec, 0)})
	}
	return n, out, err
}

// Unsaved counts files in the main checkout that no commit has yet, so that a
// copy does not have them either.
func Unsaved(repo string) (int, error) {
	files, err := list(repo, "status", "--porcelain", "-z", "--no-renames")
	return len(files), err
}

// ---- over the network ----

// far runs git for something that talks to the remote. Unless the user waits
// for it, nothing may pop up and ask them to sign in.
func far(ctx context.Context, repo string, mayAsk bool, args ...string) error {
	cmd := exec.CommandContext(ctx, Program(), append([]string{"-c", "core.longpaths=true", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C.UTF-8", "LANGUAGE=en")
	if !mayAsk {
		cmd.Env = append(cmd.Env, "GIT_ASKPASS=", "SSH_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
		if own, _ := git(repo, "config", "core.sshCommand"); own == "" && os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
			cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
		}
	}
	sys.Group(cmd)
	cmd.Cancel = func() error { sys.EndGroup(cmd); return nil }
	cmd.WaitDelay = 3 * time.Second
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &said
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if ctx.Err() != nil {
		return &SyncError{Code: "timeout"}
	}
	return explain(said.String(), err)
}

// explain finds out what went wrong from what git says about it.
func explain(said string, err error) *SyncError {
	low := strings.ToLower(said)
	has := func(list ...string) bool {
		return slices.ContainsFunc(list, func(s string) bool { return strings.Contains(low, s) })
	}
	code := "other"
	switch {
	case has("[rejected]", "non-fast-forward", "fetch first"):
		code = "behind"
	case has("protected branch", "gh006", "gh013", "pre-receive hook declined", "permission to", "error: 403", "write access", "not allowed to push"):
		code = "denied"
	case has("could not read username", "could not read password", "authentication failed", "permission denied (publickey", "error: 401", "terminal prompts disabled", "host key verification failed", "invalid username", "no anonymous write"):
		code = "login"
	case has("couldn't find remote ref"):
		code = "nobranch"
	case has("repository not found", "does not appear to be a git repository", "does not exist", "error: 404"):
		code = "missing"
	case has("could not resolve", "couldn't resolve", "failed to connect", "couldn't connect", "connection refused", "connection timed out", "network is unreachable", "operation timed out", "connection was reset", "connection reset", "proxy", "ssl", "tls", "early eof", "unable to access"):
		code = "offline"
	}
	lines := strings.Split(strings.TrimSpace(hidePassword(said)), "\n")
	if lines[0] == "" && err != nil {
		lines = []string{err.Error()}
	}
	detail := strings.Join(lines[max(0, len(lines)-6):], "\n")
	if len(detail) > 600 {
		detail = strings.ToValidUTF8(detail[len(detail)-600:], "")
	}
	return &SyncError{code, detail}
}

// Fetch finds out what there is on the remote. It changes no branch and no file.
func Fetch(ctx context.Context, repo string, r Remote, mayAsk bool) error {
	err := far(ctx, repo, mayAsk, "-c", "core.hooksPath=/dev/null", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", r.Name, "+refs/heads/"+r.Branch+":"+r.Ref())
	if s := (*SyncError)(nil); errors.As(err, &s) && s.Code == "nobranch" { // a new repository
		_, err = git(repo, "update-ref", "-d", r.Ref())
	}
	return err
}

// Upload puts a commit of the base branch into a branch of the remote. It
// fails if there is something that is not known here.
func Upload(ctx context.Context, repo, commit string, r Remote) error {
	return far(ctx, repo, true, "push", "--quiet", "--no-follow-tags", r.Name, commit+":refs/heads/"+r.Branch)
}

// ---- moving forward ----

// Forward brings what was fetched into the base branch, and into the files of
// the main checkout if they are on it. It does so only if nothing of the user
// can be in the way; otherwise all stays as it is.
func Forward(repo, base string, r Remote) error {
	here, to := "refs/heads/"+base, r.Ref()
	old, err := git(repo, "rev-parse", here)
	if err != nil {
		return err
	}
	new, err := git(repo, "rev-parse", to)
	if err != nil {
		return &SyncError{Code: "missing"}
	}
	if old == new || isAncestor(repo, new, old) {
		return nil
	}
	if !isAncestor(repo, old, new) {
		return &SyncError{Code: "both"}
	}
	places, err := git(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return err
	}
	if CurrentBranch(repo) != base {
		if slices.Contains(strings.Split(places, "\n"), "branch "+here) {
			return &SyncError{Code: "elsewhere"}
		}
		_, err := git(repo, "update-ref", "-m", "tengen: update", here, new, old)
		return err
	}
	for _, name := range []string{"MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "BISECT_LOG"} {
		if p, err := git(repo, "rev-parse", "--path-format=absolute", "--git-path", name); err == nil {
			if _, err := os.Stat(p); err == nil {
				return &SyncError{Code: "merging"}
			}
		}
	}
	if s, err := git(repo, "status", "--porcelain", "--untracked-files=no"); err != nil {
		return err
	} else if s != "" {
		return &SyncError{Code: "dirty"}
	}
	// Submodules and files that a filter makes, as those of LFS, need more than
	// this does.
	if raw, err := git(repo, "diff", "--raw", "--no-renames", old, new); err != nil {
		return err
	} else if strings.Contains(raw, "160000") {
		return &SyncError{Code: "parts"}
	}
	if s, _ := git(repo, "grep", "-l", "filter=", new, "--", ":(glob)**/.gitattributes"); s != "" {
		return &SyncError{Code: "parts"}
	}
	_, err = quiet(repo, "merge", "-q", "--ff-only", "--no-autostash", "--no-overwrite-ignore", new)
	if err == nil {
		return nil
	}
	if strings.Contains(err.Error(), "would be overwritten") {
		return &SyncError{"covers", strings.Join(names(err.Error()), ", ")}
	}
	if now, _ := git(repo, "rev-parse", "HEAD"); now == old {
		putBack(repo, old, new)
	}
	return &SyncError{"other", hidePassword(err.Error())}
}

// names finds the files in a message of git, which has each in a line of its own
// that begins with a tab.
func names(said string) (out []string) {
	for _, l := range strings.Split(said, "\n") {
		if strings.HasPrefix(l, "\t") && len(out) < mostChanges {
			out = append(out, strings.TrimSpace(l))
		}
	}
	return
}

// putBack undoes an update that ended half way, for example because another
// program has a file open. It only touches what is exactly as the update has
// made it: anything else is from the user.
func putBack(repo, old, new string) {
	changed, err := list(repo, "diff", "--name-status", "--no-renames", "-z", old, new)
	if err != nil {
		return
	}
	for i := 0; i+1 < len(changed); i += 2 {
		kind, name := changed[i], changed[i+1]
		path := filepath.Join(repo, filepath.FromSlash(name))
		_, gone := os.Lstat(path)
		if kind == "D" {
			if gone != nil {
				git(repo, "checkout", "-q", old, "--", name)
			}
			continue
		}
		if gone != nil {
			if kind == "M" || kind == "T" {
				git(repo, "checkout", "-q", old, "--", name)
			}
			continue
		}
		is, err := git(repo, "hash-object", "--path="+name, "--", path)
		would, err2 := git(repo, "rev-parse", new+":"+name)
		if err != nil || err2 != nil || is != would {
			continue
		}
		if kind == "A" {
			git(repo, "rm", "-q", "--cached", "--ignore-unmatch", "--", name)
			os.Remove(path)
		} else {
			git(repo, "checkout", "-q", old, "--", name)
		}
	}
}
