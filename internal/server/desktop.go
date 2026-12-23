package server

import (
	"context"
	"os"
	"runtime"
	"sync"
	"time"

	"narwhal/internal/gitx"
	"narwhal/internal/tools"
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

// Quit delivers when a client has asked the daemon to end.
func (h *Hub) Quit() <-chan struct{} { return h.quit }

func (h *Hub) askQuit() {
	select {
	case h.quit <- struct{}{}:
	default:
	}
}
