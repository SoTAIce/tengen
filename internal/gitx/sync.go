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
	// Code is offline, login, nologin, key, denied, protected, big, secret,
	// missing, gone, nobase, timeout, behind, both, dirty, covers, elsewhere,
	// merging, parts, who, empty, full, names, address, limited or other.
	Code   string `json:"code"`
	Detail string `json:"detail,omitempty"`
}

func (e *SyncError) Error() string { return strings.TrimSpace(e.Code + " " + e.Detail) }

// Remote is a branch in another place.
type Remote struct {
	Name, Branch string
	URL          string // never with a password in it
	To           string // where it goes, if that is another place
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
		if to, _ := git(repo, "config", "remote."+r.Name+".pushurl"); to != "" && hidePassword(to) != r.URL {
			r.To = hidePassword(to)
		}
	}
	return r
}

// Track makes a branch here follow another one of its remote.
func Track(repo, branch string, r Remote, there string) error {
	if _, err := git(repo, "check-ref-format", "--branch", there); err != nil {
		return err
	}
	if _, err := git(repo, "config", "branch."+branch+".remote", r.Name); err != nil {
		return err
	}
	_, err := git(repo, "config", "branch."+branch+".merge", "refs/heads/"+there)
	return err
}

const nobody = "only-the-user-uploads-in-tengen://"

// Guard writes settings for git with which nothing can be uploaded by mistake,
// neither to the remotes of a repository nor to an address in the network. They
// come on top of those of the computer, for an agent and all that it starts.
// This is no wall against somebody who wants to get around it.
func Guard(repos []string, file string) error {
	repo := repos[0]
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	done, err := os.CreateTemp(filepath.Dir(file), "new-*") // others may be reading the one that is there
	if err != nil {
		return err
	}
	done.Close()
	defer os.Remove(done.Name())
	set := func(key, value string) error {
		_, err := git(repo, "config", "--file", done.Name(), "--add", key, value)
		return err
	}
	if all, _ := run(repo, nil, "git", "config", "--system", "--list", "--show-origin", "-z"); all != "" {
		if from, _, _ := strings.Cut(all, "\x00"); strings.HasPrefix(from, "file:") {
			if err := set("include.path", strings.TrimPrefix(from, "file:")); err != nil {
				return err
			}
		}
	}
	push := []string{"https://", "http://", "ssh://", "git://", "git@"}
	for _, repo := range repos {
		remotes, _ := git(repo, "remote")
		for _, name := range strings.Fields(remotes) {
			at, _ := git(repo, "config", "--get-all", "remote."+name+".url")
			to, _ := git(repo, "config", "--get-all", "remote."+name+".pushurl")
			urls := strings.Split(at, "\n")
			push = append(push, urls...)
			for _, u := range strings.Split(to, "\n") { // git takes these as they are
				if u != "" && !contains(urls, u) {
					if err := set("url."+nobody+".insteadOf", u); err != nil {
						return err
					}
				}
			}
		}
	}
	for _, u := range push {
		if u != "" {
			if err := set("url."+nobody+".pushInsteadOf", u); err != nil {
				return err
			}
		}
	}
	for _, own := range []string{"http://127.0.0.1", "http://localhost"} { // the tests of a project may need it
		if err := set("url."+own+".pushInsteadOf", own); err != nil {
			return err
		}
	}
	return os.Rename(done.Name(), file)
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
	Buried      []string // such files that are gone again, but not from the history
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
	if d.Down > 0 && nothingNew(repo, here, r.Ref()) { // for example squashed there
		d.Up, d.Ups = 0, nil
		return d, nil
	}
	refs, _ := git(repo, "for-each-ref", "--contains", d.Head, "--format=%(refname)", "refs/remotes/"+r.Name+"/"+ours)
	for _, ref := range strings.Split(refs, "\n") {
		if ref = strings.TrimSpace(ref); ref != "" && ref != r.Ref() {
			d.OnABranch = strings.TrimPrefix(ref, "refs/remotes/"+r.Name+"/")
		}
	}
	from := "4b825dc642cb6eb9a060e54bf8d69288fbee4904" // nothing
	if d.Known {
		if from, err = git(repo, "merge-base", here, r.Ref()); err != nil {
			return d, nil // they have nothing in common
		}
	}
	all, err := list(repo, "diff", "--name-only", "--no-renames", "-z", from, here)
	if err != nil {
		return d, err
	}
	d.Files = len(all)
	files, err := list(repo, "diff", "--name-only", "--no-renames", "--diff-filter=d", "-z", from, here)
	d.LikeSecrets = likeSecrets(files)
	if err != nil {
		return d, err
	}
	d.Buried, err = buried(repo, here, up...)
	return d, err
}

const ours = "tengen/" // how the branches begin that Tengen makes there

func likeSecrets(files []string) (out []string) {
	for _, f := range files {
		if secrets.MatchString(f) && !examples.MatchString(f) && len(out) < 3 && !contains(out, f) {
			out = append(out, f)
		}
	}
	return
}

// buried finds files that may have passwords in them and came with some commits,
// but are not in the last one any more. Everybody with the history can read them.
func buried(repo, head string, which ...string) ([]string, error) {
	files, err := list(repo, append([]string{"log", "-c", "--name-only", "--no-renames", "--diff-filter=d", "--format=", "-z"}, which...)...)
	if err != nil {
		return nil, err
	}
	var gone []string
	for _, f := range files {
		if f = strings.TrimSpace(f); secrets.MatchString(f) && !contains(gone, f) {
			if _, err := git(repo, "cat-file", "-e", head+":"+f); err != nil {
				gone = append(gone, f)
			}
		}
	}
	return likeSecrets(gone), nil
}

// Buried finds such files in what a worktree has on top of base.
func Buried(dir, base string) ([]string, error) {
	return buried(dir, "HEAD", "refs/heads/"+base+"..HEAD")
}

// nothingNew tells whether all that a branch has on top of another one is in
// there as well, only in other commits.
func nothingNew(repo, branch, in string) bool {
	both, err := git(repo, "merge-tree", "--write-tree", branch, in)
	if err != nil { // they do not fit, or git is older than this
		return false
	}
	tree, err := git(repo, "rev-parse", in+"^{tree}")
	return err == nil && both == tree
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

// Waiting lists the commits of a branch that its remote does not have.
func Waiting(repo, base string, r Remote) ([]string, error) {
	which := []string{"rev-list", "refs/heads/" + base, "--not", "--remotes=" + r.Name}
	if refExists(repo, r.Ref()) {
		which = []string{"rev-list", r.Ref() + "..refs/heads/" + base}
	}
	out, err := git(repo, which...)
	return strings.Fields(out), err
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
	return farTo(ctx, nil, repo, mayAsk, args...)
}

func farTo(ctx context.Context, out *bytes.Buffer, repo string, mayAsk bool, args ...string) error {
	args, canSign := signIn(repo, args)
	return talk(ctx, out, nil, repo, mayAsk, canSign, args)
}

// talk runs a command that needs the network. canSign tells how the user could
// sign in for it, and seen gets each line about how far it is.
func talk(ctx context.Context, out *bytes.Buffer, seen func(string), repo string, mayAsk bool, canSign string, args []string) error {
	return talkWith(ctx, "", out, seen, repo, mayAsk, canSign, args)
}

func talkWith(ctx context.Context, in string, out *bytes.Buffer, seen func(string), repo string, mayAsk bool, canSign string, args []string) error {
	cmd := exec.CommandContext(ctx, Program(), append([]string{"-c", "core.longpaths=true", "-c", "gc.auto=0", "-c", "maintenance.auto=false"}, args...)...)
	cmd.Dir = repo
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "LC_ALL=C.UTF-8", "LANGUAGE=en")
	if !mayAsk {
		cmd.Env = append(cmd.Env, "GIT_ASKPASS=", "SSH_ASKPASS=", "SSH_ASKPASS_REQUIRE=never", "GCM_INTERACTIVE=never")
		if own, _ := git(repo, "config", "core.sshCommand"); own == "" && os.Getenv("GIT_SSH_COMMAND") == "" && os.Getenv("GIT_SSH") == "" {
			cmd.Env = append(cmd.Env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
		}
	} else {
		cmd.Env = append(cmd.Env, "GCM_INTERACTIVE=auto") // also if it is off for all else: they have just clicked
	}
	sys.Group(cmd)
	cmd.Cancel = func() error { sys.EndGroup(cmd); return nil }
	cmd.WaitDelay = 3 * time.Second
	if in != "" {
		cmd.Stdin = strings.NewReader(in)
	}
	var said bytes.Buffer
	cmd.Stdout, cmd.Stderr = &said, &said
	if out != nil {
		cmd.Stdout = out
	}
	if seen != nil { // two writers cannot share said, and all that matters comes here
		cmd.Stdout = nil
		cmd.Stderr = &lines{to: &said, seen: seen}
	}
	err := cmd.Run()
	if err == nil {
		return nil
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return ctx.Err()
	} else if ctx.Err() != nil {
		return &SyncError{Code: "timeout"}
	}
	why := explain(said.String(), err)
	if why.Code == "login" {
		why.Code = canSign
	}
	return why
}

// signIn finds out how the user can sign in for a command: with a window, which
// is login; not at all, because nothing here can open one; or with a key.
func signIn(repo string, args []string) ([]string, string) {
	at := ""
	for _, a := range args {
		if u, _ := git(repo, "config", "remote."+a+".url"); u != "" {
			at = u
		}
	}
	return signInTo(repo, at, args)
}

func signInTo(repo, at string, args []string) ([]string, string) {
	if !strings.HasPrefix(at, "http://") && !strings.HasPrefix(at, "https://") {
		return args, "key"
	}
	if set, _ := git(repo, "config", "--get-urlmatch", "credential.helper", at); set != "" || os.Getenv("GIT_ASKPASS") != "" {
		return args, "login"
	}
	if where, err := git(repo, "--exec-path"); err == nil {
		top := filepath.Join(where, "..", "..", "..") // the small Git has it in mingw64, and all else in ucrt64
		for _, dir := range []string{where, filepath.Join(where, "..", "..", "bin"), filepath.Join(top, "mingw64", "bin"), filepath.Join(top, "clangarm64", "bin")} {
			if _, err := exec.LookPath(filepath.Join(dir, "git-credential-manager")); err == nil {
				return append([]string{"-c", "credential.helper=manager"}, args...), "login" // it is there, but not in use
			}
		}
	}
	return args, "nologin"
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
	case has("gh001", "exceeds github's file size limit", "large files detected"):
		code = "big"
	case has("push protection", "push cannot contain secrets", "secret-scanning"):
		code = "secret"
	case has("protected branch", "gh006", "gh013", "pre-receive hook declined"):
		code = "protected"
	case has("permission to", "error: 403", "write access", "not allowed to push", "without `workflow` scope"):
		code = "denied"
	case has("could not read username", "could not read password", "authentication failed", "permission denied (publickey", "error: 401", "terminal prompts disabled", "host key verification failed", "invalid username", "no anonymous write"):
		code = "login"
	case has("no space left on device", "not enough space on the disk"):
		code = "full"
	case has("invalid path '", "filename too long", "file name too long"):
		code = "names"
	case has("couldn't find remote ref"):
		code = "nobranch"
	case has("repository not found", "does not appear to be a git repository", "does not exist", "error: 404"):
		code = "missing"
	case has("could not resolve", "couldn't resolve", "failed to connect", "couldn't connect", "connection refused", "connection timed out", "network is unreachable", "operation timed out", "connection was reset", "connection reset", "proxy", "ssl", "tls", "early eof", "operation too slow", "unable to access"):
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
	err := far(ctx, repo, mayAsk, "-c", "core.hooksPath=/dev/null", "fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "--no-write-fetch-head", "--prune", r.Name,
		"+refs/heads/"+r.Branch+":"+r.Ref(), "+refs/heads/"+ours+"*:refs/remotes/"+r.Name+"/"+ours+"*")
	if s := (*SyncError)(nil); errors.As(err, &s) && s.Code == "nobranch" {
		if now, err := mainOf(ctx, repo, r, mayAsk); err != nil {
			return err
		} else if now != "" && refExists(repo, r.Ref()) { // it was there, so it has got another name
			return &SyncError{"gone", now}
		}
		_, err = git(repo, "update-ref", "-d", r.Ref()) // a new repository, or a branch that is only here yet
	}
	return err
}

// mainOf asks for the main branch of a remote. It is empty if there is none yet.
func mainOf(ctx context.Context, repo string, r Remote, mayAsk bool) (string, error) {
	var said bytes.Buffer
	if err := farTo(ctx, &said, repo, mayAsk, "ls-remote", "--symref", r.Name, "HEAD"); err != nil {
		return "", err
	}
	_, after, _ := strings.Cut(said.String(), "ref: refs/heads/")
	name, _, _ := strings.Cut(after, "\t")
	if !strings.Contains(said.String(), "\tHEAD") {
		return "", nil
	}
	return strings.TrimSpace(name), nil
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
	moved := !isAncestor(repo, old, new)
	if moved && !nothingNew(repo, old, new) {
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
	if moved { // all of it is there in other commits, so nothing gets lost
		_, err = quiet(repo, "checkout", "-q", "--no-track", "--no-overwrite-ignore", "-B", base, new)
	} else {
		_, err = quiet(repo, "merge", "-q", "--ff-only", "--no-autostash", "--no-overwrite-ignore", new)
	}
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

// IsUploaded tells whether the remote of a branch has a commit, as far as it is
// known here.
func IsUploaded(repo, branch, commit string) bool {
	r := RemoteOf(repo, branch)
	return r.Name != "" && refExists(repo, r.Ref()) && isAncestor(repo, commit, r.Ref())
}
