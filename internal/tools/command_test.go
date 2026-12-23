package tools

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What npm writes on Windows, for a script and for a program.
const (
	scriptShim = "@ECHO off\r\nGOTO start\r\n:find_dp0\r\nSET dp0=%~dp0\r\nEXIT /b\r\n:start\r\nSETLOCAL\r\nCALL :find_dp0\r\n\r\nIF EXIST \"%dp0%\\node.exe\" (\r\n  SET \"_prog=%dp0%\\node.exe\"\r\n) ELSE (\r\n  SET \"_prog=node\"\r\n)\r\n\r\nendLocal & goto #_undefined_# 2>NUL || title %COMSPEC% & \"%_prog%\"  \"%dp0%\\..\\pkg\\cli.js\" %*\r\n"
	exeShim    = "@ECHO off\r\nCALL :find_dp0\r\n\"%dp0%\\..\\pkg\\bin\\tool.exe\"   %*\r\n"
)

func TestUnwrap(t *testing.T) {
	home := t.TempDir()
	dir := filepath.Join(home, "node_modules", ".bin")
	put := func(path, text string) string {
		os.MkdirAll(filepath.Dir(path), 0o755)
		os.WriteFile(path, []byte(text), 0o755)
		return path
	}
	cli := put(filepath.Join(home, "node_modules", "pkg", "cli.js"), "")
	exe := put(filepath.Join(home, "node_modules", "pkg", "bin", "tool.exe"), "")
	node := put(nodePath(home), "")
	for name, want := range map[string][]string{scriptShim: {node, cli}, exeShim: {exe}, "@echo %*": nil, strings.Replace(exeShim, "tool", "gone", 1): nil} {
		got := unwrap(home, put(filepath.Join(dir, "x.CMD"), name))
		if strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q, want %q", got, want)
		}
	}
	if got := unwrap(home, exe); len(got) != 1 || got[0] != exe {
		t.Errorf("%q", got)
	}
}

func TestInstalledElsewhere(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home)
	if got := Command(home, "agy"); got != nil {
		t.Errorf("%q", got)
	}
	path := filepath.Join(home, ".local", "bin", "agy")
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755)
	if got := Command(home, "agy"); len(got) != 1 || got[0] != path {
		t.Errorf("%q", got)
	}
	if got := Command(home, "../bin/agy"); got != nil {
		t.Errorf("%q", got)
	}
}
