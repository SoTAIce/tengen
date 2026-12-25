package server

import (
	"context"
	"os"
	"runtime"
	"sync"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/status"
	"tengen/internal/tools"
)

// prep fetches what is missing on this computer. A nil prep is finished.
type prep struct {
	mu   sync.Mutex
	what string
	err  error
	done chan struct{}
}

func (p *prep) state() (what, failed string) {
	if p == nil {
		return "", ""
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.err != nil {
		return "", p.err.Error()
	}
	return p.what, ""
}

func (p *prep) wait() error {
	if p == nil {
		return nil
	}
	<-p.done
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.err
}

// findGit sets the git to use. Windows comes without one, so it is fetched
// there in the background, while the web page can say so.
func (h *Hub) findGit() {
	if git := tools.Git(h.home); git != "" {
		gitx.Use(git)
		return
	}
	if runtime.GOOS != "windows" {
		return
	}
	p := &prep{what: "git", done: make(chan struct{})}
	h.prep = p
	go func() {
		defer h.changed()
		defer close(p.done)
		var err error
		for try := range 3 {
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
			err = tools.InstallGit(ctx, h.home, os.Stdout)
			cancel()
			if err == nil {
				gitx.Use(tools.Git(h.home))
				break
			}
			time.Sleep(time.Duration(try+1) * 2 * time.Second)
		}
		p.mu.Lock()
		p.what, p.err = "", err
		p.mu.Unlock()
	}()
}

// Presence is what the desktop app needs to know when its window closes.
type Presence struct {
	Screens int `json:"screens"` // open web pages
	Busy    int `json:"busy"`    // agents at work or waiting for the user, and installations
}

func (h *Hub) Presence() Presence {
	p := Presence{Screens: int(h.screens.Load()), Busy: h.installing()}
	for _, t := range h.Snapshot().Terminals {
		if t.Running && (t.Status.State == "working" || t.Status.State == "blocked") {
			p.Busy++
		}
	}
	return p
}

// News is something that the user has not seen yet. The desktop app tells about
// it when no page is open.
type News struct {
	ID    string `json:"id"` // of the terminal
	Name  string `json:"name"`
	State string `json:"state"` // done, error or blocked
	Kind  string `json:"kind"`  // of what it waits for
	Text  string `json:"text"`
}

func (h *Hub) News() []News {
	out := []News{}
	s := h.Snapshot()
	names := map[string]string{}
	for _, w := range s.Workspaces {
		names[w.ID] = w.Name
	}
	for _, t := range s.Terminals {
		if !t.Unread || t.Judge == "lead" || t.Agent == agent.Shell {
			continue
		}
		text := t.Answer
		if t.Status.State == status.Blocked || t.Status.State == status.Error {
			text = askedOnMenu.ReplaceAllString(t.Status.Msg, "")
		}
		kind := t.Status.Kind
		switch {
		case t.Stuck != nil:
			kind, text = "stuck", t.Stuck.On
		case t.Limit:
			kind, text = "limit", t.Failed
		}
		out = append(out, News{ID: t.ID, Name: names[t.WorkspaceID], State: string(t.Status.State), Kind: kind, Text: text})
	}
	return out
}

// Quit delivers when a client has asked the daemon to end.
func (h *Hub) Quit() <-chan struct{} { return h.quit }

func (h *Hub) askQuit() {
	select {
	case h.quit <- struct{}{}:
	default:
	}
}
