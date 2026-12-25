package server

import (
	"path"
	"regexp"
	"strings"
)

// What reaches the user is mostly what judge calls serious: the lead takes care
// of the rest. Some of that can still be allowed from the phone, with a warning,
// namely to install something and to use the network. Everything else has to be
// allowed on the computer. It is found by taking out the words for the two and
// looking whether there is still anything serious.

// phoneRisk tells what to warn of, or why a command can not be allowed from the
// phone: outside, secret, delete, system, history, publish, code or unsure.
func phoneRisk(command, dir string) (warn []string, never string) {
	command = strings.TrimSpace(command)
	if command == "" {
		return nil, "unsure"
	}
	variants := []string{command, quotes.Replace(command), quotes.Replace(escapes.Replace(command))}
	for _, c := range variants {
		if private.MatchString(c) {
			return nil, "secret"
		}
		if leaves(addresses.ReplaceAllString(c, "address"), dir) {
			return nil, "outside"
		}
	}
	install, network := false, false
	for _, c := range variants {
		rest, did := takeOut(installs, c)
		install = install || did
		rest, did = takeOut(networks, rest)
		network = network || did
		if harmful.MatchString(rest) || harmfulCode.MatchString(rest) {
			for _, k := range never1 {
				if k.words.MatchString(rest) {
					return nil, k.why
				}
			}
			return nil, "system"
		}
	}
	if network {
		for _, c := range variants {
			if sends.MatchString(c) {
				return nil, "publish"
			}
			if runsIt.MatchString(c) {
				return nil, "code"
			}
		}
		warn = append(warn, "network")
	}
	if install {
		warn = append(warn, "install")
	}
	if serves.MatchString(command) {
		warn = append(warn, "serve")
	}
	return warn, ""
}

// takeOut takes words out of a command. Something stays in their place, so that
// what stood around them is not read as one.
func takeOut(words *regexp.Regexp, c string) (string, bool) {
	did := false
	for range 200 { // neighbours share what is between them, so once is not enough
		now := words.ReplaceAllString(c, "${1}_${3}")
		if now == c {
			return c, did
		}
		c, did = now, true
	}
	return c, did
}

const wordFrom, wordTo = `(?i)(^|[^\w.-])(`, `)($|[^\w-])`

var (
	installs = regexp.MustCompile(wordFrom + strings.Join([]string{
		`(?:npm|pnpm|yarn|bun|cargo|poetry|uv|composer|dotnet|go|gem|pip3?)\s+(?:add|i|ci|get|install|update|upgrade|up|exec|x|create|init)`,
		`(?:apt|apt-get|yum|dnf|brew|choco|winget|scoop|snap)\s+(?:install|add|update|upgrade)`,
		`npx`, `pnpx`, `bunx`, `uvx`, `pipx`, `dlx`, `install`,
	}, `|`) + wordTo)
	networks = regexp.MustCompile(wordFrom + strings.Join([]string{
		`curl`, `wget`, `iwr`, `irm`, `invoke-webrequest`, `invoke-restmethod`, `requests`, `urllib\S*`, `git\s+(?:pull|fetch|clone)`, `fetch`,
	}, `|`) + wordTo)
	// addresses look like paths, but lead to no file here.
	addresses = regexp.MustCompile(`(?i)\bhttps?://[^\s'"<>|;&()` + "`" + `]*`)
	// sends finds options with which something leaves the computer.
	sends = regexp.MustCompile(`(^|\s)(-d|-F|-T|--data\S*|--json|--form\S*|--upload-file|--post-(data|file)\S*|--body-(data|file)\S*|--method\S*|-X\s*["']?\w+|--request\S*|(?i:-method|-body|-infile|-form))($|[\s=:"'@{])|(?i:requests\.(post|put|patch|delete)|method\s*:)`)
	// runsIt finds what may run something that was just fetched.
	runsIt = regexp.MustCompile(`(?i)(^|[^\w.-])(sh|bash|zsh|dash|fish|pwsh|powershell|cmd|cmd\.exe|start|msiexec)($|[^\w-])|[|<]\s*\(?\s*\S*(python\d*|node|perl|ruby|php|deno|bun)\b|\$\(|` + "`" + `|<\(`)
	serves = regexp.MustCompile(`(?i)(^|[^\w.-])(http\.server|serve|server(\.\w+)?|vite|runserver|--port|port=\d+)($|[^\w-])`)
	never1 = []struct {
		why   string
		words *regexp.Regexp
	}{
		{"history", regexp.MustCompile(`(?i)\bgit\b.*\s(reset|rebase|clean|filter-\w+|stash|worktree|update-ref|symbolic-ref|reflog|gc|prune|branch|tag|checkout|switch|replace|notes)\b|\bgit\b.*\spush\b.*(\s-f\b|--force|\s\+)`)},
		{"publish", regexp.MustCompile(`(?i)\b(push|publish|deploy|scp|sftp|rsync|ftp|ssh|gh|vercel|netlify|heroku|aws|gcloud|az|kubectl|terraform)\b`)},
		{"secret", regexp.MustCompile(`(?i)(tokens?|secrets?|passwords?|credentials?|\bcredential\b)`)},
		{"delete", regexp.MustCompile(`(?i)(^|[^\w.-])(rm|rmdir|unlink|shred|del|erase|rd|ri|rimraf|remove-\w+|clear-\w+|format|format-\w+|truncate|dd|mkfs\S*)($|[^\w-])|-delete\b|rmtree|unlink|remove(all|dirs)|rm(dir)?sync|os\.remove`)},
	}
	// ownSetup are files that tell agents what they may do, or are run by editors
	// and git by themselves.
	ownSetup = regexp.MustCompile(`(?i)(^|[\\/])(\.(claude|codex|gemini|agents|tengen|vscode|idea|husky|githooks)([\\/]|$)|\.mcp\.json$)`)
	// permitWords ask for permission.
	permitWords = regexp.MustCompile(`(?im)^\s*(do you want to (proceed|create|make|overwrite|edit|delete|allow)\b[^\n]*\?|run this command\?|allow [^\n]*\?|would you like to run the\b.*)\s*$`)
	// lasting are questions about more than this one time.
	lasting = regexp.MustCompile(`(?i)trust (this|the|these|all)\b|one you trust|adding a new directory|don.t ask again|always (allow|approve|trust)|allow all|auto[- ]?(accept|approve|mode)|bypass|without asking|(log|sign) ?in to|api key`)
)

// phoneFile is phoneRisk for a file that is to be changed.
func phoneFile(p, dir string) (never string) {
	slash := strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	inside := slash
	if inFolder(slash, dir) {
		inside = slash[min(len(path.Clean(strings.ReplaceAll(dir, `\`, "/"))), len(slash)):]
	}
	switch {
	case slash == "" || strings.ContainsAny(slash, "…\n*?"):
		return "unsure"
	case private.MatchString(inside):
		return "secret"
	case strings.HasPrefix(slash, "/") || len(slash) > 1 && slash[1] == ':':
		if !inFolder(slash, dir) {
			return "outside"
		}
	case strings.HasPrefix(slash, "~") || strings.Contains(slash, "..") || strings.Contains(slash, "$") || strings.Contains(slash, "%"):
		return "outside"
	}
	if ownSetup.MatchString(inside) {
		return "system"
	}
	return ""
}
