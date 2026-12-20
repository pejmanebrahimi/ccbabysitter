package site

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// The page's Why? links go to entries of the troubleshooting page. Every
// entry they name exists there, and every reason the page matches an
// Activity line by is still a reason the supervisor gives.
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

	var entries []string
	for _, m := range regexp.MustCompile(`troubleshooting/#([a-z-]+)`).FindAllStringSubmatch(index, -1) {
		entries = append(entries, m[1])
	}
	pairs := regexp.MustCompile(`\["([^"]+)", "([a-z-]+)"\]`).FindAllStringSubmatch(app, -1)
	if len(pairs) == 0 {
		t.Fatal("app.js has no reason-to-entry pairs")
	}
	var supervise strings.Builder
	files, _ := filepath.Glob(filepath.Join("..", "internal", "supervise", "*.go"))
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		b, _ := os.ReadFile(f)
		supervise.Write(b)
	}
	for _, p := range pairs {
		entries = append(entries, p[2])
		if !strings.Contains(supervise.String(), `"`+p[1]) {
			t.Errorf("app.js matches the reason %q, which internal/supervise no longer gives", p[1])
		}
	}
	for _, m := range regexp.MustCompile(`"(wont-come-back|stuck|not-responding|brought-back|remote-control-off)"`).FindAllStringSubmatch(app, -1) {
		entries = append(entries, m[1])
	}
	for _, e := range entries {
		if !strings.Contains(trouble, `id="`+e+`"`) {
			t.Errorf("a Why? link goes to #%s, which the troubleshooting page does not have", e)
		}
	}
}
