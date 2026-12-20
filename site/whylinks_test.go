package site

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The page's Why? links go to entries of the troubleshooting page. Every
// entry a link names exists there; every reason the page matches an
// Activity line by is still a reason the supervisor gives, and is quoted
// in the section it links to.
func TestThePagesWhyLinksGoToEntriesThatExist(t *testing.T) {
	trouble := readSite(t, "docs/troubleshooting/index.html")
	ui := filepath.Join("..", "internal", "web", "ui")
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join(ui, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	app, index := read("app.js"), read("index.html")
	section := func(id string) string {
		i := strings.Index(trouble, `<h2 id="`+id+`"`)
		if i < 0 {
			return ""
		}
		rest := trouble[i+1:]
		if j := strings.Index(rest, "<h2"); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}

	var entries []string
	for _, m := range regexp.MustCompile(`troubleshooting/#([a-z-]+)`).FindAllStringSubmatch(index, -1) {
		entries = append(entries, m[1])
	}
	for _, m := range regexp.MustCompile(`"([a-z]+(?:-[a-z]+)+)"`).FindAllStringSubmatch(between(app, "function helpFor", "function makeActivityNode"), -1) {
		entries = append(entries, m[1])
	}
	for _, m := range regexp.MustCompile(`"([a-z]+(?:-[a-z]+)+)"`).FindAllStringSubmatch(between(app, "var stateHelp", ".hash = stateHelp"), -1) {
		entries = append(entries, m[1])
	}
	pairs := regexp.MustCompile(`\["([^"]+)", "([a-z-]+)"\]`).FindAllStringSubmatch(app, -1)
	if len(pairs) == 0 {
		t.Fatal("app.js has no reason-to-entry pairs")
	}
	supervise := superviseSource(t)
	for _, p := range pairs {
		entries = append(entries, p[2])
		if !strings.Contains(supervise, `"`+p[1]) {
			t.Errorf("app.js matches the reason %q, which internal/supervise no longer gives", p[1])
		}
		if !strings.Contains(section(p[2]), p[1]) {
			t.Errorf("app.js sends the reason %q to #%s, whose section does not quote it", p[1], p[2])
		}
	}
	for _, e := range entries {
		if section(e) == "" {
			t.Errorf("a Why? link goes to #%s, which the troubleshooting page does not have", e)
		}
	}
}

// superviseSource is the supervisor's code, tests left out.
func superviseSource(t *testing.T) string {
	t.Helper()
	var b strings.Builder
	files, _ := filepath.Glob(filepath.Join("..", "internal", "supervise", "*.go"))
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		b.Write(data)
	}
	return b.String()
}

// between is the text of s from the first a to the first b after it.
func between(s, a, b string) string {
	i := strings.Index(s, a)
	if i < 0 {
		return ""
	}
	s = s[i:]
	if j := strings.Index(s, b); j >= 0 {
		return s[:j]
	}
	return s
}
