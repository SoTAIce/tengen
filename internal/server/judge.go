package server

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

type risk int

const (
	harmless risk = iota // only looks at files of its own copy
	unclear              // the lead decides
	serious              // only the user decides
)

// judge tells how much harm a command can do that runs in dir. A command is
// harmless only if every part of it is known; what does harm is only a list of
// words, which clever wording gets around. That is why the lead decides on the
// rest, and nobody without looking.
func judge(command, dir string) risk {
	command = strings.TrimSpace(command)
	if command == "" {
		return serious
	}
	// Shells put 'r'm and r\m together to rm.
	for _, c := range []string{command, quotes.Replace(command), quotes.Replace(escapes.Replace(command))} {
		if leaves(c, dir) || private.MatchString(c) {
			return serious
		}
	}
	if onlyReads(command, dir) {
		return harmless
	}
	for _, c := range []string{command, quotes.Replace(command), quotes.Replace(escapes.Replace(command))} {
		if harmful.MatchString(c) || harmfulCode.MatchString(c) {
			return serious
		}
	}
	return unclear
}

var (
	quotes  = strings.NewReplacer(`'`, "", `"`, "", "‘", "", "’", "", "‚", "", "‛", "", "“", "", "”", "", "„", "")
	escapes = strings.NewReplacer(`\`, "", "`", "", "^", "")
)

// harmful finds words that may do damage wherever they stand in a command, also
// inside of quotes, where another shell may run them.
var harmful = regexp.MustCompile(`(?i)(^|[^\w.-])(` + strings.Join([]string{
	`rm`, `rmdir`, `unlink`, `shred`, `del`, `erase`, `rd`, `ri`, `rimraf`, `remove-\w+`, `clear-\w+`, `format-\w+`, `format\s+[a-z]:`, `mkfs\S*`, `dd`, `truncate`, `fdisk`, `diskpart`,
	`sudo`, `su`, `doas`, `runas`, `start-process`, `chmod`, `chown`, `icacls`, `takeown`, `set-acl`, `set-executionpolicy`,
	`curl`, `wget`, `invoke-\w+`, `iwr`, `irm`, `iex`, `certutil`, `bitsadmin`, `ssh`, `scp`, `sftp`, `rsync`, `ftp`, `nc`, `ncat`, `telnet`,
	`apt`, `apt-get`, `yum`, `dnf`, `brew`, `choco`, `winget`, `scoop`, `snap`, `pacman`, `install`, `npx`, `pnpx`, `bunx`, `uvx`, `pipx`, `dlx`, `publish`, `deploy`,
	`(npm|pnpm|yarn|bun|cargo|poetry|uv|composer|dotnet|go|gem|pip3?)\s+(add|i|ci|get|update|upgrade|up|link|login|global|exec|x|create|init)`,
	`git\b.*\s(push|pull|fetch|clone|remote|config|clean|reset|rebase|filter-\w+|stash|worktree|update-ref|symbolic-ref|reflog|gc|prune|submodule|replace|notes|hook|credential)`, `git\b.*\s(branch|tag)\s.*-\w*`,
	`git\b.*\s(checkout|switch)\s.*((?-i:-B|-C)|--force-create|--orphan)`,
	`kill`, `pkill`, `killall`, `taskkill`, `stop-\w+`, `shutdown`, `reboot`, `restart-\w+`, `systemctl`, `launchctl`, `crontab`, `at`, `schtasks`, `reg`, `regedit`, `setx`, `sc`, `net`, `netsh`, `ln`, `mklink`, `new-item\b.*link`,
	`docker`, `podman`, `kubectl`, `terraform`, `aws`, `gcloud`, `az`, `gh`, `heroku`, `vercel`, `netlify`, `mysql`, `psql`, `mongo\w*`, `redis-cli`, `eval`, `exec`, `source`,
	`os\.(remove|system|unlink)`, `subprocess`, `child_process`, `shutil`, `requests`, `urllib\S*`, `fetch`, `base64`, `frombase64string`, `-enc\w*`, `tengen`, `narwhal`, `claude`, `codex`, `agy`,
	`tokens?`, `secrets?`, `passwords?`, `credentials?`,
}, `|`) + `)($|[^\w-])|-delete\b|--force\b|--hard\b`)

// harmfulCode finds functions of programming languages that delete.
var harmfulCode = regexp.MustCompile(`(?i)\b(rmtree|rm(dir)?(sync)?|unlink(sync)?|remove(all|dirs)|deletefile|removeitem)\s*\(`)

// private names files that nobody has to see or change for a task.
var private = regexp.MustCompile(`(?i)(^|[^\w.-])\.(env\b|git($|[^\w.-])|npmrc|netrc|pypirc|git-credentials)|\.(ssh|aws|gnupg|kube)($|[^\w-])|\bid_(rsa|ed25519|ecdsa|dsa)\b`)

// ---- commands that only read ----

// reader is a program that only shows something, with the options that are known
// to change nothing. It gets any other option: then it is not harmless.
type reader struct {
	short string // letters that can stand together
	value string // letters that may have a number behind them
	long  string // whole names, with one dash or two
	most  int    // how many words it may have that are no options; 0 is any number
	none  bool   // no words at all
	slash string // switches of Windows, such as /s
}

const shown = "recurse force name file directory filter include exclude depth path literalpath totalcount tail raw encoding pattern simplematch casesensitive quiet list context notmatch allmatches line word character first last skip unique property expandproperty descending autosize wrap head"

var readers = func() map[string]reader {
	m := map[string]reader{
		"ls":       {short: "laAhR1tSrdFgsnGmxQcu", long: "all almost-all human-readable recursive size color reverse directory classify " + shown},
		"dir":      {short: "laAhR1trd", long: shown, slash: "abdlnoqstwx"},
		"cat":      {short: "nbsAE", long: "number " + shown},
		"type":     {long: shown},
		"head":     {short: "qnc", value: "nc", long: "lines bytes"},
		"tail":     {short: "qnc", value: "nc", long: "lines bytes"},
		"wc":       {short: "lwcmL", long: "lines words bytes chars"},
		"grep":     {short: "rnilvcwxoEFGPhHsqIabeABCm", value: "ABCm", long: "include exclude exclude-dir color line-number ignore-case recursive count files-with-matches files-without-match only-matching invert-match word-regexp max-count context after-context before-context no-messages text extended-regexp fixed-strings perl-regexp"},
		"rg":       {short: "nilvcwxoFSsuUpPNHhaABCmgte", value: "ABCm", long: "files hidden no-ignore glob iglob type line-number ignore-case smart-case count files-with-matches files-without-match heading no-heading color context after-context before-context stats max-count max-depth fixed-strings word-regexp multiline only-matching sort trim with-filename no-filename"},
		"findstr":  {slash: "belnimprsvx"},
		"find":     {long: "name iname path ipath type maxdepth mindepth size mtime mmin newer print print0 not o or a and empty prune regex iregex ls"},
		"tree":     {short: "adfLCshDpugi", value: "L"},
		"file":     {short: "bi", long: "brief mime mime-type"},
		"stat":     {short: "cx"},
		"du":       {short: "shacdkmb", value: "d", long: "max-depth human-readable summarize"},
		"df":       {short: "hTk"},
		"date":     {none: true},
		"echo":     {short: "ne"},
		"printf":   {},
		"sort":     {short: "rnuhf"},
		"uniq":     {short: "cdui", most: 1},
		"cut":      {short: "sdfcb", value: "dfcb"},
		"nl":       {short: "ba"},
		"diff":     {short: "uqNwbBiy", value: "U", long: "brief unified side-by-side color ignore-all-space ignore-space-change"},
		"cmp":      {short: "sl"},
		"basename": {}, "dirname": {}, "which": {short: "a"}, "whoami": {none: true}, "uname": {short: "asrmno"}, "true": {none: true}, "pwd": {short: "LP", none: true},
		"test": {short: "efdrwxsznL", long: "eq ne lt gt le ge"},
	}
	m["egrep"], m["fgrep"] = m["grep"], m["grep"]
	for _, name := range strings.Fields("get-childitem gci get-content gc select-string get-location get-item test-path measure-object select-object sort-object format-table format-list out-string") {
		m[name] = reader{long: shown}
	}
	return m
}()

var (
	gitReaders = strings.Fields(`status log diff show blame ls-files ls-tree rev-parse describe shortlog cat-file grep`)
	gitReader  = reader{short: "1psbuwMniclhLErtaq", value: "nMU", long: "oneline stat shortstat numstat name-only name-status cached staged graph all decorate max-count since until author pretty format abbrev-commit short branch porcelain show-current show-toplevel abbrev-ref no-color color follow reverse merges no-merges others exclude-standard modified deleted word-diff unified summary check first-parent is-inside-work-tree verify tags always dirty no-ext-diff no-textconv date patch"}
)

// plainRune holds all characters a command may have that only reads. A shell
// takes the others for something else, or some shells do and others do not.
func plainRune(r rune, quoted bool) bool {
	return unicode.IsLetter(r) || unicode.IsMark(r) || unicode.IsDigit(r) || strings.ContainsRune(" _.,/:=@+*?[]-~#", r) || quoted && strings.ContainsRune("()", r)
}

// onlyReads is true for commands that are certain to change and to start
// nothing, and to show nothing from outside of dir.
func onlyReads(command, dir string) bool {
	parts, ok := split(command)
	if !ok {
		return false
	}
	for _, words := range parts {
		name, rest := strings.ToLower(words[0]), words[1:]
		r, known := readers[name]
		git := name == "git" && len(rest) > 0 && slices.Contains(gitReaders, rest[0])
		if git {
			r, known, rest = gitReader, true, rest[1:]
		}
		if !known || planted(name, dir) {
			return false
		}
		plain := 0
		for _, w := range rest {
			if strings.HasPrefix(w, "-") && w != "-" && w != "--" {
				if !r.allows(w) {
					return false
				}
			} else if r.slash != "" && len(w) == 2 && w[0] == '/' && strings.Contains(r.slash, strings.ToLower(w[1:])) {
				continue
			} else {
				plain++
			}
			if !staysIn(w, dir, git) {
				return false
			}
		}
		if r.none && plain > 0 || r.most > 0 && plain > r.most {
			return false
		}
		if name == "diff" && slices.ContainsFunc(rest, func(w string) bool { info, err := os.Stat(filepath.Join(dir, w)); return err == nil && info.IsDir() }) {
			return false // it would follow the links in there
		}
	}
	return true
}

var (
	shortOption = regexp.MustCompile(`^-([A-Za-z0-9]*?)([\d,+-]*)$`)
	longOption  = regexp.MustCompile(`^--?([A-Za-z][A-Za-z0-9-]*)(=[\w.*?,/+-]*)?$`)
)

func (r reader) allows(option string) bool {
	if m := longOption.FindStringSubmatch(option); m != nil && slices.Contains(strings.Fields(r.long), strings.ToLower(m[1])) {
		return true
	}
	m := shortOption.FindStringSubmatch(option)
	if m == nil {
		return false
	}
	letters, number := m[1], m[2]
	if letters == "" { // head -20
		return allIn(number, r.short) || strings.ContainsAny(r.value, "nc") && allIn(number, "0123456789")
	}
	if number != "" && !strings.Contains(r.value, letters[len(letters)-1:]) && !allIn(number, r.short) {
		return false
	}
	return allIn(letters, r.short+r.value)
}

func allIn(s, set string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return !strings.ContainsRune(set, r) })
}

// planted tells whether the copy holds a program with the name of a command,
// which cmd.exe would run in its place.
func planted(name, dir string) bool {
	if len(dir) < 2 || dir[1] != ':' {
		return false
	}
	found, err := filepath.Glob(filepath.Join(dir, name+".*"))
	return err != nil || len(found) > 0
}

// staysIn tells whether a word, if it names a file, names one inside of dir.
func staysIn(word, dir string, git bool) bool {
	if strings.Contains(word, "..") || strings.Contains(word, "//") || hiddenGlob.MatchString(word) {
		return false
	}
	if len(dir) > 1 && dir[1] == ':' && inFolder(word, dir) {
		word = "." + word[len(dir):]
	}
	if i := strings.Index(word, ":"); i >= 0 && (!git || i < 2) { // D:x, or Env:X in PowerShell
		return false
	}
	for _, p := range append(strings.FieldsFunc(word, func(r rune) bool { return strings.ContainsRune(",=:", r) }), word) {
		if strings.HasPrefix(p, "~") || strings.HasPrefix(p, "/") && !inFolder(p, dir) {
			return false
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(dir, p)
		}
		files := []string{p}
		if strings.ContainsAny(p, "*?[") {
			more, err := filepath.Glob(p)
			if err != nil || len(more) > 2000 {
				return false
			}
			files = append(files, more...)
		}
		for _, f := range files {
			if !really(f, dir) {
				return false
			}
		}
	}
	return true
}

var hiddenGlob = regexp.MustCompile(`(^|/)\.[*?\[]`) // can stand for ..

// really tells whether a file is in dir when all links are followed. What does
// not exist is no file but some other word.
func really(file, dir string) bool {
	real, err := filepath.EvalSymlinks(file)
	if err != nil {
		_, gone := os.Lstat(file)
		return gone != nil // or it is a link to nowhere yet
	}
	root, err := filepath.EvalSymlinks(dir)
	return err == nil && within(root, real)
}

// split cuts a command into its parts, and these into words. It fails if there
// is anything that is not certain to mean the same in every shell.
func split(command string) (parts [][]string, ok bool) {
	var words []string
	var word strings.Builder
	quote, open := rune(0), false
	end := func() {
		if open {
			words = append(words, word.String())
		}
		word.Reset()
		open = false
	}
	part := func() bool {
		end()
		if len(words) == 0 {
			return false
		}
		parts, words = append(parts, words), nil
		return true
	}
	runes := []rune(command)
	for i := 0; i < len(runes); i++ {
		switch c := runes[i]; {
		case quote != 0 && c == quote:
			quote = 0
		case quote != 0 && !plainRune(c, true):
			return nil, false
		case quote != 0:
			word.WriteRune(c)
		case c == '"' || c == '\'':
			quote, open = c, true
		case c == ' ' || c == '\t':
			end()
		case c == '&' && (i+1 >= len(runes) || runes[i+1] != '&'):
			return nil, false // runs on in the background
		case c == '&' || c == '|' || c == ';':
			if !part() {
				return nil, false
			}
			if i+1 < len(runes) && runes[i+1] == c && c != ';' {
				i++
			}
		case !plainRune(c, false):
			return nil, false
		default:
			word.WriteRune(c)
			open = true
		}
	}
	return parts, quote == 0 && part()
}

// ---- commands that leave the copy ----

var switches = regexp.MustCompile(`^/[a-zA-Z?]$`)

var (
	somePath = regexp.MustCompile(`(?i)(?:^|[\s"'=:(,;|&<>@]|\s-[a-z])((?:[a-z]:[\\/]|\\\\|/|~)[^\s"'|;&<>()]*)`)
	upwards  = regexp.MustCompile(`(^|[^.\w])\.\.($|[^.\w])`)
	drive    = regexp.MustCompile(`(?i)(^|[\s"'=(,;|&<>])[a-z]:[^\s\\/]`)
	home     = regexp.MustCompile(`(?i)\$\{?(home|oldpwd)\b|\$\{?env:|\$\{?(userprofile|appdata|tmpdir|temp)\b|%\w+%|\b(hklm|hkcu|hkcr|hku|cert|registry|env):|\bhomedir\b|\bpath\.home\b|\bexpanduser\b|(^|[;&|(\n])\s*(cd|pushd|chdir|set-location|sl)\s*($|[;&|)\n]|-($|[\s;&|)]))`)
)

// leaves tells whether a command names a place outside of dir.
func leaves(command, dir string) bool {
	if home.MatchString(command) || upwards.MatchString(command) || len(dir) > 1 && dir[1] == ':' && drive.MatchString(command) {
		return true
	}
	for _, m := range somePath.FindAllStringSubmatch(command, -1) {
		if p := m[1]; !inFolder(p, dir) && p != "/dev/null" && !switches.MatchString(p) { // switches of Windows programs
			return true
		}
	}
	return false
}

func inFolder(p, dir string) bool {
	slash := func(s string) string { return strings.ReplaceAll(s, `\`, "/") }
	p, dir = slash(p), path.Clean(slash(dir))
	if strings.HasPrefix(p, "~") || strings.Contains(p, "..") || strings.HasPrefix(p, "//") {
		return false
	}
	p = path.Clean(p)
	if len(dir) > 1 && dir[1] == ':' { // Windows does not tell cases apart
		p, dir = strings.ToLower(p), strings.ToLower(dir)
	}
	return p == dir || strings.HasPrefix(p, dir+"/")
}
