package gitx

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"tengen/internal/sys"
)

// Address is where a repository can be downloaded.
type Address struct {
	URL  string // for git, never with a password in it
	Name string // for people: owner/name on GitHub
	Last string // what its folder is called
	Page string // if it is on GitHub
}

var (
	twoWords = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]*/[\w.-]+$`)
	badNames = regexp.MustCompile(`[<>:"/\\|?*\x00-\x1f]+`)
)

// ParseAddress takes what somebody has copied: the address for git, that of any
// page of the repository, or only owner/name.
func ParseAddress(text string) (Address, error) {
	text = strings.TrimSpace(text)
	bad := &SyncError{Code: "address"}
	if text == "" || strings.HasPrefix(text, "-") || strings.ContainsAny(text, " \t\r\n\x00\\'\"<>") {
		return Address{}, bad
	}
	low := strings.ToLower(text)
	if strings.HasPrefix(low, "github.com/") || strings.HasPrefix(low, "www.github.com/") {
		text = "https://" + text
	} else if twoWords.MatchString(text) {
		text = "https://github.com/" + text
	}
	var at, host, path string
	u, err := url.Parse(text)
	switch {
	case err == nil && u.Host != "" && (u.Scheme == "https" || u.Scheme == "http"):
		host, path = strings.ToLower(u.Hostname()), strings.Trim(u.Path, "/")
		if host == "www.github.com" {
			host = "github.com"
		}
		if host == "github.com" {
			parts := strings.Split(path, "/")
			if len(parts) < 2 {
				return Address{}, bad
			}
			path = strings.TrimSuffix(parts[0]+"/"+parts[1], ".git")
			if !twoWords.MatchString(path) {
				return Address{}, bad
			}
			at = "https://github.com/" + path + ".git"
			break
		}
		path, _, _ = strings.Cut(path, "/-/") // a page of GitLab
		at = u.Scheme + "://" + u.Host + "/" + (&url.URL{Path: path}).EscapedPath()
	case err == nil && u.Host != "" && u.Scheme == "ssh":
		host, path = strings.ToLower(u.Hostname()), strings.Trim(u.Path, "/")
		if u.User != nil {
			u.User = url.User(u.User.Username())
		}
		at = u.String()
	default:
		m := scpLike.FindStringSubmatch(text)
		if m == nil || len(m[1]) < 2 || strings.Contains(m[2], "::") || strings.HasPrefix(m[2], ":") || strings.Contains(text, "://") {
			return Address{}, bad
		}
		at, host, path = text, m[1], strings.Trim(m[2], "/")
	}
	if strings.HasPrefix(host, "-") {
		return Address{}, bad
	}
	path = strings.TrimSuffix(path, ".git")
	last := strings.Trim(badNames.ReplaceAllString(path[strings.LastIndexByte(path, '/')+1:], "-"), " .")
	if last == "" {
		return Address{}, bad
	}
	a := Address{URL: at, Last: last}
	a.Name, a.Page = Remote{URL: at}.Place()
	return a, nil
}

// Key is the same for all ways to write down where a repository is.
func Key(at string) string {
	host, path := "", at
	if u, err := url.Parse(at); err == nil && u.Host != "" {
		host, path = u.Hostname(), u.Path
	} else if m := scpLike.FindStringSubmatch(at); m != nil && len(m[1]) > 1 {
		host, path = m[1], m[2]
	}
	if host = strings.ToLower(host); host == "ssh.github.com" || host == "www.github.com" {
		host = "github.com"
	}
	return host + "/" + strings.ToLower(strings.TrimSuffix(strings.Trim(path, "/"), ".git"))
}

var urlLine = regexp.MustCompile(`(?m)^\s*url\s*=\s*"?([^"\r\n]+?)"?\s*$`)

// OriginOf reads where the repository in a folder comes from without running
// git, so that many folders can be looked at. It is empty if that is not clear.
func OriginOf(dir string) string {
	raw, err := os.ReadFile(filepath.Join(dir, ".git", "config"))
	if err != nil {
		return ""
	}
	_, after, found := strings.Cut(string(raw), `[remote "origin"]`)
	if !found {
		return ""
	}
	if i := strings.Index(after, "\n["); i >= 0 {
		after = after[:i]
	}
	if m := urlLine.FindStringSubmatch(after); m != nil {
		return m[1]
	}
	return ""
}

// Progress is how far a download is.
type Progress struct {
	Percent int
	Size    string // that has arrived, such as 12.30 MiB
}

// lines hands on what git says, and how far it is separately.
type lines struct {
	to   *bytes.Buffer
	seen func(string)
	rest []byte
}

var howFar = regexp.MustCompile(`^(?:remote: )?(Enumerating|Counting|Compressing|Receiving|Resolving|Updating|Filtering) [\w ]+: +(?:(\d+)% \(\d+/\d+\)(?:, ([\d.]+ \w+))?|\d+)`)

func (l *lines) Write(b []byte) (int, error) {
	l.rest = append(l.rest, b...)
	for {
		i := bytes.IndexAny(l.rest, "\r\n")
		if i < 0 {
			break
		}
		if line := string(l.rest[:i]); howFar.MatchString(line) {
			l.seen(line)
		} else if strings.TrimSpace(line) != "" {
			l.to.WriteString(line + "\n")
		}
		l.rest = l.rest[i+1:]
	}
	return len(b), nil
}

// follow puts the phases of git together: most of the time goes into the first.
func follow(tell func(Progress)) func(string) {
	now := Progress{}
	return func(line string) {
		m := howFar.FindStringSubmatch(line)
		n, _ := strconv.Atoi(m[2])
		at := now
		switch m[1] {
		case "Receiving":
			at.Percent = n * 80 / 100
			if m[3] != "" {
				at.Size = m[3]
			}
		case "Resolving":
			at.Percent = 80 + n/10
		case "Updating", "Filtering":
			at.Percent = 90 + n/11
		}
		if at.Percent = max(at.Percent, now.Percent); at != now {
			now = at
			tell(now)
		}
	}
}

const unfinished = ".tengen-download-"

// Clone downloads a repository into a new folder in dir, and returns it. It
// never touches a folder that is there already, and leaves nothing behind
// unless all of it has arrived.
func Clone(ctx context.Context, from Address, dir string, mayAsk bool, tell func(Progress)) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	dir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", err
	}
	sweep(dir)
	id := make([]byte, 5)
	rand.Read(id)
	tmp := filepath.Join(dir, unfinished+hex.EncodeToString(id))
	if err := os.Mkdir(tmp, 0o755); err != nil { // os.MkdirTemp would keep everybody else out, also later
		return "", err
	}
	defer sys.Retry(func() error { return os.RemoveAll(tmp) })
	into := filepath.Join(tmp, from.Last)
	args, canSign := signInTo(tmp, from.URL, []string{"-c", "http.lowSpeedLimit=100", "-c", "http.lowSpeedTime=180",
		"clone", "--progress", "--no-recurse-submodules", "--origin", "origin", "--", from.URL, into})
	if err := talk(ctx, nil, follow(tell), tmp, mayAsk, canSign, args); err != nil {
		return "", err
	}
	for i := 1; i < 1000; i++ {
		to := filepath.Join(dir, from.Last)
		if i > 1 {
			to += "-" + strconv.Itoa(i)
		}
		// An empty folder would be replaced on some systems, so look first.
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if err := sys.Retry(func() error { return os.Rename(into, to) }); err == nil {
			return to, nil
		} else if _, there := os.Lstat(to); there != nil {
			return "", err
		}
	}
	return "", errors.New("no name is left for the folder")
}

// sweep removes what a download has left that ended with the whole program.
func sweep(dir string) {
	all, _ := os.ReadDir(dir)
	for _, d := range all {
		if !strings.HasPrefix(d.Name(), unfinished) || !d.IsDir() {
			continue
		}
		if info, err := d.Info(); err == nil && time.Since(info.ModTime()) > 48*time.Hour {
			os.RemoveAll(filepath.Join(dir, d.Name()))
		}
	}
}

// ---- signing in ----

// Credential is what git uses to sign in to github.com. Tengen keeps none of
// it: git, or its helper, does.
type Credential struct {
	User, Password string
	raw            string // all that the helper has said
}

const gitHub = "https://github.com"

func credential(ctx context.Context, dir, verb, in string, mayAsk bool) (string, error) {
	args, canSign := signInTo(dir, gitHub, []string{"credential", verb})
	var out bytes.Buffer
	err := talkWith(ctx, in, &out, nil, dir, mayAsk, canSign, args)
	return out.String(), err
}

// SignIn asks git for its sign-in to github.com. Only with mayAsk a window can
// come up for it.
func SignIn(ctx context.Context, dir string, mayAsk bool) (Credential, error) {
	out, err := credential(ctx, dir, "fill", "protocol=https\nhost=github.com\n\n", mayAsk)
	if bad := (*SyncError)(nil); errors.As(err, &bad) && bad.Code == "other" { // the helper has words of its own when somebody closes the window
		_, canSign := signInTo(dir, gitHub, nil)
		err = &SyncError{Code: canSign}
	}
	if err != nil {
		return Credential{}, err
	}
	c := Credential{raw: out}
	for _, l := range strings.Split(out, "\n") {
		k, v, _ := strings.Cut(strings.TrimRight(l, "\r"), "=")
		switch k {
		case "username":
			c.User = v
		case "password":
			c.Password = v
		}
	}
	if c.Password == "" {
		return Credential{}, &SyncError{Code: "login"}
	}
	return c, nil
}

// Keep tells git that a sign-in works, so that it does not ask again.
func (c Credential) Keep(ctx context.Context, dir string) error {
	_, err := credential(ctx, dir, "approve", c.raw+"\n", false)
	return err
}

// Forget makes git forget it.
func (c Credential) Forget(ctx context.Context, dir string) error {
	_, err := credential(ctx, dir, "reject", c.raw+"\n", false)
	return err
}

// ProxyFor is what git uses to reach a place, or empty.
func ProxyFor(dir, at string) string {
	p, _ := git(dir, "config", "--get-urlmatch", "http.proxy", at)
	if p != "" && !strings.Contains(p, "://") {
		p = "http://" + p
	}
	return p
}
