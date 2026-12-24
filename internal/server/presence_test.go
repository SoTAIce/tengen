package server

import (
	"context"
	"testing"
	"time"

	"github.com/coder/websocket"
)

func TestPresenceAndQuit(t *testing.T) {
	t.Parallel()
	e := setup(t)
	screens := func(want int) {
		t.Helper()
		var p Presence
		for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
			if e.must("GET", "/api/presence", nil, &p); p.Screens == want {
				return
			}
		}
		t.Fatalf("%+v, want %d screens", p, want)
	}
	screens(0)
	c, _, err := websocket.Dial(context.Background(), e.url+"/api/events", &websocket.DialOptions{Subprotocols: []string{"narwhal", "auth." + token}})
	if err != nil {
		t.Fatal(err)
	}
	screens(1)
	c.CloseNow()
	screens(0)
	e.must("POST", "/api/quit", struct{}{}, nil)
	select {
	case <-e.hub.Quit():
	case <-time.After(time.Second):
		t.Fatal("nobody was told to quit")
	}
}

func TestNews(t *testing.T) {
	t.Parallel()
	e := setup(t)
	var got []News
	if e.must("GET", "/api/news", nil, &got); got == nil || len(got) != 0 {
		t.Fatalf("%+v", got)
	}
}
