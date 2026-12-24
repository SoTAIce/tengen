package agent

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"tengen/internal/sys"
)

// Claude Code and Codex keep a sign-in in their configuration folder, and can be
// told to use another folder. An additional account is such a folder. What is
// not about the account is shared with the user's own folder: settings and
// skills, and above all the conversations, so that one can go on with another
// account. Tengen itself never reads a sign-in.
type accountKind struct {
	env   string   // names the folder
	dir   string   // where it is by default, below the user's home
	share []string // folders inside that all accounts use together
	must  string   // the one of them with the conversations
	copy  []string // files that are taken over whenever the user's own are newer
	drop  []string // variables that would override the account
}

var accountKinds = map[string]accountKind{
	"claude": {"CLAUDE_CONFIG_DIR", ".claude", []string{"projects", "file-history", "skills", "agents", "commands", "plugins", "output-styles"}, "projects",
		[]string{"settings.json", "CLAUDE.md", "keybindings.json"}, []string{"ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN"}},
	"codex": {"CODEX_HOME", ".codex", []string{"sessions", "skills", "prompts", "rules"}, "sessions",
		[]string{"config.toml", "AGENTS.md"}, []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN"}},
}

// Account is one sign-in of an agent. The one without an id is the user's own.
type Account struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Active bool   `json:"active"`
	Usage  *Usage `json:"usage,omitempty"`
}

type accounts struct {
	Active map[string]string    `json:"active"`
	List   map[string][]Account `json:"list"`
}

func (r *Registry) accountsFile() string { return filepath.Join(r.home, "accounts.json") }

func (r *Registry) loadAccounts() {
	raw, _ := os.ReadFile(r.accountsFile())
	json.Unmarshal(raw, &r.accounts)
	if r.accounts.Active == nil {
		r.accounts.Active = map[string]string{}
	}
	if r.accounts.List == nil {
		r.accounts.List = map[string][]Account{}
	}
}

func (r *Registry) saveAccounts() error { // with mu held
	raw, err := json.MarshalIndent(r.accounts, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(r.accountsFile(), raw, 0o600)
}

// CanSwitch is true for agents that can have several accounts here.
func (r *Registry) CanSwitch(id string) bool { return accountKinds[id].env != "" }

// Accounts lists the accounts of an agent, the user's own first.
func (r *Registry) Accounts(id string) []Account {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := append([]Account{{}}, r.accounts.List[id]...)
	for i := range out {
		out[i].Active = out[i].ID == r.accounts.Active[id]
		out[i].Usage = r.usage[id+"/"+out[i].ID]
	}
	return out
}

// Account returns the id of the account that an agent uses now.
func (r *Registry) Account(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.accounts.Active[id]
}

// AddAccount makes room for another account, which still has to sign in.
func (r *Registry) AddAccount(id, name string) (string, error) {
	if !r.CanSwitch(id) {
		return "", fmt.Errorf("%s can only have one account at a time", r.defs[id].Name)
	}
	if name = strings.TrimSpace(name); name == "" || len([]rune(name)) > 40 {
		return "", errors.New("give the account a short name")
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(NewSession())))[:8]
	r.mu.Lock()
	defer r.mu.Unlock()
	if slices.ContainsFunc(r.accounts.List[id], func(a Account) bool { return a.Name == name }) {
		return "", errors.New("there is an account with this name already")
	}
	if err := os.MkdirAll(r.accountDir(id, key), 0o700); err != nil {
		return "", err
	}
	r.accounts.List[id] = append(r.accounts.List[id], Account{ID: key, Name: name})
	return key, r.saveAccounts()
}

func (r *Registry) has(id, account string) bool { // with mu held
	return account == "" || slices.ContainsFunc(r.accounts.List[id], func(a Account) bool { return a.ID == account })
}

var errNoAccount = errors.New("there is no such account")

// UseAccount makes an account the one that is used from now on.
func (r *Registry) UseAccount(id, account string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.has(id, account) {
		return errNoAccount
	}
	r.accounts.Active[id] = account
	return r.saveAccounts()
}

// RemoveAccount forgets an account and deletes its folder. Conversations stay,
// because they are in the user's own.
func (r *Registry) RemoveAccount(id, account string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if account == "" || !r.has(id, account) {
		return errNoAccount
	}
	dir := r.accountDir(id, account)
	for _, name := range accountKinds[id].share { // never follow a link while deleting
		link := filepath.Join(dir, name)
		if _, err := os.Lstat(link); err == nil && sys.IsLink(link) {
			if err := os.Remove(link); err != nil {
				return err
			}
		}
	}
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	r.accounts.List[id] = slices.DeleteFunc(r.accounts.List[id], func(a Account) bool { return a.ID == account })
	if r.accounts.Active[id] == account {
		delete(r.accounts.Active, id)
	}
	delete(r.usage, id+"/"+account)
	delete(r.asks, id+"/"+account)
	return r.saveAccounts()
}

func (r *Registry) accountDir(id, account string) string {
	return filepath.Join(r.home, "accounts", id, account)
}

// WithAccount returns env as an agent needs it to run with an account.
func (r *Registry) WithAccount(env []string, id, account string) ([]string, error) {
	if account == "" {
		return env, nil
	}
	r.mu.Lock()
	known := r.has(id, account)
	r.mu.Unlock()
	if !known {
		return nil, errNoAccount
	}
	kind, dir := accountKinds[id], r.accountDir(id, account)
	if err := kind.prepare(dir); err != nil {
		return nil, fmt.Errorf("prepare the account: %w", err)
	}
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool {
		k, _, _ := strings.Cut(kv, "=")
		return strings.EqualFold(k, kind.env) || slices.ContainsFunc(kind.drop, func(d string) bool { return strings.EqualFold(k, d) })
	})
	return append(out, kind.env+"="+dir), nil
}

func (k accountKind) own() (string, error) {
	if dir := os.Getenv(k.env); dir != "" {
		return dir, nil
	}
	home, err := os.UserHomeDir()
	return filepath.Join(home, k.dir), err
}

// prepare brings the folder of an account up to date with the user's own.
func (k accountKind) prepare(dir string) error {
	own, err := k.own()
	if err != nil {
		return err
	}
	if err := errors.Join(os.MkdirAll(dir, 0o700), os.MkdirAll(filepath.Join(own, k.must), 0o700)); err != nil {
		return err
	}
	for _, name := range k.share {
		from, to := filepath.Join(own, name), filepath.Join(dir, name)
		if _, err := os.Lstat(to); err == nil {
			continue
		}
		if info, err := os.Stat(from); err != nil || !info.IsDir() {
			continue
		}
		if err := sys.LinkDir(from, to); err != nil && name == k.must {
			return err // without it conversations would get lost between accounts
		}
	}
	for _, name := range k.copy {
		from, to := filepath.Join(own, name), filepath.Join(dir, name)
		a, err := os.Stat(from)
		if err != nil {
			continue
		}
		if b, err := os.Stat(to); err == nil && !a.ModTime().After(b.ModTime()) {
			continue
		}
		raw, err := os.ReadFile(from)
		if err != nil {
			return err
		}
		if err := os.WriteFile(to, raw, 0o600); err != nil {
			return err
		}
	}
	if k.env == "CLAUDE_CONFIG_DIR" {
		return seedClaude(own, dir)
	}
	return nil
}

// seedClaude takes over what Claude Code keeps outside of its settings: trusted
// folders, MCP servers and looks. Everything about the account stays behind.
func seedClaude(own, dir string) error {
	to := filepath.Join(dir, ".claude.json")
	if _, err := os.Stat(to); err == nil {
		return nil
	}
	from := filepath.Join(own, ".claude.json")
	if os.Getenv("CLAUDE_CONFIG_DIR") == "" {
		from = own + ".json"
	}
	raw, err := os.ReadFile(from)
	if err != nil {
		return nil // never used without an additional account
	}
	var all map[string]json.RawMessage
	if json.Unmarshal(raw, &all) != nil {
		return nil
	}
	kept := map[string]json.RawMessage{}
	for _, k := range []string{"theme", "mcpServers", "projects", "autoUpdates", "editorMode"} {
		if v, ok := all[k]; ok {
			kept[k] = v
		}
	}
	raw, err = json.Marshal(kept)
	if err != nil {
		return err
	}
	return os.WriteFile(to, raw, 0o600)
}

// SignIn returns the command line with which an agent signs in, or signs out.
func (r *Registry) SignIn(id string, out bool) ([]string, error) {
	argv := r.find(id)
	if argv == nil {
		return nil, fmt.Errorf("%s is not installed yet", r.defs[id].Name)
	}
	argv = slices.Clone(argv)
	word := "login"
	if out {
		word = "logout"
	}
	switch id {
	case "claude":
		return append(argv, "auth", word), nil
	case "codex", "antigravity":
		return append(argv, word), nil
	}
	return nil, fmt.Errorf("%s is not signed in here", r.defs[id].Name)
}
