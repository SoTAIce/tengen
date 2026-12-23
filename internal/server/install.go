package server

import (
	"context"
	"fmt"
	"io"
	"sync"
	"time"
)

// job is one installation. It belongs to the daemon and not to the terminal
// that asked for it, so that closing a conversation does not throw away a long
// download, and conversations that start meanwhile share it.
type job struct {
	mu   sync.Mutex
	text []byte
	more chan struct{} // closed when text has grown or the job has ended
	over bool
	err  error
}

func (j *job) add(text []byte, over bool, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.text, j.over, j.err = append(j.text, text...), over, err
	close(j.more)
	j.more = make(chan struct{})
}

func (j *job) Write(p []byte) (int, error) { j.add(p, false, nil); return len(p), nil }

const installLimit = time.Hour

// Install installs an agent, or joins an installation that is under way, and
// copies what it prints to out. Ending ctx leaves the installation alone.
func (h *Hub) Install(ctx context.Context, id string, out io.Writer) error {
	h.jobMu.Lock()
	j := h.jobs[id]
	if j == nil {
		j = &job{more: make(chan struct{})}
		h.jobs[id] = j
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), installLimit)
			defer cancel()
			_, err := h.agents.Install(ctx, id, false, j)
			h.jobMu.Lock()
			delete(h.jobs, id) // the next one tries again
			h.jobMu.Unlock()
			j.add(nil, true, err)
			h.changed()
			if err == nil {
				h.agents.AskAgain()
				h.refreshModels()
			}
		}()
	}
	h.jobMu.Unlock()
	for sent := 0; ; {
		j.mu.Lock()
		text, more, over, err := j.text[sent:], j.more, j.over, j.err
		j.mu.Unlock()
		if _, err := out.Write(text); err != nil {
			return err
		}
		if sent += len(text); over {
			return err
		}
		select {
		case <-more:
		case <-ctx.Done():
			return fmt.Errorf("stopped waiting: %w", ctx.Err())
		}
	}
}

func (h *Hub) installing() int {
	h.jobMu.Lock()
	defer h.jobMu.Unlock()
	return len(h.jobs)
}
