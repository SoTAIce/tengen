package cli

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMCP(t *testing.T) {
	progressEvery = 20 * time.Millisecond
	cancelled := make(chan bool, 1)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/terminals/T/tools", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"name":"delegate","description":"d","inputSchema":{"enum":["codex"]}}]`)
	})
	mux.HandleFunc("POST /api/terminals/T/tools/delegate", func(w http.ResponseWriter, r *http.Request) {
		var in struct{ Agent, Task string }
		json.NewDecoder(r.Body).Decode(&in)
		switch in.Task {
		case "slow":
			time.Sleep(100 * time.Millisecond)
		case "forever":
			<-r.Context().Done()
			cancelled <- true
			return
		case "bad":
			w.WriteHeader(422)
			fmt.Fprint(w, `{"error":"no luck"}`)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"text": in.Agent + " did " + in.Task + r.Header.Get("Authorization")})
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	home := t.TempDir()
	t.Setenv("NARWHAL_HOME", home)
	t.Setenv("NARWHAL_TERMINAL_ID", "T")
	os.WriteFile(filepath.Join(home, "daemon.json"), []byte(`{"url":"`+srv.URL+`","token":"k"}`), 0o600)

	in, toServer := io.Pipe()
	fromServer, out := io.Pipe()
	ended := make(chan error, 1)
	go func() { ended <- serveMCP(in, out) }()
	lines := bufio.NewScanner(fromServer)
	next := func(want ...string) {
		t.Helper()
		if !lines.Scan() {
			t.Fatal("no answer")
		}
		for _, w := range want {
			if !strings.Contains(lines.Text(), w) {
				t.Errorf("%q not in %s", w, lines.Text())
			}
		}
	}
	say := func(s string) { io.WriteString(toServer, s+"\n") }
	call := func(id int, task, meta string) {
		say(fmt.Sprintf(`{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"delegate","arguments":{"agent":"codex","task":%q}%s}}`, id, task, meta))
	}
	say(`{"jsonrpc":"2.0","id":0,"method":"initialize","params":{"protocolVersion":"2025-03-26"}}`)
	next(`"id":0`, `"protocolVersion":"2025-03-26"`)
	say(`{"jsonrpc":"2.0","method":"notifications/initialized"}`)
	say(`{"jsonrpc":"2.0","id":"a","method":"tools/list"}`)
	next(`"id":"a"`, `"name":"delegate"`, `"enum":["codex"]`)
	say(`{"jsonrpc":"2.0","id":1,"method":"nope"}`)
	next(`-32601`)
	call(2, "x", "")
	next(`"id":2`, "codex did xBearer k", `"isError":false`)
	call(3, "bad", "")
	next(`"id":3`, "no luck", `"isError":true`)
	call(4, "slow", `,"_meta":{"progressToken":7}`)
	next("notifications/progress", `"progressToken":7`)
	for !strings.Contains(lines.Text(), `"id":4`) {
		next()
	}
	call(5, "forever", "")
	time.Sleep(50 * time.Millisecond)
	say(`{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":5}}`)
	<-cancelled
	call(6, "forever", "")
	time.Sleep(50 * time.Millisecond)
	toServer.Close() // the agent is gone
	<-cancelled
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
