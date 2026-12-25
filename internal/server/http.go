package server

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/gitx"
	"tengen/internal/move"
	"tengen/internal/store"
	"tengen/internal/term"

	"github.com/coder/websocket"
)

const (
	wsProtocol   = "tengen"
	maxBody      = 4 << 20
	writeTimeout = 10 * time.Second
	pingEvery    = 30 * time.Second
)

// Handler serves the API and the web UI. Every API call needs the token. It
// travels in a header rather than a cookie: cookies are shared between all
// ports of a host, so any dev server on this machine could read one.
func (h *Hub) Handler(token string, web fs.FS) http.Handler {
	api := http.NewServeMux()
	api.HandleFunc("GET /api/state", func(w http.ResponseWriter, r *http.Request) { reply(w, h.Snapshot(), nil) })
	api.HandleFunc("GET /api/events", h.serveEvents)
	api.HandleFunc("GET /api/news", handle(func(*http.Request, struct{}) (any, error) { return h.News(), nil }))
	api.HandleFunc("GET /api/presence", handle(func(*http.Request, struct{}) (any, error) { return h.Presence(), nil }))
	api.HandleFunc("POST /api/quit", handle(func(*http.Request, struct{}) (any, error) { h.askQuit(); return nil, nil }))

	api.HandleFunc("POST /api/repos", handle(func(r *http.Request, in struct {
		Path  string
		Begin bool
	}) (any, error) {
		return h.AddRepo(in.Path, in.Begin)
	}))
	api.HandleFunc("GET /api/folders", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.Folders(r.URL.Query().Get("path"))
	}))
	api.HandleFunc("PATCH /api/repos/{id}", handle(func(r *http.Request, in RepoEdit) (any, error) {
		return nil, h.EditRepo(r.PathValue("id"), in)
	}))
	api.HandleFunc("DELETE /api/repos/{id}", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.RemoveRepo(r.PathValue("id"))
	}))

	api.HandleFunc("POST /api/repos/{id}/look", handle(func(r *http.Request, in struct{ Ask bool }) (any, error) {
		return h.Look(r.Context(), r.PathValue("id"), in.Ask)
	}))
	api.HandleFunc("POST /api/repos/{id}/update", handle(func(r *http.Request, _ struct{}) (any, error) { return h.Update(r.PathValue("id")) }))
	api.HandleFunc("POST /api/repos/{id}/upload", handle(func(r *http.Request, in UploadTo) (any, error) {
		return h.Upload(r.Context(), r.PathValue("id"), in)
	}))
	api.HandleFunc("POST /api/repos/{id}/follow", handle(func(r *http.Request, in struct{ To string }) (any, error) {
		return h.Follow(r.Context(), r.PathValue("id"), in.To)
	}))
	api.HandleFunc("POST /api/clone", handle(func(_ *http.Request, in Get) (any, error) { return h.Get(in) }))
	api.HandleFunc("DELETE /api/clone/{id}", handle(func(r *http.Request, _ struct{}) (any, error) { h.Forget(r.PathValue("id")); return nil, nil }))
	api.HandleFunc("PUT /api/downloads", handle(func(_ *http.Request, in struct{ Dir string }) (any, error) { return nil, h.DownloadTo(in.Dir) }))
	api.HandleFunc("GET /api/github", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.GitHub(r.Context(), r.URL.Query().Has("fresh")), nil
	}))
	api.HandleFunc("POST /api/github", handle(func(r *http.Request, in struct{ Other bool }) (any, error) { return h.Connect(r.Context(), in.Other) }))
	api.HandleFunc("DELETE /api/github", handle(func(*http.Request, struct{}) (any, error) { return nil, h.Disconnect() }))
	api.HandleFunc("PUT /api/who", handle(func(_ *http.Request, in struct{ Name, Email string }) (any, error) {
		return nil, gitx.SetName(in.Name, in.Email)
	}))
	api.HandleFunc("GET /api/repos/{id}/check", handle(func(r *http.Request, _ struct{}) (any, error) {
		repo, err := h.repo(r.PathValue("id"))
		return map[string]string{"guess": guessCheck(repo.Path)}, err
	}))
	api.HandleFunc("GET /api/repos/{id}/record", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.Record(r.PathValue("id"))
	}))
	api.HandleFunc("PATCH /api/repos/{id}/record", handle(func(r *http.Request, in Record) (any, error) {
		return nil, h.EditRecord(r.PathValue("id"), in)
	}))

	api.HandleFunc("POST /api/workspaces", handle(func(r *http.Request, in NewTask) (any, error) { return h.CreateTask(in) }))
	api.HandleFunc("DELETE /api/workspaces/{id}", handle(func(r *http.Request, _ struct{}) (any, error) {
		kept, err := h.RemoveWorkspace(r.PathValue("id"), r.URL.Query().Get("force") == "1")
		return map[string]bool{"keptBranch": kept}, err
	}))
	api.HandleFunc("POST /api/workspaces/{id}/repos", handle(func(r *http.Request, in struct{ RepoID string }) (any, error) {
		return h.AddSide(r.PathValue("id"), in.RepoID)
	}))
	api.HandleFunc("GET /api/workspaces/{id}/diff", handle(func(r *http.Request, _ struct{}) (any, error) {
		ws, repo, err := h.workspace(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return h.diff(ws, repo)
	}))
	api.HandleFunc("GET /api/workspaces/{id}/files", handle(func(r *http.Request, _ struct{}) (any, error) {
		ws, repo, err := h.workspace(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		files, more, err := gitx.Files(h.gitAt(ws, repo))
		return map[string]any{"files": files, "more": more}, err
	}))
	api.HandleFunc("GET /api/storage", handle(func(*http.Request, struct{}) (any, error) {
		places := move.Places(h.home)
		for i := range places {
			places[i].Size, _ = move.Size(places[i].Path)
		}
		return places, nil
	}))
	api.HandleFunc("GET /api/workspaces/{id}/file", h.serveFile)
	api.HandleFunc("POST /api/workspaces/{id}/site", handle(func(r *http.Request, _ struct{}) (any, error) {
		url, err := h.Site(r.PathValue("id"))
		return map[string]string{"url": url}, err
	}))
	api.HandleFunc("POST /api/workspaces/{id}/accept", handle(func(r *http.Request, in struct{ Anyway bool }) (any, error) {
		return h.AcceptAll(r.PathValue("id"), in.Anyway)
	}))
	api.HandleFunc("POST /api/workspaces/{id}/undo", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.UndoAll(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/tasks/{id}/stop", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.StopTask(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/workspaces/{id}/terminals", handle(func(r *http.Request, in struct{ Agent, Prompt string }) (any, error) {
		return h.OpenTerminal(store.Terminal{WorkspaceID: r.PathValue("id"), Agent: in.Agent, Prompt: in.Prompt}, "")
	}))
	api.HandleFunc("POST /api/workspaces/{id}/notes", handle(func(r *http.Request, in store.Note) (any, error) {
		in.WorkspaceID = r.PathValue("id")
		return h.AddNote(in)
	}))
	api.HandleFunc("POST /api/workspaces/{id}/notes/send", handle(func(r *http.Request, in struct{ TerminalID string }) (any, error) {
		return nil, h.SendNotes(r.PathValue("id"), in.TerminalID)
	}))
	api.HandleFunc("DELETE /api/notes/{id}", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.RemoveNote(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/workspaces/{id}/commit", handle(func(r *http.Request, in struct{ Message string }) (any, error) {
		ws, repo, err := h.workspace(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return nil, gitx.Commit(h.gitAt(ws, repo), in.Message)
	}))

	api.HandleFunc("DELETE /api/terminals/{id}", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.CloseTerminal(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/terminals/{id}/restart", handle(func(r *http.Request, in struct{ Resume bool }) (any, error) {
		return nil, h.Restart(r.PathValue("id"), in.Resume)
	}))
	api.HandleFunc("POST /api/terminals/{id}/send", handle(func(r *http.Request, in struct{ Text string }) (any, error) {
		return nil, h.Send(r.PathValue("id"), in.Text)
	}))
	api.HandleFunc("GET /api/terminals/{id}/result", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.Pieces(r.PathValue("id"))
	}))
	api.HandleFunc("GET /api/terminals/{id}/redo", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.CanRedo(r.PathValue("id"), RedoTo{Turn: r.FormValue("turn"), Back: r.FormValue("back") != ""})
	}))
	api.HandleFunc("POST /api/terminals/{id}/redo", handle(func(r *http.Request, in RedoTo) (any, error) {
		return nil, h.Redo(r.PathValue("id"), in)
	}))
	api.HandleFunc("GET /api/terminals/{id}/tools", handle(func(r *http.Request, _ struct{}) (any, error) {
		t, err := h.terminal(r.PathValue("id"))
		return h.Tools(t), err
	}))
	api.HandleFunc("POST /api/terminals/{id}/tools/{name}", handle(func(r *http.Request, in ToolArgs) (any, error) {
		return h.CallTool(r.Context(), r.PathValue("id"), r.PathValue("name"), in)
	}))
	api.HandleFunc("POST /api/terminals/{id}/plan", handle(func(r *http.Request, in struct {
		Approve bool
		Note    string
		Parts   []store.Part
		At      time.Time // of the plan that the user has seen
	}) (any, error) {
		return nil, h.DecidePlan(r.PathValue("id"), in.Approve, in.Note, in.Parts, in.At)
	}))
	api.HandleFunc("PATCH /api/tasks/{id}", handle(func(r *http.Request, in TaskEdit) (any, error) {
		return nil, h.EditTask(r.PathValue("id"), in)
	}))
	api.HandleFunc("GET /api/workspaces/{id}/chat", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.Chat(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/workspaces/{id}/chat", handle(func(r *http.Request, in store.Message) (any, error) {
		return nil, h.Say(r.PathValue("id"), in)
	}))
	api.HandleFunc("GET /api/workspaces/{id}/back", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.Back(r.PathValue("id"), BackTo{Terminal: r.FormValue("terminal"), Turn: r.FormValue("turn"), Mark: r.FormValue("mark")})
	}))
	api.HandleFunc("GET /api/workspaces/{id}/moments", handle(func(r *http.Request, _ struct{}) (any, error) {
		return h.Moments(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/workspaces/{id}/back", handle(func(r *http.Request, in BackTo) (any, error) {
		return nil, h.GoBack(r.PathValue("id"), in)
	}))
	api.HandleFunc("DELETE /api/workspaces/{id}/queue", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.Unqueue(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/terminals/{id}/session", handle(func(r *http.Request, in struct {
		ID    string
		Usage AgyUsage
	}) (any, error) {
		id := r.PathValue("id")
		if t, err := h.terminal(id); err == nil && t.Agent == "antigravity" && h.tokens.report(id, in.Usage, time.Now()) {
			h.changed()
		}
		return nil, h.SetSession(id, in.ID)
	}))
	api.HandleFunc("POST /api/agents/{id}/install", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		err := h.Install(r.Context(), r.PathValue("id"), flusher{w, http.NewResponseController(w)})
		if err != nil {
			fmt.Fprintf(w, "\x00%v", err)
		}
	})
	type account struct {
		ID   string `json:"id"`
		Name string `json:"name"`
	}
	api.HandleFunc("POST /api/usage", handle(func(*http.Request, struct{}) (any, error) { go h.refreshUsage(agent.Wanted); return nil, nil }))
	h.remoteRoutes(api)
	api.HandleFunc("GET /api/push", handle(func(*http.Request, struct{}) (any, error) { return h.push.Load().view(), nil }))
	api.HandleFunc("PUT /api/push", handle(func(_ *http.Request, in PushEdit) (any, error) {
		if err := h.push.Load().edit(in); err != nil {
			return nil, err
		}
		return h.push.Load().view(), nil
	}))
	api.HandleFunc("POST /api/push/test", handle(func(r *http.Request, in PushEdit) (any, error) { return h.push.Load().try(r.Context(), in) }))
	api.HandleFunc("POST /api/agents/{id}/accounts", handle(func(r *http.Request, in account) (any, error) {
		id, err := h.agents.AddAccount(r.PathValue("id"), in.Name)
		h.changed()
		return account{ID: id}, err
	}))
	api.HandleFunc("POST /api/agents/{id}/account", handle(func(r *http.Request, in account) (any, error) {
		return nil, h.UseAccount(r.PathValue("id"), in.ID)
	}))
	api.HandleFunc("DELETE /api/agents/{id}/accounts/{account}", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.RemoveAccount(r.PathValue("id"), r.PathValue("account"))
	}))
	api.HandleFunc("POST /api/agents/{id}/login", handle(func(r *http.Request, in struct {
		Account string
		Out     bool
	}) (any, error) {
		return h.Login(r.PathValue("id"), in.Account, in.Out)
	}))
	api.HandleFunc("DELETE /api/agents/{id}/login", handle(func(r *http.Request, _ struct{}) (any, error) {
		h.EndLogin(r.PathValue("id"))
		return nil, nil
	}))
	api.HandleFunc("POST /api/models", handle(func(*http.Request, struct{}) (any, error) { h.refreshModels(); return nil, nil }))
	api.HandleFunc("POST /api/terminals/{id}/answer", handle(func(r *http.Request, in struct {
		Menu, Verdict, About string
		term.Choice
	}) (any, error) {
		return nil, h.Answer(r.PathValue("id"), in.Menu, in.Choice, in.Verdict, in.About)
	}))
	api.HandleFunc("POST /api/terminals/{id}/say", handle(func(r *http.Request, in struct{ Text string }) (any, error) {
		return nil, h.TellHelper(r.PathValue("id"), in.Text)
	}))
	api.HandleFunc("POST /api/terminals/{id}/interrupt", handle(func(r *http.Request, _ struct{}) (any, error) {
		return nil, h.Interrupt(r.PathValue("id"))
	}))
	api.HandleFunc("POST /api/terminals/{id}/aside", handle(func(r *http.Request, in struct{ Text string }) (any, error) {
		return nil, h.Aside(r.PathValue("id"), in.Text)
	}))
	api.HandleFunc("PUT /api/terminals/{id}/aside", handle(func(r *http.Request, in struct {
		At     time.Time
		Closed bool
	}) (any, error) {
		return nil, h.CloseAside(r.PathValue("id"), in.At, in.Closed)
	}))
	api.HandleFunc("POST /api/terminals/{id}/compact", handle(func(r *http.Request, in struct{ Keep string }) (any, error) {
		return nil, h.Compact(r.PathValue("id"), in.Keep)
	}))
	api.HandleFunc("PUT /api/terminals/{id}/compact", handle(func(r *http.Request, in struct{ At int }) (any, error) {
		return nil, h.SetCompactAt(r.PathValue("id"), in.At)
	}))
	api.HandleFunc("PUT /api/terminals/{id}/effort", handle(func(r *http.Request, in struct{ Effort string }) (any, error) {
		return nil, h.SetEffort(r.PathValue("id"), in.Effort)
	}))
	api.HandleFunc("POST /api/terminals/{id}/seen", handle(func(r *http.Request, _ struct{}) (any, error) {
		h.MarkSeen(r.PathValue("id"))
		return nil, nil
	}))
	api.HandleFunc("GET /api/terminals/{id}/output", handle(func(r *http.Request, _ struct{}) (any, error) {
		s, err := h.session(r.PathValue("id"))
		if err != nil {
			return nil, err
		}
		return map[string]string{"text": s.Text()}, nil
	}))
	api.HandleFunc("GET /api/terminals/{id}/ws", h.serveTerminal)

	root := http.NewServeMux()
	root.Handle("/api/", requireToken(token, api))
	if h.FeedToken != "" {
		root.Handle("/feed/v1/", requireToken(h.FeedToken, h.feedHandler()))
	}
	root.Handle("/", staticFiles(web))
	return root
}

func requireToken(token string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok {
			// Browsers cannot set headers on a WebSocket, only subprotocols.
			for _, p := range strings.Split(r.Header.Get("Sec-WebSocket-Protocol"), ",") {
				if t, found := strings.CutPrefix(strings.TrimSpace(p), "auth."); found {
					got = t
				}
			}
		}
		if subtle.ConstantTimeCompare([]byte(got), []byte(token)) != 1 {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "wrong or missing token"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func staticFiles(web fs.FS) http.Handler {
	files := http.FileServerFS(web)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hd := w.Header()
		hd.Set("Content-Security-Policy", "default-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; frame-src blob: http://localhost:* http://127.0.0.1:* http://*.localhost:* https:; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
		hd.Set("X-Content-Type-Options", "nosniff")
		hd.Set("Referrer-Policy", "no-referrer")
		hd.Set("Cache-Control", "no-cache")
		files.ServeHTTP(w, r)
	})
}

func handle[In any](f func(*http.Request, In) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var in In
		if r.Method == http.MethodPost || r.Method == http.MethodPatch || r.Method == http.MethodPut {
			if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody)).Decode(&in); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request: " + err.Error()})
				return
			}
		}
		out, err := f(r, in)
		reply(w, out, err)
	}
}

func reply(w http.ResponseWriter, out any, err error) {
	var bad *gitx.SyncError
	where := ""
	if in := (inRepo{}); errors.As(err, &in) {
		where = in.name
	}
	switch {
	case errors.Is(err, errNotFound):
		writeJSON(w, http.StatusNotFound, map[string]string{"error": err.Error()})
	case errors.As(err, &bad):
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "code": bad.Code, "detail": bad.Detail, "repo": where})
	case err != nil:
		writeJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": err.Error(), "repo": where})
	case out == nil:
		writeJSON(w, http.StatusOK, struct{}{})
	default:
		writeJSON(w, http.StatusOK, out)
	}
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(v)
}

// serveFile hands out one file of a workspace. It is always a download: an
// agent wrote it, so it must never run as a page of this origin.
func (h *Hub) serveFile(w http.ResponseWriter, r *http.Request) {
	ws, _, err := h.workspace(r.PathValue("id"))
	if err != nil {
		reply(w, nil, err)
		return
	}
	root, err := os.OpenRoot(ws.Path) // refuses "..", and links that lead outside
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer root.Close()
	path := r.URL.Query().Get("path")
	info, err := root.Stat(path)
	if err == nil && !info.Mode().IsRegular() {
		err = errors.New("not a regular file")
	}
	if err != nil {
		reply(w, nil, err)
		return
	}
	f, err := root.Open(path)
	if err != nil {
		reply(w, nil, err)
		return
	}
	defer f.Close()
	hd := w.Header()
	hd.Set("Content-Type", "application/octet-stream")
	hd.Set("Content-Disposition", "attachment")
	hd.Set("X-Content-Type-Options", "nosniff")
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// accept also rejects WebSocket requests from other origins (library default).
func accept(w http.ResponseWriter, r *http.Request) (*websocket.Conn, error) {
	return websocket.Accept(w, r, &websocket.AcceptOptions{Subprotocols: []string{wsProtocol}})
}

func send(ctx context.Context, c *websocket.Conn, kind websocket.MessageType, p []byte) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.Write(ctx, kind, p)
}

func ping(ctx context.Context, c *websocket.Conn) error {
	ctx, cancel := context.WithTimeout(ctx, writeTimeout)
	defer cancel()
	return c.Ping(ctx)
}

// serveEvents pushes the whole state after every change, at most ten times a second.
func (h *Hub) serveEvents(w http.ResponseWriter, r *http.Request) {
	c, err := accept(w, r)
	if err != nil {
		return
	}
	defer c.CloseNow()
	ctx := c.CloseRead(context.Background())
	h.screens.Add(1)
	defer h.screens.Add(-1)
	ch, unsubscribe := h.subscribe()
	defer unsubscribe()
	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		raw, err := json.Marshal(h.Snapshot())
		if err != nil || send(ctx, c, websocket.MessageText, raw) != nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
		for waiting := true; waiting; {
			select {
			case <-ch:
				waiting = false
			case <-tick.C:
				if ping(ctx, c) != nil {
					return
				}
			case <-ctx.Done():
				return
			}
		}
	}
}

// serveTerminal speaks: text frames carry JSON control messages, binary frames
// carry terminal bytes. The first two frames are the replay header and body.
func (h *Hub) serveTerminal(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	s, err := h.session(id)
	if err != nil {
		reply(w, nil, err)
		return
	}
	c, err := accept(w, r)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(maxBody)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	v := s.Attach()
	defer v.Close()
	head, _ := json.Marshal(map[string]any{"type": "replay", "cols": v.Cols, "rows": v.Rows})
	if send(ctx, c, websocket.MessageText, head) != nil || send(ctx, c, websocket.MessageBinary, v.Replay) != nil {
		return
	}
	go func() {
		defer cancel()
		readTerminal(ctx, c, v)
	}()

	tick := time.NewTicker(pingEvery)
	defer tick.Stop()
	for {
		select {
		case p, open := <-v.Output:
			if !open {
				if s.Info().Exited {
					send(ctx, c, websocket.MessageText, []byte(`{"type":"exit"}`))
				}
				c.Close(websocket.StatusNormalClosure, "")
				return
			}
			if send(ctx, c, websocket.MessageBinary, p) != nil {
				return
			}
		case <-tick.C:
			if ping(ctx, c) != nil {
				return
			}
		case <-ctx.Done():
			return
		}
	}
}

func readTerminal(ctx context.Context, c *websocket.Conn, v *term.Viewer) {
	for {
		kind, p, err := c.Read(ctx)
		if err != nil {
			return
		}
		if kind == websocket.MessageBinary {
			if v.Input(p) != nil {
				return
			}
			continue
		}
		var m struct {
			Type       string
			Cols, Rows uint16
		}
		if json.Unmarshal(p, &m) != nil {
			continue
		}
		switch m.Type {
		case "focus":
			v.Focus()
			v.Resize(m.Cols, m.Rows)
		case "resize":
			v.Resize(m.Cols, m.Rows)
		}
	}
}

// flusher sends everything at once instead of collecting it.
type flusher struct {
	http.ResponseWriter
	rc *http.ResponseController
}

func (f flusher) Write(p []byte) (int, error) {
	n, err := f.ResponseWriter.Write(p)
	if err != nil {
		return n, err
	}
	return n, f.rc.Flush()
}
