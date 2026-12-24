package cli

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"tengen/internal/server"
	"tengen/internal/store"
	"tengen/internal/sys"
	"tengen/web"
)

// daemonInfo tells the CLI where the running daemon is.
type daemonInfo struct {
	URL   string `json:"url"`
	Token string `json:"token"`
	Exe   string `json:"exe"`
}

func serve(args []string) error {
	fl := flag.NewFlagSet("serve", flag.ContinueOnError)
	listen := fl.String("listen", "127.0.0.1:7420", "address to listen on")
	if err := fl.Parse(args); err != nil {
		return err
	}
	home, err := sys.Home()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(home, 0o700); err != nil {
		return err
	}
	if moving(home) {
		return errors.New("the data is being moved to another place, wait until that is done")
	}
	lock, err := os.OpenFile(filepath.Join(home, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := sys.Lock(lock, false); errors.Is(err, sys.ErrLocked) {
		return errors.New("already running (use `tengen url` to get its address)")
	} else if err != nil {
		return err
	}
	token, err := loadToken(filepath.Join(home, "token"))
	if err != nil {
		return err
	}
	hub, err := server.NewHub(home)
	if err != nil {
		return err
	}
	if hub.FeedToken, err = loadToken(filepath.Join(home, "feed-token")); err != nil {
		return err
	}
	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	addr := ln.Addr().(*net.TCPAddr)
	host := addr.IP.String()
	if addr.IP.IsUnspecified() {
		host = "127.0.0.1"
	}
	info := daemonInfo{URL: "http://" + net.JoinHostPort(host, fmt.Sprint(addr.Port)), Token: token}
	info.Exe, _ = os.Executable()
	raw, _ := json.Marshal(info)
	infoPath := filepath.Join(home, "daemon.json")
	if err := store.WriteFile(infoPath, raw); err != nil {
		return err
	}
	defer os.Remove(infoPath)
	// For other programs, which must not get the token above: with that one can do
	// anything here.
	feedPath := server.FeedFile(home)
	raw, _ = json.Marshal(map[string]any{"version": 1, "url": info.URL + "/feed/v1", "token": hub.FeedToken})
	if err := store.WriteFile(feedPath, raw); err != nil {
		return err
	}
	defer os.Remove(feedPath)

	fmt.Printf("Tengen is running. Open:\n\n  %s\n\n", info.link())
	if !addr.IP.IsLoopback() {
		fmt.Println("Warning: other machines can reach this port over plain HTTP, and anyone with the")
		fmt.Println("token can run commands as you. Prefer an SSH tunnel, Tailscale or an HTTPS proxy.")
		fmt.Println()
	}
	srv := &http.Server{Handler: hub.Handler(token, web.Files), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err = <-failed:
	case <-hub.Quit():
	case <-ctx.Done():
		stop() // a second Ctrl+C ends the program at once
		fmt.Println("Stopping agents…")
	}
	hub.Close()
	os.Remove(infoPath)
	os.Remove(feedPath)
	srv.Close()
	return err
}

func loadToken(path string) (string, error) {
	raw, err := os.ReadFile(path)
	if err == nil && len(strings.TrimSpace(string(raw))) >= 32 {
		return strings.TrimSpace(string(raw)), nil
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	b := make([]byte, 32)
	rand.Read(b)
	token := hex.EncodeToString(b)
	return token, store.WriteFile(path, []byte(token+"\n"))
}

// link carries the token after "#", which browsers never send to a server.
func (d daemonInfo) link() string { return d.URL + "/#token=" + d.Token }
