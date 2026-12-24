package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"
)

// meter stands in for the CLIs and the clock.
type meter struct {
	mu    sync.Mutex
	at    time.Time
	reads []string
	usage Usage
	err   error
	slow  chan struct{}
}

func (m *meter) source() Source {
	return Source{Has: func(string) bool { return true }, Now: m.now, Read: func(_ context.Context, id, account string) (Usage, error) {
		if m.slow != nil {
			<-m.slow
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.reads = append(m.reads, id+"/"+account)
		return m.usage, m.err
	}}
}

func (m *meter) now() time.Time { m.mu.Lock(); defer m.mu.Unlock(); return m.at }

func (m *meter) pass(d time.Duration) { m.mu.Lock(); m.at = m.at.Add(d); m.mu.Unlock() }

func (m *meter) answer(u Usage, err error) { m.mu.Lock(); m.usage, m.err = u, err; m.mu.Unlock() }

// count returns how often an account was read since the last time.
func (m *meter) count(key string) (n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reads = slices.DeleteFunc(m.reads, func(s string) bool {
		if s == key {
			n++
		}
		return s == key
	})
	return
}

func metered(t *testing.T, home string, m *meter) *Registry {
	t.Helper()
	r, err := Load(home)
	if err != nil {
		t.Fatal(err)
	}
	r.UseSource(m.source())
	return r
}

func half(used float64) Usage {
	return Usage{SignedIn: true, Email: "a@b.c", Windows: []Window{{Minutes: fiveHours, Used: used}}}
}

func own(r *Registry, id string) *Usage { return r.Accounts(id)[0].Usage }

func TestUsageIsReadSeldom(t *testing.T) {
	for _, c := range []struct {
		id    string
		why   Reason
		least time.Duration
	}{
		{"claude", Watched, 10 * time.Minute}, {"claude", Pushed, 10 * time.Minute}, {"claude", Wanted, time.Minute},
		{"codex", Watched, 5 * time.Minute}, {"codex", Pushed, 10 * time.Minute}, {"codex", Wanted, 15 * time.Second},
		{"antigravity", Watched, 5 * time.Minute}, {"antigravity", Pushed, 10 * time.Minute}, {"antigravity", Wanted, 15 * time.Second},
	} {
		m := &meter{at: time.Now(), usage: half(10)}
		r := metered(t, t.TempDir(), m)
		r.RefreshUsage(context.Background(), c.why)
		if n := m.count(c.id + "/"); n != 1 {
			t.Fatalf("%+v: read %d times at first", c, n)
		}
		m.pass(c.least - time.Second)
		if r.RefreshUsage(context.Background(), c.why); m.count(c.id+"/") != 0 {
			t.Errorf("%+v: too early", c)
		}
		m.pass(time.Second)
		if r.RefreshUsage(context.Background(), c.why); m.count(c.id+"/") != 1 {
			t.Errorf("%+v: not read again", c)
		}
	}
}

// Whatever comes together, and in whatever order, a day of looking all the time
// must not read Claude more than every ten minutes.
func TestClaudeOverADay(t *testing.T) {
	begun := time.Now()
	m := &meter{at: begun, usage: half(10)}
	r := metered(t, t.TempDir(), m)
	last := time.Time{}
	for i := 0; m.now().Before(begun.Add(24 * time.Hour)); i++ {
		r.RefreshUsage(context.Background(), []Reason{Watched, Pushed}[i%2])
		if m.count("claude/") > 0 {
			if gap := m.now().Sub(last); !last.IsZero() && gap < 10*time.Minute {
				t.Fatal("read again after", gap)
			}
			last = m.now()
		}
		m.pass(37 * time.Second)
	}
}

func TestUsageReadOnceForAll(t *testing.T) {
	m := &meter{at: time.Now(), usage: half(10), slow: make(chan struct{})}
	r := metered(t, t.TempDir(), m)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() { r.RefreshUsage(context.Background(), []Reason{Watched, Pushed, Wanted}[i%3]) })
	}
	time.Sleep(20 * time.Millisecond)
	close(m.slow)
	wg.Wait()
	for _, id := range []string{"claude/", "codex/", "antigravity/"} {
		if n := m.count(id); n != 1 {
			t.Errorf("%s was read %d times", id, n)
		}
	}
}

func TestUsageRestsAfterFailures(t *testing.T) {
	home := t.TempDir()
	m := &meter{at: time.Now(), usage: half(42)}
	r := metered(t, home, m)
	r.RefreshUsage(context.Background(), Watched)
	read := own(r, "claude").At
	m.pass(10 * time.Minute)
	m.answer(Usage{}, errors.New("whatever it says"))
	m.count("claude/")
	for i, minutes := range []int{10, 20, 40, 60, 60} {
		r.RefreshUsage(context.Background(), Wanted)
		if n := m.count("claude/"); n != 1 {
			t.Fatalf("try %d: read %d times", i, n)
		}
		rests := time.Duration(minutes) * time.Minute
		u := own(r, "claude")
		if u.Error != "whatever it says" || !u.Retry.Equal(m.now().Add(rests)) || !u.At.Equal(read) || len(u.Windows) != 1 || u.Windows[0].Used != 42 {
			t.Fatalf("try %d: %+v", i, u)
		}
		if i == 2 { // Tengen starts again in the middle of it
			r = metered(t, home, m)
			if again := own(r, "claude"); again == nil || again.Error != u.Error || !again.Retry.Equal(u.Retry) || !again.At.Equal(read) || again.Windows[0].Used != 42 {
				t.Fatalf("after a restart: %+v", again)
			}
		}
		m.pass(rests - time.Second)
		for _, why := range []Reason{Watched, Pushed, Wanted} {
			if r.RefreshUsage(context.Background(), why); m.count("claude/") != 0 {
				t.Fatalf("try %d: read while it rests, reason %d", i, why)
			}
		}
		m.pass(time.Second)
	}
	m.answer(half(50), nil)
	r.RefreshUsage(context.Background(), Wanted)
	if u := own(r, "claude"); u.Error != "" || !u.Retry.IsZero() || u.Windows[0].Used != 50 || !u.At.Equal(m.now()) {
		t.Fatalf("after a success: %+v", u)
	}
	m.pass(time.Minute)
	m.answer(Usage{}, errors.New("again"))
	r.RefreshUsage(context.Background(), Wanted)
	if u := own(r, "claude"); !u.Retry.Equal(m.now().Add(10 * time.Minute)) {
		t.Errorf("the failures before were not forgotten: %+v", u)
	}
}

func TestUsageAfterRestart(t *testing.T) {
	home := t.TempDir()
	m := &meter{at: time.Now(), usage: half(42)}
	metered(t, home, m).RefreshUsage(context.Background(), Watched)
	m.pass(4 * time.Minute)
	m.reads = nil
	r := metered(t, home, m)
	if r.RefreshUsage(context.Background(), Watched); len(m.reads) != 0 || own(r, "codex").Windows[0].Used != 42 {
		t.Error("read again:", m.reads)
	}
	// If the clock was changed, it must not wait until the old time comes.
	m.pass(-24 * time.Hour)
	if r.RefreshUsage(context.Background(), Watched); m.count("claude/") != 1 {
		t.Error("not read after the clock went back")
	}
}

func TestClaudeWithoutNumbers(t *testing.T) {
	m := &meter{at: time.Now(), usage: Usage{SignedIn: true, Plan: "API key"}}
	r := metered(t, t.TempDir(), m)
	r.RefreshUsage(context.Background(), Watched)
	if u := own(r, "claude"); u.Error != "" || u.Windows == nil || len(u.Windows) != 0 {
		t.Fatalf("an API key has none: %+v", u)
	}
	m.pass(10 * time.Minute)
	m.answer(half(30), nil)
	r.RefreshUsage(context.Background(), Watched)
	read := m.now()
	m.pass(10 * time.Minute)
	m.answer(Usage{SignedIn: true, Email: "a@b.c"}, nil)
	r.RefreshUsage(context.Background(), Watched)
	if u := own(r, "claude"); u.Error == "" || len(u.Windows) != 1 || u.Windows[0].Used != 30 || !u.At.Equal(read) || !u.Retry.Equal(m.now().Add(10*time.Minute)) {
		t.Errorf("the last numbers are lost: %+v", u)
	}
	if u := own(r, "codex"); u.Error != "" || len(u.Windows) != 0 {
		t.Errorf("this is only about Claude: %+v", u)
	}
	// Somebody else has signed in, with an API key.
	m.answer(Usage{SignedIn: true}, nil)
	r.RereadUsage(context.Background(), "claude", "")
	if u := own(r, "claude"); u.Error != "" || len(u.Windows) != 0 {
		t.Errorf("another account: %+v", u)
	}
}

func TestUsageAfterSignIn(t *testing.T) {
	m := &meter{at: time.Now(), err: errors.New("no")}
	r := metered(t, t.TempDir(), m)
	work, err := r.AddAccount("claude", "Work")
	if err != nil {
		t.Fatal(err)
	}
	r.RefreshUsage(context.Background(), Watched)
	m.reads = nil
	m.pass(time.Second)
	m.answer(half(5), nil)
	r.RereadUsage(context.Background(), "claude", work)
	if len(m.reads) != 1 || m.reads[0] != "claude/"+work {
		t.Error("read", m.reads)
	}
	if u := r.Accounts("claude"); u[0].Usage.Error == "" || u[1].Usage.Error != "" || !u[1].Usage.Retry.IsZero() {
		t.Errorf("%+v %+v", u[0].Usage, u[1].Usage)
	}
	// Who has not signed in is no failure.
	m.answer(Usage{}, nil)
	r.RereadUsage(context.Background(), "claude", work)
	m.reads = nil
	m.pass(time.Minute)
	if r.RefreshUsage(context.Background(), Wanted); len(m.reads) != 1 {
		t.Error("read", m.reads)
	}
	if err := r.RemoveAccount("claude", work); err != nil {
		t.Fatal(err)
	}
	r.saveUsage()
	var kept map[string]any
	raw, _ := os.ReadFile(filepath.Join(r.home, "usage.json"))
	if json.Unmarshal(raw, &kept) != nil || kept["claude/"] == nil || kept["claude/"+work] != nil {
		t.Error(string(raw))
	}
}

func TestUsageAnswers(t *testing.T) {
	who := `{"response":{"request_id":"who","response":{"account":{"tokenSource":"none"}}}}` + "\n"
	if u, err := claudeUsage([]byte(who + `{"response":{"request_id":"usage","error":"not signed in"}}`)); err != nil || u.SignedIn {
		t.Error("who is signed out counts as a failure:", u, err)
	}
	if _, err := claudeUsage([]byte(`{"response":{"request_id":"usage","response":{"rate_limits":null}}}`)); err == nil {
		t.Error("nobody has said who it is about")
	}
	for name, text := range map[string]string{
		"refused": `{"id":2,"result":{"account":{"type":"chatgpt","email":"a@b.c"}}}` + "\n" + `{"id":3,"error":{"message":"429 Too Many Requests"}}`,
		"reverse": `{"id":3,"error":{"message":"429 Too Many Requests"}}` + "\n" + `{"id":2,"result":{"account":{"type":"chatgpt","email":"a@b.c"}}}`,
		"both":    `{"id":2,"error":{"message":"no"}}` + "\n" + `{"id":3,"error":{"message":"429 Too Many Requests"}}`,
	} {
		if _, err := codexUsage([]byte(text)); err == nil || err.Error() != "429 Too Many Requests" {
			t.Errorf("%s: %v", name, err)
		}
	}
}
