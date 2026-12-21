package main

import (
	"bytes"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The terminal's kangaroo is the page's calm one, pixel for pixel.
func TestTheKangarooIsThePagesOwn(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "web", "ui", "art.js"))
	if err != nil {
		t.Fatal(err)
	}
	calm := regexp.MustCompile(`(?s)calm: \[(.*?)\]`).FindSubmatch(b)
	if calm == nil {
		t.Fatal("art.js has no calm pose")
	}
	var rows []string
	for _, m := range regexp.MustCompile(`"([^"]{16})"`).FindAllSubmatch(calm[1], -1) {
		rows = append(rows, string(m[1]))
	}
	if strings.Join(rows, "\n") != strings.Join(kangarooGrid, "\n") {
		t.Fatalf("the grids differ:\n%s\nart.js:\n%s", strings.Join(kangarooGrid, "\n"), strings.Join(rows, "\n"))
	}
}

// It is eight lines of half blocks, each no wider than the grid, that put
// the terminal's colours back at their end.
func TestTheKangarooIsSmall(t *testing.T) {
	art := kangaroo()
	lines := strings.Split(strings.TrimSuffix(art, "\n"), "\n")
	if len(lines) != 8 {
		t.Fatalf("%d lines", len(lines))
	}
	for i, l := range lines {
		plain := regexp.MustCompile("\x1b\\[[0-9;]*m").ReplaceAllString(l, "")
		if n := len([]rune(plain)); n > 18 || plain != strings.TrimRight(plain, " ") {
			t.Errorf("line %d is %d wide: %q", i, n, plain)
		}
		if strings.Contains(l, "\x1b") && !strings.HasSuffix(l, "\x1b[0m") {
			t.Errorf("line %d leaves its colour on: %q", i, l)
		}
	}
}

// It shows only in a terminal that can show it, and never in a pipe or a
// file.
func TestWhereTheKangarooShows(t *testing.T) {
	env := func(kv ...string) func(string) string {
		m := map[string]string{}
		for i := 0; i < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return func(k string) string { return m[k] }
	}
	for _, c := range []struct {
		name, os string
		terminal bool
		env      func(string) string
		want     bool
	}{
		{"a UTF-8 terminal", "darwin", true, env("TERM", "xterm-256color", "LANG", "en_US.UTF-8"), true},
		{"utf8 without the dash", "linux", true, env("TERM", "xterm-256color", "LANG", "C.utf8"), true},
		{"LC_ALL wins over LANG", "linux", true, env("TERM", "xterm-256color", "LC_ALL", "C", "LANG", "en_US.UTF-8"), false},
		{"24-bit colour", "linux", true, env("TERM", "foot", "COLORTERM", "truecolor", "LANG", "en_US.UTF-8"), true},
		{"a pipe", "darwin", false, env("TERM", "xterm-256color", "LANG", "en_US.UTF-8"), false},
		{"NO_COLOR", "darwin", true, env("TERM", "xterm-256color", "LANG", "en_US.UTF-8", "NO_COLOR", "1"), false},
		{"few colours", "linux", true, env("TERM", "linux", "LANG", "en_US.UTF-8"), false},
		{"dumb", "linux", true, env("TERM", "dumb", "LANG", "en_US.UTF-8"), false},
		{"dumb inside a terminal with 24-bit colour", "linux", true, env("TERM", "dumb", "COLORTERM", "truecolor", "LANG", "en_US.UTF-8"), false},
		{"a Linux console that sets COLORTERM", "linux", true, env("TERM", "linux", "COLORTERM", "truecolor", "LANG", "en_US.UTF-8"), false},
		{"no locale", "linux", true, env("TERM", "xterm-256color"), false},
		{"Windows Terminal", "windows", true, env("WT_SESSION", "x"), true},
		{"an older Windows console", "windows", true, env(), false},
	} {
		if got := showsKangaroo(c.os, c.terminal, c.env); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
	var b bytes.Buffer
	greet(&b)
	if b.Len() != 0 {
		t.Errorf("a writer that is no terminal got %q", b.String())
	}
}
