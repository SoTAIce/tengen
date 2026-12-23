package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"

	"narwhal/internal/agent"
	"narwhal/internal/sys"
)

func cmdInstall(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: narwhal install claude | codex | antigravity")
	}
	_, err := install(args[0], true)
	return err
}

func install(id string, update bool) ([]string, error) {
	home, err := homeDir()
	if err != nil {
		return nil, err
	}
	agents, err := agent.Load(home)
	if err != nil {
		return nil, err
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	return agents.Install(ctx, id, update, os.Stdout)
}

// runAgent runs inside the terminal of an agent that is not installed yet. It
// has the daemon install the agent, shows how that goes and becomes the agent.
func runAgent(args []string) error {
	if len(args) == 0 {
		return errors.New("missing agent")
	}
	sys.EnableEscapes()
	report("working", "Installing "+args[0])
	argv, err := installByDaemon(args[0])
	if err != nil {
		report("error", err.Error())
		return err
	}
	report("clear", "")
	return sys.Become(append(argv, args[1:]...), os.Environ())
}

func installByDaemon(id string) ([]string, error) {
	c, err := connect()
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequest("POST", c.URL+"/api/agents/"+url.PathEscape(id)+"/install", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	resp, err := (&http.Client{Transport: &http.Transport{Proxy: nil}}).Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	in := bufio.NewReader(resp.Body)
	if resp.StatusCode != http.StatusOK {
		return nil, errors.New(resp.Status)
	}
	// The text ends with a zero byte and the reason if it failed.
	for buf := make([]byte, 4096); ; {
		n, err := in.Read(buf)
		text, why, failed := bytes.Cut(buf[:n], []byte{0})
		os.Stdout.Write(text)
		if failed {
			rest, _ := io.ReadAll(in)
			return nil, errors.New(string(append(why, rest...)))
		}
		if err == io.EOF {
			break
		} else if err != nil {
			return nil, err
		}
	}
	home, err := homeDir()
	if err != nil {
		return nil, err
	}
	agents, err := agent.Load(home)
	if err != nil {
		return nil, err
	}
	argv := agents.Program(id)
	if argv == nil {
		return nil, fmt.Errorf("%s was installed but is not found", id)
	}
	return argv, nil
}

// report tells the terminal the state the way agents do (OSC 7501).
func report(state, msg string) {
	if msg != "" {
		if len(msg) > 300 {
			msg = msg[:300]
		}
		clean := []byte{}
		for _, r := range msg {
			if r == '\n' {
				r = ' '
			}
			if r >= 0x20 && r != 0x7f && r != 0xfffd {
				clean = append(clean, string(r)...)
			}
		}
		state += ":msg=" + base64.StdEncoding.EncodeToString(clean)
	}
	fmt.Printf("\x1b]7501;state=%s\x1b\\", state)
}
