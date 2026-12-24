package server

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"runtime"
	"strings"
	"sync"
	"time"
)

// pages serves the files of workspaces as real pages, with their scripts,
// styles and images. Agents wrote them, so each workspace has an address of its
// own, <key>.localhost, from which a page reaches neither Narwhal's page and its
// token nor the files of other workspaces. Nobody can guess the key.
type pages struct {
	mu   sync.Mutex
	port string
	keys map[string]string // by workspace
	ln   net.Listener
}

// Site returns the address at which the files of a workspace are served.
func (h *Hub) Site(workspaceID string) (string, error) {
	if _, _, err := h.workspace(workspaceID); err != nil {
		return "", err
	}
	p := &h.pages
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ln == nil {
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		_, p.port, _ = net.SplitHostPort(ln.Addr().String())
		p.ln, p.keys = ln, map[string]string{}
		go (&http.Server{Handler: http.HandlerFunc(h.servePage), ReadHeaderTimeout: 10 * time.Second}).Serve(ln)
	}
	if p.keys[workspaceID] == "" {
		raw := make([]byte, 16)
		rand.Read(raw)
		p.keys[workspaceID] = hex.EncodeToString(raw)
	}
	return "http://" + p.keys[workspaceID] + ".localhost:" + p.port, nil
}

func (h *Hub) closePages() {
	h.pages.mu.Lock()
	defer h.pages.mu.Unlock()
	if h.pages.ln != nil {
		h.pages.ln.Close()
	}
}

func (h *Hub) servePage(w http.ResponseWriter, r *http.Request) {
	key, ok := strings.CutSuffix(strings.ToLower(r.Host), ".localhost:"+h.pages.port)
	id := ""
	h.pages.mu.Lock()
	for ws, k := range h.pages.keys {
		if ok && k == key {
			id = ws
		}
	}
	h.pages.mu.Unlock()
	ws, _, err := h.workspace(id)
	if err != nil || r.Method != http.MethodGet && r.Method != http.MethodHead {
		http.NotFound(w, r)
		return
	}
	hd := w.Header()
	hd.Set("Cache-Control", "no-store")
	hd.Set("Referrer-Policy", "no-referrer")
	hd.Set("Cross-Origin-Resource-Policy", "same-origin")
	name := strings.TrimPrefix(path.Clean("/"+r.URL.Path), "/")
	if strings.ContainsAny(name, `\:`) && runtime.GOOS == "windows" { // these separate names there as well
		http.NotFound(w, r)
		return
	}
	for _, part := range strings.Split(name, "/") {
		if strings.EqualFold(part, ".git") || strings.HasPrefix(strings.ToLower(part), ".env") {
			http.NotFound(w, r)
			return
		}
	}
	root, err := os.OpenRoot(ws.Path) // refuses "..", and links that lead outside
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer root.Close()
	if name == "" {
		name = "."
	}
	info, err := root.Stat(name)
	if err == nil && info.IsDir() {
		if !strings.HasSuffix(r.URL.Path, "/") {
			http.Redirect(w, r, (&url.URL{Path: "/" + name + "/"}).String(), http.StatusFound)
			return
		}
		name = path.Join(name, "index.html")
		info, err = root.Stat(name)
	}
	if errors.Is(err, fs.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
		http.NotFound(w, r)
		return
	}
	f, err := root.Open(name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	defer f.Close()
	hd.Set("Content-Type", contentType(name))
	http.ServeContent(w, r, "", info.ModTime(), f)
}

// contentType does not ask the system first: Windows may have been told that
// scripts are plain text.
func contentType(name string) string {
	ext := strings.ToLower(path.Ext(name))
	if t := map[string]string{".html": "text/html", ".htm": "text/html", ".js": "text/javascript", ".mjs": "text/javascript", ".css": "text/css", ".json": "application/json", ".map": "application/json",
		".svg": "image/svg+xml", ".txt": "text/plain", ".md": "text/plain", ".csv": "text/plain", ".xml": "text/xml", ".webmanifest": "application/manifest+json"}[ext]; t != "" {
		return t + "; charset=utf-8"
	}
	if t := map[string]string{".wasm": "application/wasm", ".png": "image/png", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp", ".ico": "image/x-icon", ".woff": "font/woff", ".woff2": "font/woff2", ".mp4": "video/mp4", ".mp3": "audio/mpeg", ".pdf": "application/pdf"}[ext]; t != "" {
		return t
	}
	if t := mime.TypeByExtension(ext); t != "" {
		return t
	}
	return "application/octet-stream"
}
