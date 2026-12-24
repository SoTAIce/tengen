// Package look shows agents what they have made: it opens a page in a browser
// that is on this computer, without a window, and takes pictures of it.
package look

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/coder/websocket"

	"narwhal/internal/sys"
)

// Shot is one picture of a page.
type Shot struct {
	Name          string // "desktop" or "phone"
	Width, Height int    // of the window
	Page          int    // height of the whole page
	Wide          int    // how far it goes beyond the right edge
	Path          string
}

// Report is what was seen of a page.
type Report struct {
	Title    string
	Shots    []Shot
	Problems []string // errors of its scripts, files that were not found
	Said     []string // what the script of the caller returned, for each picture
}

var windows = []Shot{{Name: "desktop", Width: 1280, Height: 860}, {Name: "phone", Width: 390, Height: 844}}

// maxHeights is how many windows of a long page a picture shows.
const maxHeights = 3

// ErrNoBrowser is returned where there is nothing to open a page with.
var ErrNoBrowser = errors.New("no Edge, Chrome or Chromium was found on this computer, so the page cannot be shown")

// Browser finds a browser that can be driven. NARWHAL_BROWSER names another one.
func Browser() (string, error) {
	if own := os.Getenv("NARWHAL_BROWSER"); own != "" {
		return exec.LookPath(own)
	}
	var paths []string
	switch runtime.GOOS {
	case "windows":
		for _, base := range []string{os.Getenv("ProgramFiles(x86)"), os.Getenv("ProgramFiles"), os.Getenv("LocalAppData")} {
			if base != "" {
				paths = append(paths, filepath.Join(base, "Microsoft", "Edge", "Application", "msedge.exe"), filepath.Join(base, "Google", "Chrome", "Application", "chrome.exe"))
			}
		}
	case "darwin":
		for _, app := range []string{"Google Chrome", "Microsoft Edge", "Chromium"} {
			paths = append(paths, "/Applications/"+app+".app/Contents/MacOS/"+app)
		}
	}
	for _, p := range paths {
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
	}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "microsoft-edge", "microsoft-edge-stable"} {
		if p, err := exec.LookPath(name); err == nil {
			return p, nil
		}
	}
	return "", ErrNoBrowser
}

// libraries are the only addresses in the internet that a page reaches here.
// Nobody is asked before a page is opened, so it must not be a way to send out
// what an agent has read. These serve public files, and nothing arrives there.
var libraries = []string{"cdn.jsdelivr.net", "unpkg.com", "cdnjs.cloudflare.com", "cdn.tailwindcss.com", "fonts.googleapis.com", "fonts.gstatic.com", "code.jquery.com"}

func rules() string {
	r := "MAP * ~NOTFOUND"
	for _, host := range append([]string{"localhost", "127.0.0.1", "[::1]"}, libraries...) {
		r += " , EXCLUDE " + host
	}
	return r
}

// At opens address and puts the pictures into folder. script runs in the page
// before each picture, to press a button or to measure something.
func At(ctx context.Context, address, script, folder string) (*Report, error) {
	program, err := Browser()
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	profile, err := os.MkdirTemp("", "narwhal-look-")
	if err != nil {
		return nil, err
	}
	defer func() { // on Windows its files are in use for a moment longer
		for range 20 {
			if os.RemoveAll(profile) == nil {
				return
			}
			time.Sleep(100 * time.Millisecond)
		}
	}()
	args := []string{"--headless=new", "--remote-debugging-port=0", "--user-data-dir=" + profile, "--no-first-run", "--no-default-browser-check",
		"--disable-extensions", "--disable-sync", "--disable-background-networking", "--mute-audio", "--hide-scrollbars",
		"--host-resolver-rules=" + rules(), "--no-proxy-server", "--force-webrtc-ip-handling-policy=disable_non_proxied_udp", "about:blank"}
	if runtime.GOOS == "linux" && os.Geteuid() == 0 {
		args = append([]string{"--no-sandbox"}, args...)
	}
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.WaitDelay = time.Second
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sys.Bind(cmd.Process)
	defer func() { cmd.Process.Kill(); cmd.Wait() }()

	b, err := connect(ctx, filepath.Join(profile, "DevToolsActivePort"))
	if err != nil {
		return nil, fmt.Errorf("the browser did not start: %w", err)
	}
	defer b.ws.CloseNow()
	r := &Report{}
	for _, s := range windows {
		if err := b.shoot(ctx, address, script, folder, &s, r); err != nil {
			return nil, err
		}
		r.Shots = append(r.Shots, s)
	}
	b.call(ctx, "", "Browser.close", nil, nil)
	return r, nil
}

// browser is a connection to the browser, in the protocol of its developer tools.
type browser struct {
	ws    *websocket.Conn
	id    int
	event func(method string, params json.RawMessage)
}

func connect(ctx context.Context, portFile string) (*browser, error) {
	for {
		raw, _ := os.ReadFile(portFile)
		if port, path, ok := strings.Cut(strings.TrimSpace(string(raw)), "\n"); ok && path != "" {
			ws, _, err := websocket.Dial(ctx, "ws://127.0.0.1:"+strings.TrimSpace(port)+strings.TrimSpace(path), nil)
			if err != nil {
				return nil, err
			}
			ws.SetReadLimit(64 << 20)
			return &browser{ws: ws, event: func(string, json.RawMessage) {}}, nil
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(50 * time.Millisecond):
		}
	}
}

type message struct {
	ID     int             `json:"id"`
	Method string          `json:"method"`
	Params json.RawMessage `json:"params"`
	Result json.RawMessage `json:"result"`
	Error  *struct{ Message string }
}

func (b *browser) read(ctx context.Context) (m message, err error) {
	_, raw, err := b.ws.Read(ctx)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return m, err
	}
	if m.Method != "" {
		b.event(m.Method, m.Params)
	}
	return m, nil
}

func (b *browser) call(ctx context.Context, session, method string, params, result any) error {
	b.id++
	id := b.id
	q := map[string]any{"id": id, "method": method}
	if params != nil {
		q["params"] = params
	}
	if session != "" {
		q["sessionId"] = session
	}
	raw, _ := json.Marshal(q)
	if err := b.ws.Write(ctx, websocket.MessageText, raw); err != nil {
		return err
	}
	for {
		m, err := b.read(ctx)
		if err != nil {
			return err
		}
		if m.ID != id {
			continue
		}
		if m.Error != nil {
			return errors.New(m.Error.Message)
		}
		if result != nil {
			return json.Unmarshal(m.Result, result)
		}
		return nil
	}
}

type arg map[string]any

func (b *browser) shoot(ctx context.Context, address, script, folder string, s *Shot, r *Report) error {
	var target struct{ TargetID string }
	if err := b.call(ctx, "", "Target.createTarget", arg{"url": "about:blank"}, &target); err != nil {
		return err
	}
	defer b.call(ctx, "", "Target.closeTarget", arg{"targetId": target.TargetID}, nil)
	var page struct{ SessionID string }
	if err := b.call(ctx, "", "Target.attachToTarget", arg{"targetId": target.TargetID, "flatten": true}, &page); err != nil {
		return err
	}
	problem := func(format string, a ...any) {
		p := strings.Join(strings.Fields(fmt.Sprintf(format, a...)), " ")
		if t := []rune(p); len(t) > 300 {
			p = string(t[:299]) + "…"
		}
		if !slices.Contains(r.Problems, p) && len(r.Problems) < 12 {
			r.Problems = append(r.Problems, p)
		}
	}
	loaded, urls := false, map[string]string{}
	b.event = func(method string, raw json.RawMessage) {
		var p struct {
			RequestID, ErrorText string
			Canceled             bool
			Request              struct{ URL string }
			Response             struct {
				Status int
				URL    string
			}
			ExceptionDetails struct {
				Text       string
				LineNumber int
				URL        string
				Exception  struct{ Description string }
			}
			Type string
			Args []struct {
				Value       any
				Description string
			}
		}
		json.Unmarshal(raw, &p)
		switch method {
		case "Page.loadEventFired":
			loaded = true
		case "Network.requestWillBeSent":
			urls[p.RequestID] = p.Request.URL
		case "Network.loadingFailed":
			if u := urls[p.RequestID]; !p.Canceled && !strings.HasSuffix(u, "/favicon.ico") {
				problem("did not load: %s (%s)", u, p.ErrorText)
			}
		case "Network.responseReceived":
			if p.Response.Status >= 400 && !strings.HasSuffix(p.Response.URL, "/favicon.ico") {
				problem("did not load: %s (%d)", p.Response.URL, p.Response.Status)
			}
		case "Runtime.exceptionThrown":
			d := p.ExceptionDetails
			text := d.Exception.Description
			if text == "" {
				text = d.Text
			}
			problem("script error: %s (%s, line %d)", text, d.URL, d.LineNumber+1)
		case "Runtime.consoleAPICalled":
			if p.Type == "error" {
				var words []string
				for _, a := range p.Args {
					if a.Value != nil {
						words = append(words, fmt.Sprint(a.Value))
					} else {
						words = append(words, a.Description)
					}
				}
				problem("console: %s", strings.Join(words, " "))
			}
		}
	}
	do := func(method string, params, result any) error {
		return b.call(ctx, page.SessionID, method, params, result)
	}
	phone := s.Name == "phone"
	for _, m := range []string{"Page.enable", "Runtime.enable", "Network.enable"} {
		if err := do(m, nil, nil); err != nil {
			return err
		}
	}
	size := arg{"width": s.Width, "height": s.Height, "deviceScaleFactor": 1, "mobile": phone}
	if err := do("Emulation.setDeviceMetricsOverride", size, nil); err != nil {
		return err
	}
	var gone struct{ ErrorText string }
	if err := do("Page.navigate", arg{"url": address}, &gone); err != nil {
		return err
	}
	if gone.ErrorText != "" {
		return fmt.Errorf("%s cannot be opened: %s", address, gone.ErrorText)
	}
	// Some pages never finish loading. What is there by then is shown.
	for end := time.Now().Add(10 * time.Second); !loaded && time.Now().Before(end); time.Sleep(50 * time.Millisecond) {
		if err := do("Runtime.evaluate", arg{"expression": "1"}, nil); err != nil {
			return err
		}
	}
	if script != "" {
		said, err := run(do, script)
		if err != nil {
			problem("your script: %v", err)
		}
		r.Said = append(r.Said, said)
	}
	var seen struct {
		Result struct {
			Value struct {
				Title        string
				Height, Wide int
			}
		}
	}
	// Fonts and the first drawing by scripts take a moment.
	err := do("Runtime.evaluate", arg{"awaitPromise": true, "returnByValue": true, "expression": `new Promise((ok) => setTimeout(() => {
		const e = document.documentElement;
		ok({ title: document.title, height: Math.max(e.scrollHeight, document.body?.scrollHeight || 0), wide: Math.max(0, e.scrollWidth - ` + fmt.Sprint(s.Width) + `) });
	}, 900))`}, &seen)
	if err != nil {
		return err
	}
	r.Title, s.Page, s.Wide = seen.Result.Value.Title, seen.Result.Value.Height, seen.Result.Value.Wide
	var pic struct{ Data string }
	height := min(max(s.Page, s.Height), maxHeights*s.Height)
	if err := do("Page.captureScreenshot", arg{"format": "jpeg", "quality": 82, "captureBeyondViewport": true,
		"clip": arg{"x": 0, "y": 0, "width": s.Width, "height": height, "scale": 1}}, &pic); err != nil {
		return err
	}
	data, err := base64.StdEncoding.DecodeString(pic.Data)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		return err
	}
	s.Path = filepath.Join(folder, s.Name+".jpg")
	return os.WriteFile(s.Path, data, 0o600)
}

// run evaluates a script of the caller in the page, and returns what it gives.
func run(do func(string, any, any) error, script string) (string, error) {
	var out struct {
		Result struct {
			Value       json.RawMessage
			Description string
		}
		ExceptionDetails *struct {
			Text      string
			Exception struct{ Description string }
		}
	}
	// It may be an expression, or some statements with a return.
	code, _ := json.Marshal(script)
	err := do("Runtime.evaluate", arg{"awaitPromise": true, "returnByValue": true, "userGesture": true, "expression": `(async () => {
		const code = ` + string(code) + `, Fn = (async () => {}).constructor;
		let f;
		try { f = new Fn('return (' + code.trim().replace(/;$/, '') + '\n)'); } catch { f = new Fn(code); }
		const v = await Promise.race([f(), new Promise((_, no) => setTimeout(() => no(new Error('it took longer than 10 seconds')), 10000))]);
		return v === undefined ? '' : typeof v === 'string' ? v : JSON.stringify(v);
	})()`}, &out)
	if err != nil {
		return "", err
	}
	if d := out.ExceptionDetails; d != nil {
		if d.Exception.Description != "" {
			first, _, _ := strings.Cut(d.Exception.Description, "\n")
			return "", errors.New(first)
		}
		return "", errors.New(d.Text)
	}
	var said string
	json.Unmarshal(out.Result.Value, &said)
	if r := []rune(said); len(r) > 2000 {
		said = string(r[:2000]) + "…"
	}
	return said, nil
}
