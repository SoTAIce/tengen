package server

import (
	"context"
	"errors"
	"os"
	"time"

	"tengen/internal/agent"
	"tengen/internal/term"
)

// AgentAccounts is what clients see of the sign-ins of an agent.
type AgentAccounts struct {
	Agent     string          `json:"agent"`
	Name      string          `json:"name"`
	CanSwitch bool            `json:"canSwitch"` // it can have several at a time
	Accounts  []agent.Account `json:"accounts"`
	Login     *Login          `json:"login,omitempty"`
}

// Login is a terminal in which an agent signs in or out.
type Login struct {
	Terminal string `json:"terminal"`
	Account  string `json:"account"`
	Out      bool   `json:"out"`
	Running  bool   `json:"running"`
	ExitCode int    `json:"exitCode"`
}

// agents that can tell about their sign-in
var signsIn = []string{"claude", "codex", "antigravity"}

func (h *Hub) accounts() []AgentAccounts {
	out := []AgentAccounts{}
	installed := map[string]string{}
	for _, a := range h.agents.List() {
		if a.Installed {
			installed[a.ID] = a.Name
		}
	}
	for _, id := range signsIn {
		if installed[id] == "" {
			continue
		}
		x := AgentAccounts{Agent: id, Name: installed[id], CanSwitch: h.agents.CanSwitch(id), Accounts: h.agents.Accounts(id)}
		h.mu.Lock()
		if l, ok := h.logins[id]; ok {
			if s := h.sessions[l.Terminal]; s != nil {
				info := s.Info()
				l.Running, l.ExitCode = !info.Exited, info.ExitCode
			}
			x.Login = &l
		}
		h.mu.Unlock()
		out = append(out, x)
	}
	return out
}

// watchUsage keeps the numbers fresh while somebody looks at the page, reads
// the feed or has a dashboard.
func (h *Hub) watchUsage() {
	for {
		h.mu.Lock()
		closing := h.closing
		h.mu.Unlock()
		if closing {
			return
		}
		h.keepUsageFresh()
		time.Sleep(5 * time.Second)
	}
}

func (h *Hub) keepUsageFresh() {
	h.feed.mu.Lock()
	read := time.Since(h.feed.asked) < 2*time.Minute
	h.feed.mu.Unlock()
	if h.screens.Load() > 0 || read {
		h.refreshUsage(agent.Watched)
	} else if ids := h.push.Load().wants(); len(ids) > 0 {
		h.refreshUsage(agent.Pushed, ids...)
	}
}

// refreshUsage asks again where the last answers are too old for this reason, of
// all agents if none are named.
func (h *Hub) refreshUsage(why agent.Reason, ids ...string) {
	if h.agents.RefreshUsage(context.Background(), why, ids...) {
		h.changed()
	}
}

// UseAccount switches an agent to another account. Conversations that are open
// change with their next message.
func (h *Hub) UseAccount(id, account string) error {
	if err := h.agents.UseAccount(id, account); err != nil {
		return err
	}
	h.changed()
	h.agents.AskAgain()
	h.refreshModels()
	return nil
}

func (h *Hub) RemoveAccount(id, account string) error {
	if account == "" {
		return errors.New("your own account cannot be removed, sign out instead")
	}
	for _, t := range h.Snapshot().Terminals {
		if t.Agent == id && t.Account == account && t.Running {
			if t.Status.State == "working" || t.Status.State == "blocked" {
				return errors.New("an agent works with this account, wait for it or stop it first")
			}
			h.stopSessions([]string{t.ID})
		}
	}
	h.EndLogin(id)
	defer h.changed()
	return h.agents.RemoveAccount(id, account)
}

// Login opens a terminal in which the agent signs in, or out.
func (h *Hub) Login(id, account string, out bool) (*Login, error) {
	argv, err := h.agents.SignIn(id, out)
	if err != nil {
		return nil, err
	}
	env, err := h.agents.WithAccount(append(cleanEnv(os.Environ()), "TERM=xterm-256color", "COLORTERM=truecolor"), id, account)
	if err != nil {
		return nil, err
	}
	h.EndLogin(id)
	l := Login{Terminal: "login-" + id, Account: account, Out: out}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.closing {
		return nil, errors.New("the daemon is shutting down")
	}
	s, err := term.Start(term.Options{Argv: argv, Dir: h.home, Env: env, OnChange: func() { h.changed() }})
	if err != nil {
		return nil, err
	}
	h.sessions[l.Terminal], h.logins[id] = s, l
	go func() {
		<-s.Done()
		if s.Info().ExitCode != 0 { // given up, so that most likely nothing is different
			h.refreshUsage(agent.Wanted)
		} else if h.agents.RereadUsage(context.Background(), id, account) {
			h.changed()
		}
		if !out && s.Info().ExitCode == 0 {
			for _, a := range h.agents.Accounts(id) {
				if a.ID == account && a.Usage != nil && a.Usage.SignedIn {
					h.UseAccount(id, account)
				}
			}
		}
		h.agents.AskAgain()
		h.refreshModels()
	}()
	l.Running = true
	return &l, nil
}

// EndLogin closes the terminal for signing in.
func (h *Hub) EndLogin(id string) {
	h.mu.Lock()
	l, ok := h.logins[id]
	delete(h.logins, id)
	h.mu.Unlock()
	if ok {
		h.stopSessions([]string{l.Terminal})
		h.changed()
	}
}
