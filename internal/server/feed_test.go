package server

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"tengen/internal/result"
)

func (e *env) feed(tok, path string, out any) (int, string) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.url+path, nil)
	req.Header.Set("Authorization", "Bearer "+tok)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if out != nil {
		if err := json.Unmarshal(raw, out); err != nil {
			e.t.Fatal(err, string(raw))
		}
	}
	return resp.StatusCode, string(raw)
}

type events struct {
	Last   int64
	Events []FeedEvent
}

// happens waits for an event.
func (e *env) happens(after int64, kind string) FeedEvent {
	e.t.Helper()
	var got events
	for end := time.Now().Add(10 * time.Second); time.Now().Before(end); {
		e.feed("reader", "/feed/v1/events?names=1&wait=2&after="+itoa(after), &got)
		for _, x := range got.Events {
			if x.Kind == kind {
				return x
			}
		}
		time.Sleep(30 * time.Millisecond)
	}
	e.t.Fatalf("no %s in %+v", kind, got.Events)
	return FeedEvent{}
}

func itoa(n int64) string { raw, _ := json.Marshal(n); return string(raw) }

func TestFeedIsApart(t *testing.T) {
	e := setup(t)
	for _, c := range []struct {
		token, path string
		want        int
	}{
		{"reader", "/feed/v1/state", 200}, {"reader", "/feed/v1/events", 200},
		{token, "/feed/v1/state", 401}, {"", "/feed/v1/state", 401},
		{"reader", "/api/state", 401}, {"reader", "/api/usage", 401}, {"reader", "/feed/v1/other", 404},
	} {
		if got, _ := e.feed(c.token, c.path, nil); got != c.want {
			t.Errorf("%q %s: %d, want %d", c.token, c.path, got, c.want)
		}
	}
	req, _ := http.NewRequest("POST", e.url+"/feed/v1/state", nil)
	req.Header.Set("Authorization", "Bearer reader")
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != 405 {
		t.Error("can be written to:", resp.StatusCode, err)
	}
}

func TestFeed(t *testing.T) {
	defer func(d time.Duration) { settled = d }(settled)
	settled = 200 * time.Millisecond
	e := team(t, true, false)
	fine := "true"
	e.set(RepoEdit{Check: &fine})
	var s Feed
	e.feed("reader", "/feed/v1/state?names=1", &s)
	begun := s.Last
	h := e.begin(ToolArgs{Task: "sleep 1; echo secret-words > b.txt", Name: "part one"})
	x := e.happens(begun, "started")
	if x.Task != e.ws.TaskID || x.Project == "" || x.ID <= begun {
		t.Errorf("%+v", x)
	}
	e.ok("did it", "wait", ToolArgs{})
	for end := time.Now().Add(5 * time.Second); x.Terminal != h && time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		var got events
		e.feed("reader", "/feed/v1/events?names=1&after="+itoa(begun), &got)
		for _, y := range got.Events {
			if y.Kind == "done" && y.Terminal == h {
				x = y
			}
		}
	}
	if x.Terminal != h || x.Role != "helper" || x.Helper != "part one" || x.Parent == "" {
		t.Errorf("the helper: %+v", x)
	}
	e.ok("b.txt", "merge", ToolArgs{Helper: h})
	e.accept(e.ws.ID, false)
	e.happens(begun, "check_passed")
	done := e.happens(begun, "applied")
	e.must("POST", "/api/workspaces/"+e.ws.ID+"/undo", nil, nil)
	if y := e.happens(done.ID, "undone"); y.Task != e.ws.TaskID {
		t.Errorf("%+v", y)
	}

	// Names only for who asks, and nothing of what was said at all.
	_, raw := e.feed("reader", "/feed/v1/state", &s)
	_, more := e.feed("reader", "/feed/v1/events", nil)
	_, named := e.feed("reader", "/feed/v1/state?names=1", nil)
	for _, not := range []string{"secret-words", "part one", e.home, "did it"} {
		if strings.Contains(raw+more, not) {
			t.Errorf("tells %q: %s %s", not, raw, more)
		}
	}
	if !strings.Contains(named, "part one") || strings.Contains(named, "secret-words") {
		t.Error(named)
	}
	if len(s.Tasks) != 1 || len(s.Tasks[0].Agents) != 2 || s.Tasks[0].Agents[0].Role != "lead" || s.Tasks[0].Agents[1].Parent != s.Tasks[0].Agents[0].ID {
		t.Errorf("%+v", s.Tasks)
	}

	// Who comes back later is told nothing twice, also after a restart.
	var got events
	if e.feed("reader", "/feed/v1/events?after="+itoa(s.Last), &got); len(got.Events) != 0 {
		t.Errorf("%+v", got.Events)
	}
	last := got.Last
	e.hub.Close()
	e.start()
	e.until("the start", func(State) bool { e.hub.feed.mu.Lock(); defer e.hub.feed.mu.Unlock(); return e.hub.feed.ready })
	time.Sleep(2 * settled)
	e.feed("reader", "/feed/v1/state", &s)
	if e.feed("reader", "/feed/v1/events?after="+itoa(last), &got); len(got.Events) != 0 || len(s.Tasks) != 1 || s.Last < last {
		t.Errorf("after a restart: %d before, %+v %+v", last, got, s)
	}
}

func TestFeedWaits(t *testing.T) {
	e := setup(t)
	var got events
	begun := time.Now()
	e.feed("reader", "/feed/v1/events?wait=1&after="+itoa(time.Now().Add(time.Hour).UnixMilli()), &got)
	if d := time.Since(begun); d < 900*time.Millisecond || d > 5*time.Second || got.Events == nil {
		t.Error("waited", d)
	}
	ended := make(chan struct{})
	go func() {
		e.feed("reader", "/feed/v1/events?wait=50&after="+itoa(time.Now().Add(time.Hour).UnixMilli()), nil)
		close(ended)
	}()
	time.Sleep(200 * time.Millisecond)
	e.hub.Close()
	select {
	case <-ended:
	case <-time.After(3 * time.Second):
		t.Error("who waits keeps Tengen from ending")
	}
}

func TestFeedTokensByDay(t *testing.T) {
	f := newFeed()
	day := time.Date(2026, 12, 20, 12, 0, 0, 0, time.Local)
	f.count("x", []result.Turn{
		{End: day, Tokens: &result.Tokens{In: 1, Out: 2}}, {End: day.Add(time.Hour), Tokens: &result.Tokens{In: 10}},
		{End: day.AddDate(0, 0, 1)}, {Start: day.AddDate(0, 0, 2), Tokens: &result.Tokens{Cached: 5}},
	})
	if u := f.used["x"]; len(u) != 2 || u[0].day != "2026-12-20" || u[0].Tokens != (result.Tokens{In: 11, Out: 2}) || u[1].day != "2026-12-22" {
		t.Errorf("%+v", u)
	}
}
