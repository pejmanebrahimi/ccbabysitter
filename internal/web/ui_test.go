package web

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/claude"
	"ccbabysitter.dev/ccbabysitter/internal/supervise"
)

// uiFiles is every file the page is made of, in the embedded filesystem.
var uiFiles = []string{"ui/index.html", "ui/app.css", "ui/app.js", "ui/theme.js", "ui/art.js", "ui/art.css", "ui/favicon.svg"}

func readUI(t *testing.T, name string) string {
	t.Helper()
	b, err := uiFS.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The sentences below are shown to the user word for word. They are
// repeated here so that rewording one of them in the page is a deliberate
// change with a failing test behind it, not an accident.
func TestPageSentencesThatMustNotDrift(t *testing.T) {
	index := readUI(t, "ui/index.html")
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		"Shows every Claude Code session, and keeps the ones you choose alive, awake and reachable.",
		"No Claude Code sessions are running.",
		"Nothing from the last 14 days.",
		"Stops the background copy. The conversation is kept.",
		"A response in progress is lost.",
		"Put the program somewhere it will stay before you switch this on.",
		"Start CC Babysitter at login so this survives a restart",
		`data-act="copy-ssh"`,
		"Copy attach",
		`<span id="awake-text">Computer not kept awake</span>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain, word for word:\n%s", want)
		}
	}
	for _, want := range []string{
		`"Keeps the computer awake. "`,
		`"If "`,
		`" closes, this session continues in the background with Remote Control."`,
		`"If this session stops, it is started again in the background with Remote Control."`,
		`"If the terminal or your SSH connection closes, this session continues in the background with Remote Control."`,
		`"Remote Control is off, so your other devices can't reach it yet: "`,
		`"Computer awake: "`,
		`"Computer not kept awake"`,
		"Not running. Start CC Babysitter to reconnect.",
		`"open in "`,
		"startAtLogin: startAtLogin",
		`"Copy it by hand: "`,
		"w.canUnbabysit",
		"Waiting for apps to restore their sessions first",
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain, word for word:\n%s", want)
		}
	}
}

// A session whose app is the background has no app to close, so its
// babysit dialog makes a promise of its own rather than one about "its
// background copy" closing.
func TestTheBabysitPromiseForABackgroundSession(t *testing.T) {
	app := readUI(t, "ui/app.js")
	if strings.Contains(app, `background: "its background copy"`) {
		t.Error("a background session is not promised anything about its background copy closing")
	}
	if !strings.Contains(app, `s.host === "background"`) {
		t.Error("the babysit dialog must tell a background session apart")
	}
}

// Start at login begins unticked; the person opts in each time rather
// than opting out of something switched on for them.
func TestBabysitLoginCheckboxStartsUnticked(t *testing.T) {
	index := readUI(t, "ui/index.html")
	tag := regexp.MustCompile(`<input type="checkbox" id="babysit-login"[^>]*>`).FindString(index)
	if tag == "" {
		t.Fatal("could not find the babysit-login checkbox in index.html")
	}
	if strings.Contains(tag, "checked") {
		t.Errorf("the babysit-login checkbox must not start checked:\n%s", tag)
	}

	app := readUI(t, "ui/app.js")
	if !strings.Contains(app, `$("#babysit-login").checked = false;`) {
		t.Error("app.js must set #babysit-login unchecked when the dialog opens")
	}
}

// The command offered when the clipboard refuses is something the person
// has to select and copy, so that toast stays until it is dismissed, and
// newer toasts push out the ones that would go anyway before it.
func TestTheCopyByHandToastStaysUntilDismissed(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`toast("Copy it by hand: " + value, true, true)`,
		`function toast(message, bad, stays)`,
		`node.classList.toggle("stays", !!stays)`,
		`if (!stays) {`,
		`list.querySelector(".toast:not(.stays)")`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// The page is one header row, a line of facts, three sections that fold,
// the last folded to start with, and an activity panel that sits beside
// the sessions rather than over them.
func TestPageLayout(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<header class="bar">`, `<p class="info" id="info">`, `id="search"`,
		`<details class="sect" id="sect-babysat" open>`,
		`<details class="sect" id="sect-running" open>`,
		`<details class="sect" id="sect-past">`,
		`<aside class="activity" id="activity"`,
		`id="toggle-activity"`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	if strings.Index(index, `id="activity"`) > strings.Index(index, `class="toasts"`) {
		t.Error("the activity panel belongs inside the layout, beside the sessions")
	}
	for _, gone := range []string{"drawer-activity", "open-activity", "tpl-target"} {
		if strings.Contains(index, gone) {
			t.Errorf("index.html still carries %q", gone)
		}
	}
}

// jsSentences finds the double-quoted strings in a script that read as
// sentences: they start with a capital letter and hold a space.
var jsSentences = regexp.MustCompile(`"([A-Z][^"\n]* [^"\n]*)"`)

// Every line the page says is one line, with no parentheses and no
// semicolons.
func TestPageSentencesAreOneLineWithoutParenthesesOrSemicolons(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, m := range jsSentences.FindAllStringSubmatch(app, -1) {
		if strings.ContainsAny(m[1], "();") {
			t.Errorf("app.js says %q", m[1])
		}
	}
	index := readUI(t, "ui/index.html")
	for _, m := range regexp.MustCompile(`>([^<]+)<`).FindAllStringSubmatch(index, -1) {
		if text := strings.TrimSpace(m[1]); text != "" && strings.ContainsAny(text, "();") {
			t.Errorf("index.html says %q", text)
		}
	}
}

// The program is called CC Babysitter, and that is what it calls itself
// wherever somebody reads it. "Babysit", "babysat" and "babysitting" are
// ordinary words here and stay as they are; the name is the thing that
// must not lose its first two letters.
func TestUICallsTheProgramByItsWholeName(t *testing.T) {
	index := readUI(t, "ui/index.html")
	if !strings.Contains(index, "CC Babysitter") {
		t.Error("index.html never names the program CC Babysitter")
	}
	for _, name := range uiFiles {
		body := readUI(t, name)
		if strings.Contains(body, "while Babysitter") {
			t.Errorf("%s says \"while Babysitter\" where it means \"while CC Babysitter\"", name)
		}
		for _, at := range wordmarks(body) {
			if at < 3 || body[at-3:at] != "CC " {
				t.Errorf("%s: the name at offset %d is missing its CC: %q", name, at, excerpt(body, at))
			}
		}
	}
}

// wordmarks reports every offset at which the name "Babysitter" is used as
// a name, which is to say not as the start of a longer word.
func wordmarks(body string) []int {
	var out []int
	for i := 0; i+len("Babysitter") <= len(body); i++ {
		if !strings.HasPrefix(body[i:], "Babysitter") {
			continue
		}
		rest := body[i+len("Babysitter"):]
		if rest != "" && (rest[0] >= 'a' && rest[0] <= 'z') {
			continue
		}
		out = append(out, i)
	}
	return out
}

func excerpt(body string, at int) string {
	from := at - 24
	if from < 0 {
		from = 0
	}
	to := at + 24
	if to > len(body) {
		to = len(body)
	}
	return body[from:to]
}

// The page is fed by an event stream, never by a timer that asks the API
// again, and it never builds markup out of values that came from the
// machine. Both rules are cheap to break by accident and cheap to check.
func TestAppScriptNeitherPollsNorBuildsMarkupFromData(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, banned := range []string{"setInterval", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write"} {
		if strings.Contains(app, banned) {
			t.Errorf("app.js must not use %s", banned)
		}
	}
	for _, banned := range []string{"http://", "https://", "data:", "blob:"} {
		if strings.Contains(app, banned) {
			t.Errorf("app.js must not contain the literal %q: the page only ever talks to its own origin", banned)
		}
	}
}

// Every source file in this package stays plain ASCII text, so a symbol
// such as a middle dot or an ellipsis is written as an escape or an entity
// and no editor can quietly change what the page says. Control bytes are
// caught as well as high ones: a single stray byte such as a NUL is enough
// to make every text tool treat the whole file as binary and quietly skip
// it, which is how one could hide in here unnoticed.
func TestUIFilesAreASCIIOnly(t *testing.T) {
	for _, name := range uiFiles {
		body := readUI(t, name)
		for i := 0; i < len(body); i++ {
			if !plainTextByte(body[i]) {
				t.Fatalf("%s: byte 0x%02x at offset %d is not plain ASCII text", name, body[i], i)
			}
		}
		// The long dashes, spelled as code points so that this file stays
		// ASCII too. The byte check above already covers them; naming them
		// says which mistake is being guarded against.
		for _, dash := range []rune{0x2014, 0x2013} {
			if strings.ContainsRune(body, dash) {
				t.Errorf("%s contains a dash that is not a hyphen", name)
			}
		}
	}
}

func TestStaticRoutesServeTheEmbeddedPage(t *testing.T) {
	ts, _, _ := newTS(t)
	for _, tc := range []struct{ path, contentType string }{
		{"/", "text/html"},
		{"/app.css", "text/css"},
		{"/app.js", "text/javascript"},
		{"/theme.js", "text/javascript"},
		{"/art.js", "text/javascript"},
		{"/art.css", "text/css"},
		{"/favicon.svg", "image/svg+xml"},
	} {
		r, err := keyed.Get(ts.URL + tc.path)
		if err != nil {
			t.Fatal(err)
		}
		if r.StatusCode != 200 {
			t.Errorf("GET %s: status %d", tc.path, r.StatusCode)
		}
		if ct := r.Header.Get("Content-Type"); !strings.HasPrefix(ct, tc.contentType) {
			t.Errorf("GET %s: Content-Type %q, want %s", tc.path, ct, tc.contentType)
		}
		r.Body.Close()
	}
}

func TestUnknownPathIsNotFound(t *testing.T) {
	ts, _, _ := newTS(t)
	r, err := keyed.Get(ts.URL + "/nope")
	if err != nil {
		t.Fatal(err)
	}
	defer r.Body.Close()
	if r.StatusCode != 404 {
		t.Fatalf("GET /nope: status %d, want 404", r.StatusCode)
	}
}

// The four Remote Control sentences exist twice: the engine says them for
// a babysat session, and the page says them for a session that is not
// babysat and so has no watch to carry one. They must be word for word the
// same, which is what this compares.
func TestPageRepeatsTheEngineRemoteControlSentences(t *testing.T) {
	app := readUI(t, "ui/app.js")
	body := between(t, app, "function rcHintFor(host, short) {", "\n  }")

	short := "a1b2c3d4"
	cases := []struct {
		host  claude.Host
		token string
	}{
		{claude.HostTerminal, `host === "terminal"`},
		{claude.HostDesktop, `host === "desktop"`},
		{claude.HostVSCode, `host === "vscode"`},
		{claude.HostBackground, `host === "background"`},
	}
	for _, c := range cases {
		want := supervise.RCHint(c.host, short)
		line := lineContaining(t, body, c.token)
		got := jsSentence(t, line, short)
		if got != want {
			t.Errorf("host %s:\n  page:   %q\n  engine: %q", c.host, got, want)
		}
	}
}

// between returns the text of s between the first occurrence of from and
// the first occurrence of to after it.
func between(t *testing.T, s, from, to string) string {
	t.Helper()
	i := strings.Index(s, from)
	if i < 0 {
		t.Fatalf("app.js no longer contains %q", from)
	}
	rest := s[i+len(from):]
	j := strings.Index(rest, to)
	if j < 0 {
		t.Fatalf("app.js no longer contains %q after %q", to, from)
	}
	return rest[:j]
}

func lineContaining(t *testing.T, body, token string) string {
	t.Helper()
	for _, line := range strings.Split(body, "\n") {
		if strings.Contains(line, token) {
			return line
		}
	}
	t.Fatalf("no line of rcHintFor mentions %q:\n%s", token, body)
	return ""
}

// jsSentence reads the sentence out of one return statement: the pieces of
// the expression joined in the order they are written, with the one call
// the page makes replaced by what it would produce.
func jsSentence(t *testing.T, line, short string) string {
	t.Helper()
	i := strings.Index(line, "return ")
	if i < 0 {
		t.Fatalf("no return statement in %q", line)
	}
	expr := strings.TrimSpace(line[i+len("return "):])
	expr = strings.TrimSuffix(strings.TrimSpace(strings.TrimSuffix(expr, "}")), ";")

	var out strings.Builder
	for _, piece := range strings.Split(expr, "+") {
		piece = strings.TrimSpace(piece)
		switch {
		case piece == "attachCommand(short)":
			out.WriteString("claude attach " + short)
		case strings.HasPrefix(piece, `"`) && strings.HasSuffix(piece, `"`):
			out.WriteString(strings.Trim(piece, `"`))
		default:
			t.Fatalf("unexpected piece %q in %q", piece, line)
		}
	}
	return out.String()
}

// Moving a session between apps is gone from the program, so nothing on the
// page may still offer it or post to the routes that did it.
func TestNoMoveControlRemains(t *testing.T) {
	index := readUI(t, "ui/index.html")
	app := readUI(t, "ui/app.js")
	for _, gone := range []string{"dlg-move", "tpl-target", `data-act="move"`, `data-act="return"`, `data-act="move-bg"`, "explainer", "babysit-bg", "unbabysit-back"} {
		if strings.Contains(index, gone) {
			t.Errorf("index.html still carries %q", gone)
		}
	}
	for _, gone := range []string{"/move", "moveBack", "explainer", "availableTargets", "canReturn", "movedByUser", "canMoveToBackgroundWithRc"} {
		if strings.Contains(app, gone) {
			t.Errorf("app.js still uses %q", gone)
		}
	}
}

// The tunnel banner is gone from the page: the command to reach it from
// another computer is now printed to the console instead, so nothing here
// may still show it, hold it or wire up a copy button for it.
func TestNoTunnelBannerRemains(t *testing.T) {
	for _, name := range []string{"ui/index.html", "ui/app.js", "ui/app.css"} {
		body := strings.ToLower(readUI(t, name))
		if strings.Contains(body, "tunnel") {
			t.Errorf("%s still carries a tunnel reference", name)
		}
	}
}

// The keep-awake rule is not a choice any more, so no control for it may be
// left anywhere on the page: a control that cannot change anything is worse
// than no control at all.
func TestNoKeepAwakeControlRemains(t *testing.T) {
	index := readUI(t, "ui/index.html")
	app := readUI(t, "ui/app.js")
	for _, gone := range []string{
		"awake-seg", "set-awake-seg", "While babysitting",
		`data-mode="always"`, `data-mode="babysitting"`, `data-mode="off"`,
	} {
		if strings.Contains(index, gone) {
			t.Errorf("index.html still carries the keep-awake control: %q", gone)
		}
	}
	for _, gone := range []string{"awake-seg", "set-awake-seg", "keepAwakeMode", "While babysitting", `"always"`} {
		if strings.Contains(app, gone) {
			t.Errorf("app.js still drives the keep-awake control: %q", gone)
		}
	}
}

// artRow matches one row of a pixel grid in art.js: a quoted string on a
// line of its own. Nothing else in the script is written that way.
var artRow = regexp.MustCompile(`(?m)^\s*"([^"]*)",?\s*$`)

// Every picture is a 16 by 16 grid: four poses, the baby in the air and
// five icons. A row of the wrong length would shift every pixel after it.
func TestArtIsDrawnOnSixteenBySixteenGrids(t *testing.T) {
	art := readUI(t, "ui/art.js")
	rows := artRow.FindAllStringSubmatch(art, -1)
	if len(rows) != 10*16 {
		t.Fatalf("want 160 grid rows for ten pictures, found %d", len(rows))
	}
	for _, r := range rows {
		if len(r[1]) != 16 {
			t.Errorf("a grid row is %d pixels wide, want 16: %q", len(r[1]), r[1])
		}
	}
	for _, marker := range []string{"calm: [", "alert: [", "worried: [", "asleep: [", "var HOP = [", "desktop: [", "terminal: [", "vscode: [", "background: [", "other: ["} {
		artGrid(t, art, marker)
	}
}

// artGrid returns the 16 rows of the picture that starts at marker.
func artGrid(t *testing.T, art, marker string) []string {
	t.Helper()
	i := strings.Index(art, marker)
	if i < 0 {
		t.Fatalf("art.js has no picture at %q", marker)
	}
	var grid []string
	for _, m := range artRow.FindAllStringSubmatch(art[i:], 16) {
		grid = append(grid, m[1])
	}
	if len(grid) != 16 {
		t.Fatalf("the picture at %q has %d rows, want 16", marker, len(grid))
	}
	return grid
}

// The baby stands beside the kangaroo only while she is calm, drawn in
// capitals so the hop can hide her, and the hop draws nothing but the same
// baby two rows higher. The other poses carry no baby beside her.
func TestTheBabyStandsBesideTheKangarooOnlyWhenCalm(t *testing.T) {
	art := readUI(t, "ui/art.js")
	calm := artGrid(t, art, "calm: [")
	joined := strings.Join(calm, "")
	for _, ch := range "HSC" {
		if !strings.ContainsRune(joined, ch) {
			t.Errorf("the calm pose has no %q: the baby must stand beside the kangaroo", ch)
		}
	}
	for _, pose := range []string{"alert: [", "worried: [", "asleep: ["} {
		for _, row := range artGrid(t, art, pose) {
			if strings.ToLower(row) != row {
				t.Errorf("%s has a baby beside the kangaroo: %q", strings.TrimSuffix(pose, ": ["), row)
			}
		}
	}
	for y, row := range artGrid(t, art, "var HOP = [") {
		if strings.Trim(row, ".hsc") != "" {
			t.Errorf("the hop draws something that is not the baby: %q", row)
		}
		standing := strings.Repeat(".", 16)
		if y+2 < 16 {
			standing = strings.Map(func(r rune) rune {
				if r >= 'A' && r <= 'Z' {
					return r - 'A' + 'a'
				}
				return '.'
			}, calm[y+2])
		}
		if row != standing {
			t.Errorf("hop row %d is %q, want the standing baby two rows up: %q", y, row, standing)
		}
	}
	css := readUI(t, "ui/art.css")
	for _, want := range []string{".m-o ", ".m-b ", ".m-l ", ".m-d ", ".m-p ", ".m-h ", ".m-s ", ".m-c ", ".m-z ", `.mascot.hopping[data-pose="calm"]`} {
		if !strings.Contains(css, want) {
			t.Errorf("art.css has no %s", want)
		}
	}
	for _, gone := range []string{".m-w ", ".m-j ", ".m-e ", ".m-k ", "--px-joey", "--px-wing", "--px-face", "--px-eye", "--px-beak"} {
		if strings.Contains(css, gone) {
			t.Errorf("art.css still carries %s", gone)
		}
	}
	app := readUI(t, "ui/app.js")
	if !strings.Contains(app, "window.ccbArt.hop(") {
		t.Error("app.js must play the hop when a watch starts")
	}
}

// The favicon is the alert pose, one rectangle for each run of one colour
// in a row, with the colours written out because a favicon cannot read the
// page's stylesheet.
func TestTheFaviconIsTheAlertPose(t *testing.T) {
	colours := map[byte]string{
		'o': "#3a2213", 'b': "#c8834a", 'l': "#f1d3a6", 'd': "#9a5a2c",
		'p': "#20140c", 'h': "#5a3a26", 's': "#f2c9a2",
	}
	var want []string
	for y, row := range artGrid(t, readUI(t, "ui/art.js"), "alert: [") {
		for x := 0; x < len(row); {
			ch := row[x]
			start := x
			for x < len(row) && row[x] == ch {
				x++
			}
			if ch == '.' {
				continue
			}
			fill, ok := colours[ch]
			if !ok {
				t.Fatalf("the alert pose uses %q, which has no favicon colour", ch)
			}
			want = append(want, fmt.Sprintf(`<rect x="%d" y="%d" width="%d" height="1" fill="%s"/>`, start, y, x-start, fill))
		}
	}
	icon := readUI(t, "ui/favicon.svg")
	var got []string
	for _, line := range strings.Split(icon, "\n") {
		if line = strings.TrimSpace(line); strings.HasPrefix(line, "<rect ") {
			got = append(got, line)
		}
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("favicon.svg is not the alert pose, want these %d rects:\n%s", len(want), strings.Join(want, "\n"))
	}
	if !strings.Contains(icon, `shape-rendering="crispEdges"`) {
		t.Error("the favicon must keep its pixels crisp")
	}
	css := readUI(t, "ui/art.css")
	for _, token := range []string{"--px-ink: #3a2213", "--px-body: #c8834a", "--px-light: #f1d3a6", "--px-dark: #9a5a2c", "--px-pupil: #20140c", "--px-hair: #5a3a26", "--px-skin: #f2c9a2", "--px-onesie: #9cc4e4"} {
		if !strings.Contains(css, token) {
			t.Errorf("art.css does not define %s", token)
		}
	}
}

// The kangaroo and the icons are this program's own drawings, and they
// carry no other product's name either.
func TestArtIsOurOwn(t *testing.T) {
	for _, name := range []string{"ui/art.js", "ui/art.css", "ui/favicon.svg"} {
		body := strings.ToLower(readUI(t, name))
		for _, mark := range []string{"claude", "anthropic", "clawd", "vscode-icons", "microsoft"} {
			if strings.Contains(body, mark) {
				t.Errorf("%s mentions %q", name, mark)
			}
		}
	}
}

// The art script follows the page's rules: no timers that poll, no markup
// built from strings, and nothing fetched. The one address it holds is the
// SVG namespace, which every SVG element has to be created in.
func TestArtScriptFollowsThePageRules(t *testing.T) {
	art := readUI(t, "ui/art.js")
	for _, banned := range []string{"setInterval", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", "fetch(", "https://", "data:", "blob:"} {
		if strings.Contains(art, banned) {
			t.Errorf("art.js must not use %s", banned)
		}
	}
	if n := strings.Count(art, "http://"); n != 1 || !strings.Contains(art, `"http://www.w3.org/2000/svg"`) {
		t.Errorf("art.js may name the SVG namespace and no other address, found %d addresses", n)
	}
	css := readUI(t, "ui/art.css")
	if !strings.Contains(css, "prefers-reduced-motion") || !strings.Contains(css, "animation: none") {
		t.Error("the hop must stop for anyone who asked for less motion")
	}
	icon := readUI(t, "ui/favicon.svg")
	if !strings.Contains(icon, `viewBox="0 0 16 16"`) || strings.Contains(icon, "<script") || strings.Contains(icon, "style") {
		t.Error("the favicon is a plain 16 by 16 drawing with no script and no style")
	}
	index := readUI(t, "ui/index.html")
	for _, want := range []string{`href="/favicon.svg"`, `href="/art.css"`, `src="/art.js"`} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not load %s", want)
		}
	}
	if strings.Index(index, `src="/art.js"`) > strings.Index(index, `src="/app.js"`) {
		t.Error("art.js must load before app.js, which uses it")
	}
}

// plainTextByte reports whether a byte belongs in a plain ASCII text file:
// a printable character, or one of the three whitespace bytes that make up
// lines and indentation.
func plainTextByte(b byte) bool {
	switch b {
	case '\t', '\n', '\r':
		return true
	}
	return b >= 0x20 && b <= 0x7e
}

// Cost estimates and the price table are gone: nothing on the page may
// still show, ask for or style a price or a cost.
func TestThePageHasNoPriceOrCost(t *testing.T) {
	for _, name := range uiFiles {
		body := strings.ToLower(readUI(t, name))
		for _, gone := range []string{"price", "cost", "usd"} {
			if strings.Contains(body, gone) {
				t.Errorf("%s still carries %q", name, gone)
			}
		}
	}
}

// A card shows the model, the tokens a session has read and written and
// the ones its cache has handled, each count written short by the one
// formatter, with the cache split into reads and writes on its title.
func TestCardsShowTheModelAndTokenCounts(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<div class="stat"><dt>Tokens in</dt><dd data-f="tokensIn"></dd></div>`,
		`<div class="stat"><dt>Tokens out</dt><dd data-f="tokensOut"></dd></div>`,
		`<div class="stat"><dt>Cache</dt><dd data-f="cache"></dd></div>`,
		`<div class="stat"><dt>Model</dt><dd data-f="model"></dd></div>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	if strings.Contains(index, `data-f="tokens"`) {
		t.Error("the one Tokens stat is split into in, out and cache")
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`setText(f(node, "tokensIn"), fmtTokens(stats.inputTokens));`,
		`setText(f(node, "tokensOut"), fmtTokens(stats.outputTokens));`,
		`setText(f(node, "cache"), fmtTokens((stats.cacheReadTokens || 0) + (stats.cacheWriteTokens || 0)));`,
		`setTitle(f(node, "cache"), "read " + fmtTokens(stats.cacheReadTokens) + DOT + "write " + fmtTokens(stats.cacheWriteTokens));`,
		`setText(f(node, "model"), stats.model || "");`,
		`show(f(node, "model").parentNode, !!stats.model);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// Token counts are written short: as they are under a thousand, then in
// thousands, millions or billions with one decimal below ten of the unit
// and none above. The formatter is run as the page runs it, when node is there to
// run it.
func TestTokenCountsAreWrittenShort(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := "function fmtTokens(n) {" + between(t, readUI(t, "ui/app.js"), "function fmtTokens(n) {", "\n  }") + "\n}"
	cases := []struct {
		in   string
		want string
	}{
		{"undefined", "0"}, {"0", "0"}, {"7", "7"}, {"999", "999"},
		{"1000", "1.0k"}, {"1234", "1.2k"}, {"9949", "9.9k"}, {"9950", "10k"},
		{"34000", "34k"}, {"34567", "35k"}, {"999499", "999k"}, {"999500", "1.0M"},
		{"1234567", "1.2M"}, {"12345678", "12M"}, {"987654321", "988M"},
		{"999999999", "1.0B"}, {"1e9", "1.0B"}, {"12345678901", "12B"}, {"1.5e12", "1500B"},
	}
	var script strings.Builder
	script.WriteString(fn + "\n")
	for _, c := range cases {
		script.WriteString("console.log(fmtTokens(" + c.in + "));\n")
	}
	out, err := exec.Command(node, "-e", script.String()).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases) {
		t.Fatalf("want %d lines from node, got %q", len(cases), out)
	}
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("fmtTokens(%s) = %q, want %q", c.in, got[i], c.want)
		}
	}
}

// An In background card says what happened while the person was away, and
// that Claude Desktop shows its session as crashed meanwhile. Its way on is
// one split button: its main way, back to Desktop or VS Code or attaching
// for a session from a terminal, and a menu with the others. Its old state
// lines are not shown on it, nor its Attach row unless copying the attach
// command is its main way.
func TestTheBackgroundCard(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<div class="rescue" data-el="rescue" hidden>`,
		`<p class="head">Kept alive while you were away</p>`,
		`<p class="sub crash" data-f="crashnote" hidden></p>`,
		`<div class="journey">`,
		`<span class="arrow"></span>`,
		`<div class="wayon" data-el="way" hidden>`,
		`<button class="b primary" data-el="main" data-act="back"></button>`,
		`<button class="b primary icon" data-act="ways" aria-haspopup="menu" aria-expanded="false" aria-label="More ways to use this session"><span class="caret"></span></button>`,
		`<div class="ways" role="menu" aria-label="More ways to use this session" data-el="ways" hidden>`,
		`<a class="way" role="menuitem" tabindex="-1" data-el="remote" target="_blank" rel="noopener noreferrer" hidden>Open on claude.ai<span class="ext"></span><small>Keeps it running in the background</small></a>`,
		`<button class="way" role="menuitem" tabindex="-1" data-act="open-terminal" data-el="terminal" hidden><span data-f="terminal">Open in Terminal</span><small>Keeps it running in the background</small></button>`,
		`<button class="way" role="menuitem" tabindex="-1" data-act="copy-attach" data-el="copyattach" hidden>Copy attach command<small class="mono" data-f="attachcmd"></small></button>`,
		`<button class="way" role="menuitem" tabindex="-1" data-act="back" data-el="endcopy" hidden>End background copy<small>Also ends babysitting. Gives you a command to resume it</small></button>`,
		`<button class="way" role="menuitem" tabindex="-1" data-act="back-terminal" data-el="backterminal" hidden><span data-f="backterminal">Back to Terminal</span><small>Ends the background copy, stays babysat</small></button>`,
		`<div class="attach" data-el="resumebox" hidden>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`" kept running and stayed reachable from your other devices."`,
		`" kept running in the background."`,
		`desktop: "The desktop app", vscode: "VS Code", terminal: "The terminal"`,
		`'Desktop shows it as "Claude Code crashed" until you press Back to Desktop, then Try again there.'`,
		`setText(f(node, "terminal"), view.terminalLabel || "");`,
		`setText(f(node, "attachcmd"), w.attachCmd || "");`,
		`"/open-terminal"`,
		`show(el(node, "resumebox"), w.state === "handedback" && w.handedBackTo === "terminal" && !!w.resumeCmd);`,
		`"Babysat again once it runs there. Until then it is not brought back."`,
		`node.classList.toggle("rescued", rescued)`,
		`show(el(node, "attachbox"), !!w.attachCmd && !rescued)`,
		// Remote Control that did not come up, after a restart or when none
		// could be tried, is said on the In background card too.
		`w.rcGaveUp ? w.rcHint : ""`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	for _, gone := range []string{"Continuing in the background. Reach it with Remote Control.", "To use it in an app again, stop the background copy first.",
		"The last two keep it running as it is.", "It keeps running as it is.", "actshint"} {
		if strings.Contains(app, gone) || strings.Contains(index, gone) {
			t.Errorf("the page still has %q", gone)
		}
	}
	css := readUI(t, "ui/app.css")
	// The stack of an In background card's ways never wraps, so its one line
	// is as wide as the column and the split button fills it from the first
	// layout on, rather than shrinking to its label until the line is
	// stretched.
	if stack := regexp.MustCompile(`\.acts\.stack \{[^}]*\}`).FindString(css); !strings.Contains(stack, "flex-wrap: nowrap") {
		t.Errorf("the In background card's stack may wrap: %q", stack)
	}
	for _, rule := range regexp.MustCompile(`[^{}]*\.acts[^{}]*\{[^}]*flex-wrap: wrap[^}]*\}`).FindAllString(css, -1) {
		if strings.TrimSpace(rule[:strings.Index(rule, "{")]) != ".acts" {
			t.Errorf("a rule other than .acts lets the actions wrap, and may undo the stack's nowrap: %q", strings.TrimSpace(rule))
		}
	}
	for _, want := range []string{".rescue {", ".journey .arrow {", ".acts.stack {", ".wayon {", ".ways {", ".ways .way {", ".caret {", ".split.alone .b:first-child {", ".b .ext {",
		"z-index: 36;", ".split .b { min-height: 44px; }", ".split .b.icon { min-width: 44px; }"} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css does not style %s", want)
		}
	}
}

// The menu of other ways on is a real menu: the arrow button opens it with
// a click, Enter, Space or the down arrow, which focus its first item, or
// the up arrow, which focuses its last; inside it the arrows, Home and End
// move between the items shown, round the ends, Escape closes it and gives
// focus back to its button, and Tab, a choice or a click elsewhere closes
// it. The step from one item to the next is run as the page runs it, when
// node is there to run it.
func TestTheWaysMenu(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`if (act === "ways") { toggleWays(button); return; }`,
		`button.setAttribute("aria-expanded", "true");`,
		`button.setAttribute("aria-expanded", "false");`,
		`if (button && (event.key === "ArrowDown" || event.key === "ArrowUp")) {`,
		`openWays(button, event.key === "ArrowUp");`,
		`event.stopPropagation();
      closeWays(true);`,
		`return $$('[role="menuitem"]', menu).filter(function (item) { return !item.hidden; });`,
		`document.addEventListener("click", closeWaysOnClick);`,
		`if (state.openWays && button.closest(".ways")) { closeWays(true); }`,
		`if (button.dataset.act === "ways") { return; }`,
		`if (state.openWays) { event.preventDefault(); closeWays(true); return; }`,
		`$("#watches").addEventListener("focusout", onWaysFocusOut);`,
		`if (state.openWays && !document.contains(state.openWays)) { state.openWays = null; }`,
		`menu.id = "ways-" + w.sessionId;`,
		`arrow.setAttribute("aria-controls", menu.id);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := "function menuStep(key, index, count) {" + between(t, app, "function menuStep(key, index, count) {", "\n  }") + "\n}"
	cases := []struct {
		key          string
		index, count int
		want         int
	}{
		{"ArrowDown", 0, 3, 1}, {"ArrowDown", 2, 3, 0}, {"ArrowUp", 0, 3, 2}, {"ArrowUp", 2, 3, 1},
		{"Home", 2, 3, 0}, {"End", 0, 3, 2}, {"Escape", 1, 3, -1}, {"Tab", 1, 3, -1},
		{"a", 1, 3, 1}, {"ArrowDown", 0, 1, 0},
	}
	var script strings.Builder
	script.WriteString(fn + "\n")
	for _, c := range cases {
		fmt.Fprintf(&script, "console.log(menuStep(%q, %d, %d));\n", c.key, c.index, c.count)
	}
	out, err := exec.Command(node, "-e", script.String()).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases) {
		t.Fatalf("want %d lines from node, got %q", len(cases), out)
	}
	for i, c := range cases {
		if got[i] != strconv.Itoa(c.want) {
			t.Errorf("menuStep(%q, %d, %d) = %s, want %d", c.key, c.index, c.count, got[i], c.want)
		}
	}
}

// An In background card says why the session went to the background with
// the reason its rescue gave in Activity, after the time it happened and
// without the versions, and has nothing to say without one. The function
// is run as the page runs it, when node is there to run it.
func TestTheBackgroundCardSaysWhyItWentDown(t *testing.T) {
	app := readUI(t, "ui/app.js")
	if want := `wentDown(w.backgroundCause, when) ||`; !strings.Contains(app, want) {
		t.Errorf("app.js does not contain %s", want)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := "function wentDown(cause, when) {" + between(t, app, "function wentDown(cause, when) {", "\n  }") + "\n}"
	cases := []struct {
		cause, when, want string
	}{
		{"Claude Desktop restarted for an update from 2.7032.0 to 2.7033.0", "at 22:11", "At 22:11, Claude Desktop restarted for an update"},
		{"Claude Desktop closed and updated from 2.1.0 to 2.2.0", "Oct 3 at 09:15", "Oct 3 at 09:15, Claude Desktop closed and updated"},
		{"the computer restarted", "yesterday at 07:02", "Yesterday at 07:02, the computer restarted"},
		{"its terminal or SSH connection closed, or the session was quit", "", "Its terminal or SSH connection closed, or the session was quit"},
		{"", "at 22:11", ""},
	}
	var script strings.Builder
	script.WriteString(fn + "\n")
	for _, c := range cases {
		fmt.Fprintf(&script, "console.log(JSON.stringify(wentDown(%q, %q)));\n", c.cause, c.when)
	}
	script.WriteString("console.log(JSON.stringify(wentDown(undefined, \"\")));\n")
	out, err := exec.Command(node, "-e", script.String()).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases)+1 {
		t.Fatalf("want %d lines from node, got %q", len(cases)+1, out)
	}
	for i, c := range cases {
		if want := strconv.Quote(c.want); got[i] != want {
			t.Errorf("wentDown(%q, %q) = %s, want %s", c.cause, c.when, got[i], want)
		}
	}
	if got[len(cases)] != `""` {
		t.Errorf("wentDown(undefined) = %s", got[len(cases)])
	}
}

// The ways menu run as the page runs it, on stand-ins for the page's
// nodes: opening puts focus on the first or the last item; the keys move it
// and never scroll the page, even where focus has nowhere to go; Escape
// closes the menu and gives focus back to its arrow, and so does a choice,
// while a click elsewhere only closes it. Tab moves focus on as it always
// does, and the menu closes once focus has left it.
func TestTheWaysMenuMovesFocus(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	app := readUI(t, "ui/app.js")
	var fns strings.Builder
	fns.WriteString("var MENU_MOVES = " + between(t, app, "var MENU_MOVES = ", ";\n") + ";\n")
	for _, name := range []string{"menuStep(key, index, count)", "menuItems(menu)", "openWays(button, last)", "closeWays(refocus)",
		"closeWaysOnClick(event)", "onWaysKey(event)", "onWaysFocusOut(event)"} {
		head := "function " + name + " {"
		fns.WriteString(head + between(t, app, head, "\n  }") + "\n}\n")
	}
	script := `
var focused = null;
function node(sels, parent, hidden) {
  var n = {sels: sels, parent: parent || null, hidden: !!hidden, kids: [], attrs: {}, disabled: false};
  if (parent) { parent.kids.push(n); }
  n.setAttribute = function (k, v) { n.attrs[k] = v; };
  n.focus = function () { if (!n.disabled) { focused = n; } };
  n.contains = function (o) { for (; o; o = o.parent) { if (o === n) { return true; } } return false; };
  n.closest = function (sel) { for (var o = n; o; o = o.parent) { if (o.sels.indexOf(sel) >= 0) { return o; } } return null; };
  n.querySelectorAll = function (sel) {
    var out = [];
    (function walk(x) { x.kids.forEach(function (k) { if (k.sels.indexOf(sel) >= 0) { out.push(k); } walk(k); }); })(n);
    return out;
  };
  n.querySelector = function (sel) { return n.querySelectorAll(sel)[0] || null; };
  return n;
}
function $$(sel, root) { return root.querySelectorAll(sel); }
function el(root, name) { return root.querySelector('[data-el="' + name + '"]'); }
function show(n, on) { n.hidden = !on; }
var document = {contains: function () { return true; }};
var state = {openWays: null};
var card = node([".card"]);
var wayon = node([".wayon"], card);
var arrow = node(['[data-act="ways"]'], wayon);
var menu = node(['[data-el="ways"]', '[role="menu"]', ".ways"], wayon, true);
var items = [0, 1, 2].map(function () { return node(['[role="menuitem"]'], menu); });
var elsewhere = node([], card);
function key(k, target) {
  var e = {key: k, target: target, prevented: false, stopped: false};
  e.preventDefault = function () { e.prevented = true; };
  e.stopPropagation = function () { e.stopped = true; };
  onWaysKey(e);
  return e;
}
function at() { return focused === arrow ? "arrow" : "item" + items.indexOf(focused); }
var out = [];
openWays(arrow, false);
out.push(at() + " " + arrow.attrs["aria-expanded"] + " " + menu.hidden);
var e = key("End", focused); out.push(at() + " " + e.prevented);
e = key("ArrowDown", focused); out.push(at() + " " + e.prevented);
e = key("Home", focused); out.push(at() + " " + e.prevented);
e = key("Escape", focused); out.push(at() + " " + e.prevented + " " + e.stopped + " " + arrow.attrs["aria-expanded"] + " " + menu.hidden + " " + state.openWays);
e = key("ArrowUp", arrow); out.push(at() + " " + e.prevented + " " + menu.hidden);
closeWaysOnClick({target: elsewhere}); out.push(at() + " " + menu.hidden);
openWays(arrow, false);
closeWaysOnClick({target: items[1]}); out.push(at() + " " + menu.hidden);
items[1].hidden = items[2].hidden = true;
openWays(arrow, false);
e = key("ArrowDown", focused); out.push(at() + " " + e.prevented);
e = key("Tab", focused); out.push(menu.hidden + " " + e.prevented);
onWaysFocusOut({target: items[0], relatedTarget: arrow}); out.push(menu.hidden);
onWaysFocusOut({target: items[0], relatedTarget: elsewhere}); out.push(menu.hidden + " " + at());
console.log(out.join("\n"));
`
	got := runNode(t, fns.String()+script)
	want := []string{
		"item0 true false",
		"item2 true",
		"item0 true",
		"item0 true",
		"arrow true true false true null",
		"item2 true false",
		"item2 true",
		"arrow true",
		"item0 true",
		"false false",
		"false",
		"true item0",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The header's keep-awake pill and the Babysit dialog say that a closed lid
// still sleeps the computer only where closing it would, as status does: a
// computer with no lid, a Mac on an external display, or a laptop set to do
// nothing when its lid closes, is simply kept awake.
func TestTheLidIsMentionedOnlyWhereItSleeps(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`on && env.lidSleeps ? "The computer does not sleep while it is idle. Closing its lid still puts it to sleep." : ""`,
		`(lidSleeps ? "Keeps the computer awake while its lid is open. " : "Keeps the computer awake. ") + promise`,
		`babysitPromise(s, !!env.headless, !!env.lidSleeps)`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// The About panel opens from the header beside Settings, in the same kind
// of drawer, and says which version runs, how to update it and how to
// report a problem: by email, as a GitHub issue, or privately for a
// security problem. Nothing in it carries the page's address or key.
func TestTheAboutPanel(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<aside class="drawer" id="drawer-about" hidden aria-labelledby="about-h">`,
		`<pre class="mono report" data-f="about-version"></pre>`,
		`<button class="b small" id="about-copy-version">Copy for a bug report</button>`,
		`<code class="mono" data-f="about-update" data-unix="curl -fsSL https://ccbabysitter.dev/install.sh | sh" data-windows="irm https://ccbabysitter.dev/install.ps1 | iex"></code>`,
		`<button class="b small" id="about-copy-update">Copy</button>`,
		`href="https://github.com/pejmanebrahimi/ccbabysitter/releases/latest"`,
		`href="mailto:hello@ccbabysitter.dev"`,
		`href="https://github.com/pejmanebrahimi/ccbabysitter/issues/new/choose"`,
		`href="https://github.com/pejmanebrahimi/ccbabysitter/security/advisories/new"`,
		`href="https://ccbabysitter.dev"`,
		`href="https://github.com/pejmanebrahimi/ccbabysitter#readme"`,
		`href="https://github.com/pejmanebrahimi/ccbabysitter/blob/main/LICENSE"`,
		"It is not made by, affiliated with or endorsed by Anthropic. Claude and Claude Code are trademarks of Anthropic.",
		`<button class="b" id="open-about" aria-controls="drawer-about" aria-expanded="false">About</button>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	about := between(t, index, `<aside class="drawer" id="drawer-about"`, `</aside>`)
	for _, gone := range []string{"token", "127.0.0.1", "data-f=\"url\""} {
		if strings.Contains(about, gone) {
			t.Errorf("the About panel has %q", gone)
		}
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`$("#open-about").addEventListener("click", openAbout);`,
		`openDrawer("about");`,
		`copyText(versionReport(state.view || {}));`,
		`copyText(updateCommand(((state.view || {}).env || {}).platform, updateCommands()));`,
		`$("#drawer-" + state.drawer).hidden = true;`,
		`setExpanded(name, true);`,
		`if (state.drawer) { event.preventDefault(); closeDrawer(); }`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// Every link that opens a new tab keeps the page that opened it out of
// reach of the new one, and sends no address back.
func TestNewTabLinksKeepTheirDistance(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, tag := range regexp.MustCompile(`<a [^>]*target="_blank"[^>]*>`).FindAllString(index, -1) {
		if !strings.Contains(tag, `rel="noopener noreferrer"`) {
			t.Errorf("a link opens a new tab without rel=\"noopener noreferrer\": %s", tag)
		}
	}
	if css := readUI(t, "ui/app.css"); !strings.Contains(css, ".dr-body a .ext {") {
		t.Error("app.css does not mark the drawers' new-tab links")
	}
}

// One drawer at a time: opening the other swaps them, and closing gives
// focus back to what had it before the first one opened. Run as the page
// runs it, on stand-ins for the page's nodes, when node is there.
func TestTheDrawersSwap(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	app := readUI(t, "ui/app.js")
	var fns strings.Builder
	for _, name := range []string{"openDrawer(name)", "setExpanded(name, open)", "closeDrawer()"} {
		head := "function " + name + " {"
		fns.WriteString(head + between(t, app, head, "\n  }") + "\n}\n")
	}
	script := fns.String() + `
var focused = null;
function node(name) { return {name: name, hidden: true, focus: function () { focused = this; }, querySelector: function () { return this.close; }}; }
var nodes = {"#scrim": node("scrim"), "#drawer-settings": node("settings"), "#drawer-about": node("about")};
nodes["#drawer-settings"].close = node("settings-close");
nodes["#drawer-about"].close = node("about-close");
function $(sel) { return nodes[sel]; }
var opener = node("opener");
var document = {activeElement: opener};
var state = {drawer: null, returnFocus: null};
var out = [];
openDrawer("settings");
out.push(state.drawer + " " + nodes["#drawer-settings"].hidden + " " + nodes["#scrim"].hidden + " " + focused.name);
document.activeElement = nodes["#drawer-settings"].close;
openDrawer("about");
out.push(state.drawer + " " + nodes["#drawer-settings"].hidden + " " + nodes["#drawer-about"].hidden + " " + nodes["#scrim"].hidden + " " + focused.name);
closeDrawer();
out.push(state.drawer + " " + nodes["#drawer-about"].hidden + " " + nodes["#scrim"].hidden + " " + focused.name);
console.log(out.join("\n"));
`
	got := runNode(t, script)
	want := []string{"settings false false settings-close", "about true false false about-close", "null true true opener"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// The version details to copy name CC Babysitter's version, the system and
// its processor, whether it has a display, and the versions of Claude Code
// it found, in plain text; the update command is, of the install commands
// the page carries, the one for the system. Both are run as the page runs
// them, when node is there.
func TestTheAboutVersionReport(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed")
	}
	app := readUI(t, "ui/app.js")
	fns := "var SYSTEM_NAMES = " + between(t, app, "var SYSTEM_NAMES = ", ";\n") + ";\n"
	for _, name := range []string{"versionReport(view)", "updateCommand(platform, commands)"} {
		head := "function " + name + " {"
		fns += head + between(t, app, head, "\n  }") + "\n}\n"
	}
	script := fns + `
console.log(JSON.stringify(versionReport({version: "0.6.1", env: {platform: "darwin", arch: "arm64", cliVersion: "2.1.280", desktopInstalled: true, desktopVersion: "2.7032.0", vscodeExtVersion: "2.1.280"}})));
console.log(JSON.stringify(versionReport({version: "0.6.1", env: {platform: "linux", arch: "amd64", headless: true, cliFound: false}})));
console.log(JSON.stringify(versionReport({})));
console.log(JSON.stringify(versionReport({version: "0.6.1", url: "http://127.0.0.1:47391/?token=secret", env: {platform: "darwin"}})).indexOf("secret"));
var commands = {unix: "curl -fsSL https://ccbabysitter.dev/install.sh | sh", windows: "irm https://ccbabysitter.dev/install.ps1 | iex"};
console.log(updateCommand("windows", commands));
console.log(updateCommand("darwin", commands));
console.log(updateCommand(undefined, commands));
`
	got := runNode(t, script)
	want := []string{
		`"CC Babysitter 0.6.1\nSystem: macOS, arm64\nClaude Code CLI: 2.1.280\nClaude Desktop: 2.7032.0\nVS Code extension: 2.1.280"`,
		`"CC Babysitter 0.6.1\nSystem: Linux, amd64, no display\nClaude Code CLI: not found"`,
		`"CC Babysitter unknown\nSystem: unknown\nClaude Code CLI: not found"`,
		"-1",
		"irm https://ccbabysitter.dev/install.ps1 | iex",
		"curl -fsSL https://ccbabysitter.dev/install.sh | sh",
		"curl -fsSL https://ccbabysitter.dev/install.sh | sh",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// Back to the app a session came from ends the background copy after a
// dialog that says what happens, in one of four versions.
func TestTheBackDialog(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<dialog class="dlg" id="dlg-back" aria-labelledby="dlg-back-h">`,
		`data-el="back-desktop"`,
		`<p class="line">The background copy ends and <span data-f="name"></span> goes back to Desktop.</p>`,
		`<p class="line">Open it from Desktop's sidebar. If Desktop shows "Claude Code crashed", press Try again there: it picks up where it left off.</p>`,
		`<p class="line">Desktop turns Remote Control back on if it was on there before. If not, switch it on in Desktop.</p>`,
		`data-el="back-vscode"`,
		`<p class="line">The background copy ends and <span data-f="name"></span> goes back to VS Code.</p>`,
		`<p class="line">Open it from the Claude Code panel's past conversations to carry on.</p>`,
		`<p class="line warn">Remote Control stays off until you switch it on in the VS Code panel.</p>`,
		`data-el="back-terminal"`,
		`<p class="line">The background copy ends, and so does the babysitting.</p>`,
		`data-el="back-open"`,
		`<p class="line">The background copy ends, and a terminal opens with <span data-f="name"></span> in its folder.</p>`,
		`<p class="line" data-el="back-stays" hidden>It stays babysat. It is not brought back until it has run there again.</p>`,
		`<p class="line">Resume it in any terminal with this command.</p>`,
		`<code class="mono" data-f="resume"></code>`,
		`data-act="copy-resume"`,
		`<p class="line warn">Remote Control stays off until you type /rc in the session.</p>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`"Back to Desktop"`, `"Back to VS Code"`, `"Back to Terminal"`, `label: "End background copy"`,
		`"Background copy ended. Paste the command in any terminal to carry on."`,
		`onDialog($("#dlg-back"), doBack);`,
		`"/stop"`, `"/back"`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	if strings.Contains(app, `"Back to a terminal"`) {
		t.Error(`app.js still offers "Back to a terminal"`)
	}
}

// TestTheWaysOn checks what an In background card leads with and what its
// menu holds. A session from Desktop or VS Code goes back to that app. One
// from a terminal, or any other app, leads with attaching to the copy where
// it runs, in a terminal CC Babysitter opens or else as a command to copy,
// and ends the copy from the menu; with neither, ending it is the main way.
func TestTheWaysOn(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`var ways = waysOn(kind, { remote: !!url, terminal: terminal, copy: copy, open: terminal });`,
		`main.dataset.act = ways.main;`,
		`show(el(node, "endcopy"), ways.endcopy);`,
		`setText(main, ways.main === "open-terminal" ? view.terminalLabel : ways.main === "copy-attach" ? "Copy attach command" : BACK[kind].label);`,
		`setTitle(main, ways.main === "open-terminal" ? "Keeps it running in the background" : ways.main === "copy-attach" ? w.attachCmd : "");`,
		`if (rescued) { show(el(node, "attachbox"), ways.main === "copy-attach"); }`,
		`var arrow = button.dataset.el === "main" ? button.parentNode.querySelector('[data-act="ways"]') : null;`,
		`var fromMenu = $$(".ways [data-act]", node).some(function (item) { return !!state.pending[busyKey(id, item.dataset.act)]; });`,
		`(fromMenu && button.dataset.el === "main")`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := "function waysOn(kind, can) {" + between(t, app, "function waysOn(kind, can) {", "\n  }") + "\n}"
	cases := []struct{ kind, can, want string }{
		{"desktop", `{ remote: true, terminal: true, copy: true }`, "back remote terminal copy"},
		{"vscode", `{ remote: false, terminal: false, copy: true }`, "back copy"},
		{"terminal", `{ remote: true, terminal: true, copy: true, open: true }`, "open-terminal remote copy backterminal endcopy"},
		{"desktop", `{ remote: false, terminal: true, copy: true, open: true }`, "back terminal copy"},
		{"terminal", `{ remote: true, terminal: false, copy: true }`, "copy-attach remote endcopy"},
		{"terminal", `{ remote: false, terminal: false, copy: false }`, "back"},
		{"terminal", `{ remote: true, terminal: false, copy: false }`, "back remote"},
		{"terminal", `{ remote: false, terminal: true, copy: false }`, "open-terminal endcopy"},
		{"desktop", `{ remote: false, terminal: false, copy: false }`, "back"},
	}
	var script strings.Builder
	script.WriteString(fn + "\n")
	script.WriteString(`function say(w) { return [w.main].concat(["remote", "terminal", "copy", "backterminal", "endcopy"].filter(function (k) { return w[k]; })).join(" "); }` + "\n")
	for _, c := range cases {
		fmt.Fprintf(&script, "console.log(say(waysOn(%q, %s)));\n", c.kind, c.can)
	}
	out, err := exec.Command(node, "-e", script.String()).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases) {
		t.Fatalf("want %d lines from node, got %q", len(cases), out)
	}
	for i, c := range cases {
		if got[i] != c.want {
			t.Errorf("waysOn(%q, %s) = %q, want %q", c.kind, c.can, got[i], c.want)
		}
	}
}

// The card says when the app closed and how long the session has been in
// the background, in so many words. The two formatters are run
// as the page runs them, in UTC, when node is there to run them.
func TestTheBackgroundCardTimes(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	app := readUI(t, "ui/app.js")
	script := "var MONTHS = " + between(t, app, "var MONTHS = ", ";") + ";\n" +
		"function pad2(n) {" + between(t, app, "function pad2(n) {", "}") + "}\n" +
		"function clockOf(t, withSeconds) {" + between(t, app, "function clockOf(t, withSeconds) {", "\n  }") + "\n}\n" +
		"function whenOf(iso) {" + between(t, app, "function whenOf(iso) {", "\n  }") + "\n}\n" +
		"function closedWhen(iso, now) {" + between(t, app, "function closedWhen(iso, now) {", "\n  }") + "\n}\n" +
		"function stayFor(iso, now) {" + between(t, app, "function stayFor(iso, now) {", "\n  }") + "\n}\n"
	now := `new Date("2026-09-26T09:00:00Z")`
	cases := []struct{ call, want string }{
		{`closedWhen("2026-09-26T08:46:00Z", ` + now + `)`, "at 08:46"},
		{`closedWhen("2026-09-26T00:00:00Z", ` + now + `)`, "at 00:00"},
		{`closedWhen("2026-09-25T21:30:00Z", ` + now + `)`, "yesterday at 21:30"},
		{`closedWhen("2026-09-22T07:05:00Z", ` + now + `)`, "Sep 22 at 07:05"},
		{`closedWhen("2025-12-31T23:59:00Z", ` + now + `)`, "Dec 31 at 23:59"},
		{`closedWhen("", ` + now + `)`, ""},
		{`stayFor("2026-09-26T08:46:00Z", ` + now + `)`, "for 14 min"},
		{`stayFor("2026-09-26T08:59:50Z", ` + now + `)`, "for 1 min"},
		{`stayFor("2026-09-26T08:00:00Z", ` + now + `)`, "for 1 h"},
		{`stayFor("2026-09-25T19:00:00Z", ` + now + `)`, "for 14 h"},
		{`stayFor("2026-09-24T09:00:01Z", ` + now + `)`, "for 47 h"},
		{`stayFor("2026-09-24T09:00:00Z", ` + now + `)`, "for 2 days"},
		{`stayFor("2026-09-21T08:00:00Z", ` + now + `)`, "for 5 days"},
		{`stayFor("", ` + now + `)`, ""},
	}
	for _, c := range cases {
		script += "console.log(JSON.stringify(" + c.call + "));\n"
	}
	cmd := exec.Command(node, "-e", script)
	cmd.Env = append(cmd.Environ(), "TZ=UTC")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases) {
		t.Fatalf("want %d lines from node, got %q", len(cases), out)
	}
	for i, c := range cases {
		if got[i] != `"`+c.want+`"` {
			t.Errorf("%s = %s, want %q", c.call, got[i], c.want)
		}
	}
}

// A server that answers the event stream with 401 is running but does not
// take this page's key: the pill says so in the server's own words rather
// than calling it not running. The function that decides is run as the
// page runs it, when node is there to run it.
func TestTheStreamSaysWhenThePageNeedsTheKey(t *testing.T) {
	app := readUI(t, "ui/app.js")
	if !strings.Contains(jsFunction(t, app, "connect"), "return keyRefusal(res.status, body);") {
		t.Fatal("the stream does not read why it was refused")
	}
	if !strings.Contains(jsFunction(t, app, "streamDropped"), "reconnectSays(refusal, false);") {
		t.Fatal("a dropped stream does not say why it was refused")
	}
	if strings.Contains(app, "EventSource") {
		t.Fatal("EventSource cannot send the key in a header")
	}
	if !strings.Contains(app, KeyMessage) {
		t.Fatalf("app.js does not say the key message word for word: %q", KeyMessage)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := "function statusMessage(status) {" + between(t, app, "function statusMessage(status) {", "\n  }") + "\n}\n" +
		"function keyRefusal(status, body) {" + between(t, app, "function keyRefusal(status, body) {", "\n  }") + "\n}\n"
	cases := []struct{ call, want string }{
		{`keyRefusal(401, {message: "Server words."})`, "Server words."},
		{`keyRefusal(401, null)`, KeyMessage},
		{`keyRefusal(401, {})`, KeyMessage},
		{`keyRefusal(200, {message: "x"})`, ""},
		{`keyRefusal(503, {message: "Too many."})`, ""},
		{`keyRefusal(403, null)`, ""},
	}
	for _, c := range cases {
		script += "console.log(JSON.stringify(" + c.call + "));\n"
	}
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases) {
		t.Fatalf("want %d lines from node, got %q", len(cases), out)
	}
	for i, c := range cases {
		if got[i] != `"`+c.want+`"` {
			t.Errorf("%s = %s, want %q", c.call, got[i], c.want)
		}
	}
}

// The page's keyed lists hold one row per key whatever the view says. A
// session open in two apps once arrived as two items with the same id, and
// every update added another row. The real sync is run under node against
// a stand-in for the container, when node is there to run it.
func TestKeyedListsNeverRepeatAKey(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := "function sync(container, items, keyOf, make, fill) {" +
		between(t, readUI(t, "ui/app.js"), "function sync(container, items, keyOf, make, fill) {", "\n  }") + "\n}"
	script := fn + `
function Box() { this.kids = []; }
Object.defineProperty(Box.prototype, "children", { get: function () { return this.kids.slice(); } });
Object.defineProperty(Box.prototype, "firstChild", { get: function () { return this.kids[0] || null; } });
Box.prototype.insertBefore = function (n, ref) {
  if (n.parent) { n.parent.kids.splice(n.parent.kids.indexOf(n), 1); }
  var i = ref ? this.kids.indexOf(ref) : this.kids.length;
  this.kids.splice(i, 0, n);
  n.parent = this;
};
function Item(box) { this.dataset = {}; this.parent = null; }
Object.defineProperty(Item.prototype, "nextSibling", { get: function () {
  var k = this.parent.kids; return k[k.indexOf(this) + 1] || null; } });
Item.prototype.remove = function () {
  if (this.parent) { this.parent.kids.splice(this.parent.kids.indexOf(this), 1); this.parent = null; }
};
function keys(box) { return box.kids.map(function (n) { return n.dataset.key; }).join(","); }
function make() { return new Item(); }
function fill(n, it) { n.last = it.n; }
function keyOf(it) { return it.id; }

var box = new Box();
var items = [{ id: "a", n: 1 }, { id: "b", n: 2 }, { id: "a", n: 3 }, { id: "c", n: 4 }];
var firstA = null;
for (var r = 0; r < 3; r++) {
  sync(box, items, keyOf, make, fill);
  if (!firstA) { firstA = box.kids[0]; }
  console.log(keys(box) + " " + (box.kids[0] === firstA) + " " + box.kids[0].last);
}

var held = new Box();
["a", "a", "b"].forEach(function (k) { var n = new Item(); n.dataset.key = k; held.insertBefore(n, null); });
sync(held, [{ id: "a", n: 5 }], keyOf, make, fill);
console.log(keys(held));
`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	want := "a,b,c true 1\na,b,c true 1\na,b,c true 1\na"
	if got := strings.TrimSpace(string(out)); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
}

// A running session open in more than one app says so on its row, as a
// babysat card does, and the row says nothing when it is open in one.
func TestARunningRowSaysItIsOpenInSeveralApps(t *testing.T) {
	index := readUI(t, "ui/index.html")
	row := between(t, index, `<template id="tpl-session">`, `</template>`)
	if !strings.Contains(row, `<span class="tag multi" data-f="multi" hidden></span>`) {
		t.Errorf("the running row has no open in several apps tag:\n%s", row)
	}
	app := readUI(t, "ui/app.js")
	body := between(t, app, "function fillSession(node, s) {", "\n  }")
	for _, want := range []string{
		`var live = s.live || [];`,
		`show(multi, live.length > 1);`,
		`setText(multi, live.length > 1 ? "open in " + live.length + " apps" : "");`,
	} {
		if !strings.Contains(body, want) {
			t.Errorf("fillSession does not contain %s", want)
		}
	}
}

// A name the session also goes by is in the name's tooltip, on a card and
// on a running row, and the id is there otherwise.
func TestTheOtherNameIsInTheTooltip(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for fn, want := range map[string]string{
		"function fillWatch(":   `setTitle(f(node, "name"), nameTip(w.alsoCalled, w.sessionId));`,
		"function fillSession(": `setTitle(f(node, "name"), nameTip(s.alsoCalled, s.id));`,
	} {
		if !strings.Contains(between(t, app, fn, "\n  }"), want) {
			t.Errorf("%s does not contain %s", fn, want)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := "function nameTip(alsoCalled, id) {" + between(t, app, "function nameTip(alsoCalled, id) {", "\n  }") + "\n}\n" +
		`console.log(nameTip("my-app-2-94", "id-1") + "|" + nameTip("", "id-2") + "|" + nameTip(undefined, "id-3"));`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "Also called my-app-2-94|id-2|id-3" {
		t.Fatalf("%s", got)
	}
}

// A Not running row handed back to its app says so in a small badge, and
// the section header counts them while the section itself stays closed
// until the person opens it.
func TestHandedBackRowsAreBadgedAndCounted(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<details class="sect" id="sect-past">`,
		`<summary><h2>Not running</h2><span class="n" id="past-count">0</span><span class="tag handed" id="past-handed" hidden></span></summary>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	row := between(t, index, `<template id="tpl-past">`, `</template>`)
	if !strings.Contains(row, `<span class="nmcell"><span class="nm" data-f="name"></span><span class="tag handed" data-f="handed" hidden></span></span>`) {
		t.Errorf("the Not running row has no hand-back badge:\n%s", row)
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`desktop: "Handed back to Desktop", vscode: "Handed back to VS Code", terminal: "Handed back to a terminal"`,
		`" handed back"`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	if strings.Contains(app, `"#sect-past"`) {
		t.Error("the page must never open or close the Not running section itself")
	}
	css := readUI(t, "ui/app.css")
	if !strings.Contains(css, ".tag.handed {") {
		t.Error("app.css does not style .tag.handed")
	}

	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script := "var HANDED_BACK = " + between(t, app, "var HANDED_BACK = ", ";") + ";\n" +
		"function handedBackCount(list) {" + between(t, app, "function handedBackCount(list) {", "\n  }") + "\n}\n" +
		`console.log(handedBackCount([{handedBackTo: "vscode"}, {handedBackTo: ""}, {}, {handedBackTo: "terminal"}, {handedBackTo: "elsewhere"}]) + "|" + handedBackCount([]));`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "2|0" {
		t.Fatalf("%s", got)
	}
}

// The empty Babysat section has no plain sentence any more: with nothing
// babysat at all it shows a centered hero with no frame and no card
// background, so it never looks like a session item. It holds the sleeping
// mascot, the headline, one promise and what to do next, which follows
// what is running. A search that matches nothing out of an otherwise
// non-empty list still just says so.
func TestTheEmptyBabysatHero(t *testing.T) {
	index := readUI(t, "ui/index.html")
	if strings.Contains(index, "Nothing babysat. Babysit a session to keep it awake and reachable.") {
		t.Error("index.html still carries the old empty Babysat sentence")
	}
	hero := between(t, index, `<div class="empty-hero" id="watches-hero" hidden>`, "\n      </div>\n")
	for _, want := range []string{
		`<span data-el="mascot"></span>`,
		`<h3>Nothing babysat yet</h3>`,
		`<p class="promise" data-f="promise"></p>`,
		`<p class="next" data-f="next"></p>`,
		`<div class="attach start" data-el="startbox" hidden>`,
		`<code class="mono" data-f="startcmd"></code>`,
		`<button class="b small" data-act="copy-start">Copy</button>`,
		`<p class="next" data-f="after" hidden></p>`,
		`<a class="next link" data-el="link" href="https://ccbabysitter.dev/docs/troubleshooting/#no-cli" target="_blank" rel="noopener noreferrer" hidden>What to do<span class="ext"></span></a>`,
	} {
		if !strings.Contains(hero, want) {
			t.Errorf("the hero does not contain %s", want)
		}
	}
	if !strings.Contains(index, `<p class="empty" id="watches-empty"></p>`) {
		t.Error("index.html has no plain line for a search that matches nothing")
	}
	css := readUI(t, "ui/app.css")
	for _, want := range []string{".empty-hero {", ".empty-hero .mascot {", ".empty-hero .next b {", ".empty-hero .start {"} {
		if !strings.Contains(css, want) {
			t.Errorf("app.css does not style %s", want)
		}
	}

	app := readUI(t, "ui/app.js")
	for name, body := range map[string]string{"index.html": index, "app.js": app, "app.css": css} {
		for _, gone := range []string{`"survives"`, ".survives", "survivalState", "App crashes", "App closes", "Session stops", "SSH drops",
			"Server reboots", "Computer restarts", "Turn on Start at login", "ccbabysitter install", "serviceInstalled",
			"Nothing babysat. Babysit a session to keep it awake and reachable."} {
			if strings.Contains(body, gone) {
				t.Errorf("%s still carries %q", name, gone)
			}
		}
	}
	for _, want := range []string{
		`"A babysat session comes back on its own. If its app crashes or closes, it carries on in the background, reachable from your other devices."`,
		`"A babysat session stays on your remote list. If it stops or the server reboots, it comes back in the background with Remote Control on."`,
		`var START_CMD = "claude --bg --remote-control";`,
		`show(node.querySelector('[data-act="babysit"]'), canBabysit(s));`,
		// The Copy button copies the command the hero shows.
		`copyText(f($("#watches-hero"), "startcmd").textContent);`,
		// A state that blocks everything is the only thing shown.
		`show(f(hero, "promise"), !steps.blocked);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}

	// The next step follows what is running and, on a server, whether new
	// background sessions are babysat on their own. A session that belongs
	// to another program has no Babysit button, so it does not count. A
	// CLI that is missing or not logged in comes first: nothing else can
	// work until it is fixed.
	script := "(function () {\n" + `var START_CMD = "claude --bg --remote-control";` + "\n" + jsFunction(t, app, "canBabysit") + jsFunction(t, app, "heroSteps") +
		`function say(v) { var s = heroSteps(v); console.log(JSON.stringify([s.next, s.command, s.after, !!s.blocked, s.link || null])); }` + "\n" +
		`say({env: {}, sessions: [{actionable: true}]});` + "\n" +
		`say({env: {headless: true}, sessions: [{actionable: false}, {actionable: true}], settings: {autoBabysit: true}});` + "\n" +
		`say({env: {}, sessions: [{actionable: false}]});` + "\n" +
		`say({env: {}});` + "\n" +
		`say({env: {headless: true}, sessions: [], settings: {autoBabysit: true}});` + "\n" +
		`say({env: {headless: true}, sessions: [{actionable: false}], settings: {autoBabysit: false}});` + "\n" +
		`say({env: {cliFound: false, headless: true}, sessions: [{actionable: true}]});` + "\n" +
		`say({env: {cliFound: true, cliLoggedIn: "no", headless: true}, sessions: [{actionable: true}]});` + "\n" +
		`say({env: {cliFound: true, cliLoggedIn: "unknown"}});` + "\n" +
		"})();\n"
	want := []string{
		`[["Press ",{"b":"Babysit"}," on a session below to start."],"",[],false,null]`,
		`[["Press ",{"b":"Babysit"}," on a session below to start."],"",[],false,null]`,
		`[["Start a Claude Code session, then press ",{"b":"Babysit"}," on it here."],"",[],false,null]`,
		`[["Start a Claude Code session, then press ",{"b":"Babysit"}," on it here."],"",[],false,null]`,
		`[["Press ",{"b":"New session"}," above, or start a background session in a project folder:"],"claude --bg --remote-control",["It is babysat as soon as it starts."],false,null]`,
		`[["Press ",{"b":"New session"}," above, or start a background session in a project folder:"],"claude --bg --remote-control",["A session started that way needs ",{"b":"Babysit"}," on it here."],false,null]`,
		`[["Install Claude Code first. CC Babysitter brings sessions back with it."],"",[],true,true]`,
		`[["Log in to Claude Code first. Run this on this machine:"],"claude auth login",[],true,null]`,
		`[["Start a Claude Code session, then press ",{"b":"Babysit"}," on it here."],"",[],false,null]`,
	}
	got := runNode(t, script)
	if len(got) != len(want) {
		t.Fatalf("want %d lines from node, got %q", len(want), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("case %d: got %s, want %s", i, got[i], w)
		}
	}
}

// The babysit dialog promises what babysitting does where it runs: a
// server is not kept awake, and there what closes is the terminal or the
// SSH connection. With Remote Control off it says what that means now,
// then what to do, in the app's own words. Nothing asks for an install.
func TestTheBabysitDialogLines(t *testing.T) {
	index := readUI(t, "ui/index.html")
	dialog := between(t, index, `<dialog class="dlg" id="dlg-babysit"`, "</dialog>")
	if strings.Contains(dialog, `data-el="install"`) || strings.Contains(dialog, "ccbabysitter install") {
		t.Errorf("the babysit dialog still asks for an install:\n%s", dialog)
	}
	if !strings.Contains(dialog, `<label class="check" data-el="login" hidden><input type="checkbox" id="babysit-login">`) {
		t.Error("the start at login checkbox stays on a machine with a display")
	}
	app := readUI(t, "ui/app.js")
	for _, gone := range []string{"Turn Remote Control on first", `el(dialog, "install")`} {
		if strings.Contains(app, gone) {
			t.Errorf("app.js still carries %q", gone)
		}
	}
	script := "(function () {\n" +
		"var HOST_APP = " + between(t, app, "var HOST_APP = ", ";") + ";\n" +
		`function attachCommand(short) { return "claude attach " + short; }` + "\n" +
		jsFunction(t, app, "rcHintFor") + jsFunction(t, app, "asClause") +
		jsFunction(t, app, "babysitPromise") + jsFunction(t, app, "rcMissing") +
		`console.log(babysitPromise({host: "terminal"}, true));` + "\n" +
		`console.log(babysitPromise({host: "background"}, true));` + "\n" +
		`console.log(babysitPromise({host: "desktop"}, false));` + "\n" +
		`console.log(babysitPromise({host: "background"}, false));` + "\n" +
		`console.log(rcMissing({host: "terminal", remoteControl: false}));` + "\n" +
		`console.log(rcMissing({host: "vscode", remoteControl: false}));` + "\n" +
		`console.log(rcMissing({host: "background", shortId: "a1b2c3d4", remoteControl: false}));` + "\n" +
		`console.log("[" + rcMissing({host: "desktop", remoteControl: true}) + "]");` + "\n" +
		"})();\n"
	want := []string{
		"If the terminal or your SSH connection closes, this session continues in the background with Remote Control.",
		"If this session stops, it is started again in the background with Remote Control.",
		"Keeps the computer awake. If the desktop app closes, this session continues in the background with Remote Control.",
		"Keeps the computer awake. If this session stops, it is started again in the background with Remote Control.",
		"Remote Control is off, so your other devices can't reach it yet: type /rc in that terminal session.",
		"Remote Control is off, so your other devices can't reach it yet: switch Remote Control on in the VS Code panel for this session.",
		"Remote Control is off, so your other devices can't reach it yet: attach with `claude attach a1b2c3d4` and type /rc.",
		"[]",
	}
	got := runNode(t, script)
	if len(got) != len(want) {
		t.Fatalf("want %d lines from node, got %q", len(want), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("case %d: got %q, want %q", i, got[i], w)
		}
	}
}

// A Not running row offers one command with a Copy button: the attach
// command of a background session CC Babysitter stopped, and the resume
// command for every other. On a server the stopped one also has its
// from-elsewhere line, with a Copy button of its own.
func TestNotRunningRowsCarryTheirCommand(t *testing.T) {
	index := readUI(t, "ui/index.html")
	row := between(t, index, `<template id="tpl-past">`, `</template>`)
	for _, want := range []string{
		`<code class="mono cmd" data-f="cmd"></code>`,
		`<button class="b small" data-act="copy-cmd">Copy</button>`,
		`<div class="attach elsewhere" data-el="sshbox" hidden>`,
		`<span class="k">From elsewhere</span>`,
		`<code class="mono" data-f="sshattach"></code>`,
		`<button class="b small" data-act="copy-ssh">Copy</button>`,
	} {
		if !strings.Contains(row, want) {
			t.Errorf("the Not running row does not contain %s", want)
		}
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`if (act === "copy-cmd") { copyText(pastCommand(p)); }`,
		`if (act === "copy-ssh") { copyText(p.sshAttachCmd || ""); }`,
		`show(el(node, "sshbox"), !!p.sshAttachCmd);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	script := "(function () {\n" + jsFunction(t, app, "pastCommand") +
		`console.log(pastCommand({resumeCmd: "cd ~/ws && claude --resume x", attachCmd: "claude attach a1b2c3d4"}));` + "\n" +
		`console.log(pastCommand({resumeCmd: "cd ~/ws && claude --resume x"}));` + "\n" +
		"})();\n"
	want := []string{"claude attach a1b2c3d4", "cd ~/ws && claude --resume x"}
	got := runNode(t, script)
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %q, want %q", got, want)
	}
}

// A refusal that names a command to run by hand is the only place that
// command is written, so its toast stays until it is dismissed.
func TestARefusalWithACommandStays(t *testing.T) {
	app := readUI(t, "ui/app.js")
	if !strings.Contains(app, "toast(message, true, hasCommand(message));") {
		t.Error("a refusal that names a command must stay")
	}
	script := "(function () {\n" + jsFunction(t, app, "hasCommand") +
		"console.log(hasCommand(\"Stop it by hand with `claude stop a1b2c3d4`.\") + \" \" + hasCommand(\"That session is not there any more.\"));\n" +
		"})();\n"
	if got := runNode(t, script); len(got) != 1 || got[0] != "true false" {
		t.Fatalf("%q", got)
	}
}

// A server's page is reached through an ssh connection, so when it loses
// CC Babysitter it says the connection to the server was lost and what to
// run, rather than that CC Babysitter is not running. A page on the
// machine itself, or one that has not had a view yet, says what it always
// said.
func TestALostServerPageSpeaksOfTheConnection(t *testing.T) {
	app := readUI(t, "ui/app.js")
	script := "(function () {\n" + jsFunction(t, app, "downSays") + jsFunction(t, app, "notAnswered") +
		`[{env: {headless: true}}, {env: {}}, null].forEach(function (v) { console.log(downSays(v)); console.log(notAnswered(v)); });` + "\n" +
		"})();\n"
	want := []string{
		"Lost the connection to the server. Run the ssh command again, or ccbabysitter on the server if it stopped there.",
		"The server did not answer. Check that the ssh connection is still open.",
		"Not running. Start CC Babysitter to reconnect.",
		"CC Babysitter did not answer. It may have stopped running.",
		"Not running. Start CC Babysitter to reconnect.",
		"CC Babysitter did not answer. It may have stopped running.",
	}
	got := runNode(t, script)
	if len(got) != len(want) {
		t.Fatalf("want %d lines from node, got %q", len(want), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("line %d: got %q, want %q", i, got[i], w)
		}
	}
	for _, old := range []string{`reconnectSays("Not running. Start CC Babysitter to reconnect.", false)`, `toast("CC Babysitter did not answer. It may have stopped running.", true)`} {
		if strings.Contains(app, old) {
			t.Errorf("app.js still says it without asking which page it is: %s", old)
		}
	}
}

// runNode runs a script with node and returns its output lines, skipping
// the test where node is not installed.
func runNode(t *testing.T, script string) []string {
	t.Helper()
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	return strings.Split(strings.TrimSpace(string(out)), "\n")
}

// jsFunction cuts one top-level function of app.js out of it, whole.
func jsFunction(t *testing.T, app, name string) string {
	t.Helper()
	head := "  function " + name + "("
	return head + between(t, app, head, "\n  }\n") + "\n  }\n"
}

// When the CLI says it is not logged in, the page says so in one line under
// the header, on a desktop and on a server alike; an unknown answer says
// nothing.
func TestTheNotLoggedInLine(t *testing.T) {
	index := readUI(t, "ui/index.html")
	want := `<p class="info warn" id="login-note" hidden>Claude Code is not logged in on this machine. Run <code class="mono">claude auth login</code> here.</p>`
	if !strings.Contains(index, want) {
		t.Errorf("index.html does not contain, word for word:\n%s", want)
	}
	if strings.Index(index, `id="login-note"`) < strings.Index(index, `id="info"`) {
		t.Error("the versions line stays the top line, with the login line under it")
	}
	app := readUI(t, "ui/app.js")
	if !strings.Contains(app, `show($("#login-note"), env.cliLoggedIn === "no");`) {
		t.Error("app.js must show the login line only when the CLI said it is not logged in")
	}
	if !strings.Contains(readUI(t, "ui/app.css"), ".info.warn { font-family: var(--sans); color: var(--warn); }") {
		t.Error("the login line has the warning colour")
	}
}

// The versions line names the CLI always, and Desktop and the VS Code
// extension only when they are there. Nothing is ever "not installed".
func TestTheVersionsLine(t *testing.T) {
	app := readUI(t, "ui/app.js")
	if strings.Contains(app, "not installed") {
		t.Error("app.js still says something is not installed")
	}
	script := "(function () {\n" + jsFunction(t, app, "versionsLine") +
		`console.log(versionsLine({cliFound: true, cliVersion: "2.1.283", desktopInstalled: true, desktopVersion: "1.2.3", desktopRunning: true, vscodeInstalled: true, vscodeExtVersion: "2.1.283"}).join(" | "));` + "\n" +
		`console.log(versionsLine({cliFound: true, cliVersion: "2.1.283", vscodeInstalled: true}).join(" | "));` + "\n" +
		`console.log(versionsLine({cliFound: true, desktopInstalled: true, desktopVersion: "installed"}).join(" | "));` + "\n" +
		`console.log(versionsLine({}).join(" | "));` + "\n" +
		"})();\n"
	want := []string{
		"Claude Code 2.1.283 | Desktop 1.2.3 running | VS Code extension 2.1.283",
		"Claude Code 2.1.283",
		"Claude Code found | Desktop installed",
		"Claude Code not found",
	}
	got := runNode(t, script)
	if len(got) != len(want) {
		t.Fatalf("want %d lines, got %q", len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("case %d: got %q, want %q", i, got[i], want[i])
		}
	}
}

// Settings has no Save button: every setting is saved the moment it is
// changed, one at a time. A server is not offered starting at login or
// opening a browser, and only a server is offered babysitting every new
// background session.
func TestSettingsSaveOnChange(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, gone := range []string{"save-settings", "Save settings", "dr-foot", "Follow system", `data-theme-mode="system"`,
		"On a machine with no display, each background session is babysat as it starts."} {
		if strings.Contains(index, gone) {
			t.Errorf("index.html still carries %q", gone)
		}
	}
	desktop := between(t, index, `<div class="fieldset" id="set-desktop">`, "</div>")
	for _, want := range []string{`id="set-autostart"`, `id="set-autostart-note"`, `id="set-open-browser"`,
		"Start CC Babysitter when I log in", "Open this page in a browser when you run ccbabysitter"} {
		if !strings.Contains(desktop, want) {
			t.Errorf("the desktop settings do not hold %s", want)
		}
	}
	server := between(t, index, `<div class="fieldset" id="set-server" hidden>`, "</div>")
	for _, want := range []string{`id="set-auto-babysit"`, "Babysit every new background session",
		`<p class="quiet">Each background session started on this server is babysat as soon as it starts.</p>`} {
		if !strings.Contains(server, want) {
			t.Errorf("the server settings do not hold %s", want)
		}
	}
	for _, want := range []string{
		`<p class="note err" id="set-error" role="alert" hidden></p>`,
		`<button class="seg-b" data-theme-mode="dark">Dark</button>`,
		`<button class="seg-b" data-theme-mode="light">Light</button>`,
		`<button class="seg-b" data-theme-mode="auto">Auto</button>`,
		`<button class="b" data-close="drawer">Close</button>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}

	app := readUI(t, "ui/app.js")
	for _, gone := range []string{"saveSettings", "state.form", "serverAutoBabysit", `"system"`} {
		if strings.Contains(app, gone) {
			t.Errorf("app.js still uses %q", gone)
		}
	}
	for _, want := range []string{
		`show($("#set-desktop"), !headless);`,
		`show($("#set-server"), headless);`,
		`onSettingBox("#set-autostart", "autostart");`,
		`onSettingBox("#set-open-browser", "autoOpenBrowser");`,
		`onSettingBox("#set-auto-babysit", "autoBabysit");`,
		`$("#set-theme-seg").addEventListener("click", onThemeButton);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}

	// A refused change puts its control back and says why inside
	// Settings; a saved one clears that and is kept in the view.
	script := "(function () {\n" +
		`var nodes = {"#set-error": {textContent: "", hidden: true}};` + "\n" +
		`function $(sel) { return nodes[sel]; }` + "\n" +
		`function setText(node, value) { node.textContent = value; }` + "\n" +
		`function show(node, on) { node.hidden = !on; }` + "\n" +
		`function statusMessage(status) { return "status " + status; }` + "\n" +
		`function render() {}` + "\n" +
		`var answer = null;` + "\n" +
		`function call(url, opts) { return fetch(url, opts); }` + "\n" +
		`function fetch(url, opts) { var a = answer; a.sent = opts.method + " " + url + " " + opts.body; return Promise.resolve({ok: a.ok, status: a.status, json: function () { return Promise.resolve(a.body); }}); }` + "\n" +
		`var state = {saving: 0, saveChain: Promise.resolve(), view: {settings: {autostart: false, theme: "dark"}}};` + "\n" +
		jsFunction(t, app, "settingsError") + jsFunction(t, app, "putSetting") + jsFunction(t, app, "saveSetting") +
		`var box = {checked: true};` + "\n" +
		`answer = {ok: false, status: 409, body: {ok: false, message: "Could not change starting at login: denied"}};` + "\n" +
		`var refused = answer;` + "\n" +
		`saveSetting("autostart", true, function () { box.checked = false; });` + "\n" +
		`state.saveChain.then(function () {` + "\n" +
		`  console.log(JSON.stringify([refused.sent, box.checked, nodes["#set-error"].textContent, nodes["#set-error"].hidden, state.saving, state.view.settings.autostart]));` + "\n" +
		`  answer = {ok: true, status: 200, body: {ok: true, message: "Settings saved."}};` + "\n" +
		`  saveSetting("theme", "light", function () { throw new Error("not undone"); });` + "\n" +
		`  return state.saveChain;` + "\n" +
		`}).then(function () {` + "\n" +
		`  console.log(JSON.stringify([answer.sent, nodes["#set-error"].hidden, state.saving, state.view.settings.theme]));` + "\n" +
		`});` + "\n" +
		"})();\n"
	got := runNode(t, script)
	want := []string{
		`["PUT /api/settings {\"autostart\":true}",false,"Could not change starting at login: denied",false,0,false]`,
		`["PUT /api/settings {\"theme\":\"light\"}",true,0,"light"]`,
	}
	if len(got) != len(want) {
		t.Fatalf("want %d lines, got %q", len(want), got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("case %d: got %s, want %s", i, got[i], want[i])
		}
	}
}

// The light palette is one block that data-theme="light" reaches, for the
// page and for the art. theme.js alone reads the computer's light or dark
// mode, turning Auto into light or dark, and a saved Follow system is Auto.
func TestThemesDarkLightAuto(t *testing.T) {
	for _, name := range []string{"ui/app.css", "ui/art.css"} {
		css := readUI(t, name)
		if strings.Count(css, ":root[data-theme=\"light\"] {\n") != 1 {
			t.Errorf("%s must hold its light palette in one block reached by data-theme=\"light\"", name)
		}
		for _, gone := range []string{`data-theme="system"`, "prefers-color-scheme"} {
			if strings.Contains(css, gone) {
				t.Errorf("%s still carries %q", name, gone)
			}
		}
	}
	if !strings.Contains(readUI(t, "ui/app.css"), `:root[data-theme="light"] { color-scheme: light; }`) {
		t.Error("the light page tells the browser it is light")
	}
	theme := readUI(t, "ui/theme.js")
	for _, want := range []string{`"(prefers-color-scheme: light)"`, `window.ccbTheme = { apply: apply };`} {
		if !strings.Contains(theme, want) {
			t.Errorf("theme.js does not contain %s", want)
		}
	}
	if !strings.Contains(readUI(t, "ui/app.js"), "window.ccbTheme.apply(theme);") {
		t.Error("app.js must leave the theme to theme.js")
	}

	// Each case loads theme.js into a stub page with a saved setting and a
	// computer in light or dark mode, runs a step, then prints what was
	// painted first, what is painted now and what is remembered. theme.js
	// reads window and document as free names, so it is wrapped where those
	// names are the stubs.
	run := func(saved, computer, then string) string {
		return "(function () {\n" +
			`var attr = null, stored = ` + saved + `, listener = null;` + "\n" +
			`var mq = {matches: ` + computer + `, addEventListener: function (e, fn) { listener = fn; }};` + "\n" +
			`var window = {matchMedia: function () { return mq; }, localStorage: {getItem: function () { return stored; }, setItem: function (k, v) { stored = v; }}};` + "\n" +
			`var document = {documentElement: {getAttribute: function () { return attr; }, setAttribute: function (k, v) { attr = v; }}};` + "\n" +
			"(function () {\n" + theme + "\n}).call(null);\n" +
			`var first = attr;` + "\n" + then + "\n" +
			`console.log(first + " " + attr + " " + stored);` + "\n" +
			"})();\n"
	}
	cases := []struct{ script, want string }{
		{run(`"dark"`, "true", ""), "dark dark dark"},
		{run(`"light"`, "false", ""), "light light light"},
		{run(`"system"`, "true", ""), "light light system"},
		{run(`null`, "true", ""), "dark dark null"},
		{run(`"auto"`, "false", "mq.matches = true; listener();"), "dark light auto"},
		{run(`"dark"`, "false", `window.ccbTheme.apply("light");`), "dark light light"},
		{run(`"dark"`, "true", `window.ccbTheme.apply("system");`), "dark light auto"},
		{run(`"light"`, "true", `window.ccbTheme.apply("sepia");`), "light dark dark"},
	}
	for i, c := range cases {
		got := runNode(t, c.script)
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("case %d: got %q, want %q", i, got, c.want)
		}
	}
}

// The page offers Quit in its settings, asks first, and says how to start
// CC Babysitter again once it has quit.
func TestThePageCanQuit(t *testing.T) {
	html, js := readUI(t, "ui/index.html"), readUI(t, "ui/app.js")
	for _, want := range []string{
		`id="open-quit"`,
		`id="dlg-quit"`,
		"Quit CC Babysitter?",
		"Babysat sessions keep running, but nothing brings them back until you run ccbabysitter again.",
	} {
		if !strings.Contains(html, want) {
			t.Errorf("index.html has no %q", want)
		}
	}
	for _, want := range []string{
		`"/api/quit"`,
		"CC Babysitter has quit. Run ccbabysitter to start it again.",
		// The last view a quitting copy sends must not hide the sentence.
		`if (!quitHere) { show($("#reconnect"), false); }`,
	} {
		if !strings.Contains(js, want) {
			t.Errorf("app.js has no %q", want)
		}
	}
}

// A search that matches nothing anywhere offers to clear it, and the
// Running list on a server says how to start a session.
func TestASearchThatMatchesNothingCanBeCleared(t *testing.T) {
	index := readUI(t, "ui/index.html")
	if want := `<button class="b small" id="clear-search" hidden>Clear search</button>`; !strings.Contains(index, want) {
		t.Errorf("index.html does not contain %s", want)
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`show($("#clear-search"), !!state.search && watches.length + sessions.length + scheduled.length + past.length + pastScheduled.length === 0);`,
		`$("#clear-search").addEventListener("click", clearSearch);`,
		`"No Claude Code sessions are running. Press New session above to start one."`,
		// While searching, the Babysat area says the same, never the
		// hero's next step about sessions the search hides.
		`var hero = all.length === 0 && !state.search;`,
		`show($("#watches-empty"), !hero && watches.length === 0);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// While Claude Code is not logged in, New session says why nothing can
// start before a folder is typed, and its Start button is off.
func TestNewSessionSaysToLogInFirst(t *testing.T) {
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`var loggedOut = ((state.view || {}).env || {}).cliLoggedIn === "no";`,
		`showStartStep("path", loggedOut ? LOGIN_FIRST : "");`,
		`go.disabled = loggedOut;`,
		`var LOGIN_FIRST = "Claude Code is not logged in on this machine, so a session could not start. Run claude auth login here first.";`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// While a terminal is attached to the background copy, as Open in Terminal
// leaves one, the In background card says so, and that the copy keeps
// running after that terminal closes.
func TestTheCardSaysATerminalIsAttached(t *testing.T) {
	index := readUI(t, "ui/index.html")
	if want := `<p class="sub attached" data-f="attachednote" hidden>Attached in a terminal. The background copy keeps running after that terminal closes.</p>`; !strings.Contains(index, want) {
		t.Errorf("index.html does not contain %s", want)
	}
	app := readUI(t, "ui/app.js")
	if want := `show(f(node, "attachednote"), rescued && !!w.attached);`; !strings.Contains(app, want) {
		t.Errorf("app.js does not contain %s", want)
	}
}

// The page names its machine in the header and in the tab's title, so the
// pages of a laptop and a server can be told apart, and the name is cut
// short rather than pushing the header off a phone's screen.
func TestThePageNamesItsMachine(t *testing.T) {
	index := readUI(t, "ui/index.html")
	if want := `<span class="machine" id="machine" hidden></span>`; !strings.Contains(index, want) {
		t.Errorf("index.html does not contain %s", want)
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`setText($("#machine"), machine);`,
		`show($("#machine"), machine !== "");`,
		`document.title = machine ? machine + " - CC Babysitter" : "CC Babysitter";`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	css := readUI(t, "ui/app.css")
	rule := regexp.MustCompile(`\.machine \{[^}]*\}`).FindString(css)
	if !strings.Contains(rule, "text-overflow: ellipsis") || !strings.Contains(rule, "max-width") {
		t.Errorf("the machine's name is not cut short: %q", rule)
	}
	script := "(function () {\n" + jsFunction(t, app, "machineLabel") +
		`console.log(JSON.stringify([machineLabel({hostname: "build-box", platform: "linux"}), machineLabel({hostname: "Studio-Mac", platform: "darwin"}), machineLabel({hostname: "pc", platform: "windows"}), machineLabel({platform: "linux"}), machineLabel(undefined)]));` + "\n" +
		"})();\n"
	got := runNode(t, script)
	if want := `["build-box (Linux)","Studio-Mac (macOS)","pc (Windows)","",""]`; len(got) != 1 || got[0] != want {
		t.Fatalf("machineLabel: %q, want %s", got, want)
	}
}

// Scheduled task runs that run nowhere are kept out of Not running too, in
// a folded section of their own after it that only shows when there is
// one, with the same row and buttons.
func TestScheduledTaskRunsAreKeptOutOfNotRunning(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<details class="sect" id="sect-past-scheduled" hidden>`,
		`<summary><h2>Scheduled task runs, not running</h2><span class="n" id="past-scheduled-count">0</span></summary>`,
		`<div class="rows" id="past-scheduled"></div>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	if strings.Index(index, `id="sect-past-scheduled"`) < strings.Index(index, `id="sect-past"`) {
		t.Error("the runs that are not running come after Not running")
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`var past = allPast.filter(function (p) { return !p.scheduledTask; });`,
		`var pastScheduled = allPast.filter(function (p) { return !!p.scheduledTask; });`,
		`show($("#sect-past-scheduled"), pastScheduled.length > 0);`,
		`sync($("#past-scheduled"), pastScheduled, function (p) { return p.id; },`,
		`onAction($("#past-scheduled"), onPastAction);`,
		// With only runs not running, Not running does not claim nothing.
		`"Only scheduled task runs are not running."`,
		`$$("#past [data-when], #past-scheduled [data-when]")`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
}

// Claude Desktop scheduled task runs are listed apart from the running
// sessions, in a section of their own that starts folded and only shows
// when there is a run, and a run never gets a Babysit button nor counts
// as something to press it on.
func TestScheduledTaskRunsAreListedApart(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<details class="sect" id="sect-scheduled" hidden>`,
		`<summary><h2>Scheduled task runs</h2><span class="n" id="scheduled-count">0</span></summary>`,
		`<div class="rows" id="scheduled"></div>`,
		`<span class="tag sched" data-f="sched" hidden>Scheduled task</span>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	if strings.Index(index, `id="sect-scheduled"`) < strings.Index(index, `id="sect-running"`) {
		t.Error("the scheduled task runs come after the running sessions")
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`sync($("#scheduled"), scheduled, function (s) { return s.id; },`,
		`show(f(node, "sched"), !!s.scheduledTask);`,
		// Only the Babysit button goes: a run living as a background copy
		// keeps Stop and Copy attach.
		`show(el(node, "acts"), !!s.actionable && (canBabysit(s) || !!s.canStop || !!s.attachCmd || !!s.sshAttachCmd));`,
		`show(node.querySelector('[data-act="babysit"]'), canBabysit(s));`,
		// With only runs running, the Running section does not claim
		// nothing is running.
		`"Only scheduled task runs are running."`,
		// A run's row answers its buttons like a Running row does.
		`onAction($("#sessions"), onSessionAction);`,
		`onAction($("#scheduled"), onSessionAction);`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	script := "(function () {\n" + jsFunction(t, app, "canBabysit") + jsFunction(t, app, "heroSteps") +
		`console.log(JSON.stringify([canBabysit({actionable: true}), canBabysit({actionable: true, scheduledTask: true})]));` + "\n" +
		`console.log(JSON.stringify(heroSteps({env: {}, sessions: [{actionable: true, scheduledTask: true}]}).next));` + "\n" +
		"})();\n"
	want := []string{
		`[true,false]`,
		`["Start a Claude Code session, then press ",{"b":"Babysit"}," on it here."]`,
	}
	got := runNode(t, script)
	if len(got) != len(want) {
		t.Fatalf("want %d lines from node, got %q", len(want), got)
	}
	for i, w := range want {
		if got[i] != w {
			t.Errorf("line %d: got %s, want %s", i, got[i], w)
		}
	}
}

// On a machine with no display the header has a New session button. Its
// dialog takes a folder, and when Claude Code does not trust it yet asks
// whether to trust it, in Claude Code's own terms, before trying again
// with the person's yes.
func TestTheNewSessionDialog(t *testing.T) {
	index := readUI(t, "ui/index.html")
	for _, want := range []string{
		`<button class="b primary" id="open-start" aria-haspopup="dialog" hidden>New session</button>`,
		`<dialog class="dlg" id="dlg-start" aria-labelledby="dlg-start-h">`,
		`<h2 id="dlg-start-h">New session</h2>`,
		// A path is typed as it is: no capitals or corrections added.
		`<label class="field" for="start-path"><span>Folder</span><input id="start-path" type="text" spellcheck="false" autocomplete="off" autocapitalize="off" autocorrect="off" aria-describedby="start-err" placeholder="/home/you/project"></label>`,
		`<p class="line warn" data-f="starterr" id="start-err" role="alert" hidden></p>`,
		`<p class="line" data-f="trustq" id="start-trustq" role="alert" tabindex="-1" hidden></p>`,
		`<button class="b primary" data-act="go" aria-describedby="start-trustq">Start</button>`,
	} {
		if !strings.Contains(index, want) {
			t.Errorf("index.html does not contain %s", want)
		}
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`show($("#open-start"), !!(view.env && view.env.headless));`,
		`postJSON("/api/start", { path: path, trust: trust })`,
		`onDialog($("#dlg-start"), doStart);`,
		`$("#open-start").addEventListener("click", openStart);`,
		// The yes on the trust step is for the folder the question named,
		// whatever the field says by then.
		`var path = trust ? state.startPath : $("#start-path").value.trim();`,
		`if (step === "trust") { state.startPath = path; }`,
		// Reopening the dialog wakes its button, and an answer to an older
		// request or to a closed dialog is not shown in it.
		`go.classList.remove("busy");
    go.disabled = loggedOut;`,
		`if (!startAnswerFits(seq, state.startSeq, dialog.open)) {`,
		// A held Enter starts one request, and only from the folder step;
		// the trust step takes the focus to its question, not its button,
		// so a key still held cannot answer it.
		`if (!event.repeat && state.startStep === "path") { doStart(); }`,
		`if (step === "path") { $("#start-path").focus(); } else { f(dialog, "trustq").focus(); }`,
		// The field waits with the button, so the folder shown is the one sent.
		`$("#start-path").disabled = true;`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fn := "function startStepFor(status, body) {" + between(t, app, "function startStepFor(status, body) {", "\n  }") + "\n}"
	script := fn + `
console.log([
  startStepFor(200, { ok: true, message: "Started" }),
  startStepFor(409, { ok: false, needsTrust: true, message: "Trust this folder?" }),
  startStepFor(409, { ok: false, message: "There is no folder at /x." }),
  startStepFor(400, null),
  startStepFor(0, null)
].join(" "));`
	out, err := exec.Command(node, "-e", script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "done trust path path path" {
		t.Fatalf("startStepFor gave %q", got)
	}
	fits := "function startAnswerFits(seq, latest, open) {" + between(t, app, "function startAnswerFits(seq, latest, open) {", "\n  }") + "\n}"
	out, err = exec.Command(node, "-e", fits+`
console.log([startAnswerFits(3, 3, true), startAnswerFits(2, 3, true), startAnswerFits(3, 3, false)].join(" "));`).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "true false false" {
		t.Fatalf("startAnswerFits gave %q", got)
	}
}

// Start's refusal while Claude Code is not logged in is the page's own note,
// so the dialog and the note say the same thing.
func TestTheLoginRefusalIsThePagesNote(t *testing.T) {
	index := readUI(t, "ui/index.html")
	note := strings.ReplaceAll(strings.ReplaceAll(supervise.StartNotLoggedIn, "`claude auth login`", `<code class="mono">claude auth login</code>`), "\n", "")
	if !strings.Contains(index, `<p class="info warn" id="login-note" hidden>`+note+`</p>`) {
		t.Fatalf("the page's note is not %q", supervise.StartNotLoggedIn)
	}
}

// A babysat session found frozen in an app says so on its card, in place
// of where it is watched.
func TestTheCardSaysNotResponding(t *testing.T) {
	app := readUI(t, "ui/app.js")
	script := "(function () {\n" +
		`var HOST_PHRASE = { terminal: "a terminal window" }; var state = {};` + "\n" +
		jsFunction(t, app, "phrase") + jsFunction(t, app, "stateLines") +
		`console.log(JSON.stringify(stateLines({ state: "watching", host: "terminal", notResponding: true })));` + "\n" +
		`console.log(JSON.stringify(stateLines({ state: "watching", host: "terminal" })));` + "\n" +
		"})();\n"
	got := runNode(t, script)
	want := []string{
		`["Not responding in a terminal window: busy waiting on the model for 20 minutes"]`,
		`["Watching in a terminal window"]`,
	}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Fatalf("got %q, want %q", got, want)
	}
	// The card says the wait the engine uses.
	if !strings.Contains(app, "for "+strconv.Itoa(int(supervise.FrozenAfter/time.Minute))+" minutes") {
		t.Fatalf("app.js does not say %v", supervise.FrozenAfter)
	}
}

// A card whose folder Claude Code does not trust offers Allow rescue, when
// it is stuck there or would be if its app closed. The button posts the
// folder to /api/trust, and on a stuck card it comes first, before Try again.
// The check is run as the page runs it, when node is there to run it.
func TestAllowRescueOnlyWhereTheFolderIsNotTrusted(t *testing.T) {
	index := readUI(t, "ui/index.html")
	if want := `<button class="b primary" data-act="trust" hidden>Allow rescue</button>`; !strings.Contains(index, want) {
		t.Errorf("index.html does not contain %s", want)
	}
	app := readUI(t, "ui/app.js")
	for _, want := range []string{
		`show(node.querySelector('[data-act="trust"]'), allowRescue(w));`,
		// Try again stays, as ccbabysitter retry does, behind Allow rescue.
		`show(node.querySelector('[data-act="resume"]'), w.state === "stuck");`,
		`node.querySelector('[data-act="resume"]').classList.toggle("primary", !stuckOnTrust(w));`,
		`send("POST", "/api/trust", { path: w.cwd })`,
	} {
		if !strings.Contains(app, want) {
			t.Errorf("app.js does not contain %s", want)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	fns := "function stuckOnTrust(w) {" + between(t, app, "function stuckOnTrust(w) {", "\n  }") + "\n}\n" +
		"function allowRescue(w) {" + between(t, app, "function allowRescue(w) {", "\n  }") + "\n}\n"
	warning, _ := json.Marshal(supervise.UntrustedWarning("/srv/shop-api"))
	home, _ := json.Marshal(supervise.FallbackHome)
	cases := []struct {
		watch string
		want  bool
	}{
		{`{state: "stuck", pauseReason: "` + supervise.UntrustedPause + `: Workspace not trusted"}`, true},
		{`{state: "watching", fallbackWarning: ` + string(warning) + `}`, true},
		{`{state: "watching", fallbackWarning: ` + string(home) + `}`, false},
		{`{state: "stuck", pauseReason: "three starts failed in five minutes"}`, false},
		{`{state: "stuck"}`, false},
		{`{state: "watching", pauseReason: "` + supervise.UntrustedPause + `: x"}`, false},
	}
	var script strings.Builder
	script.WriteString(fns)
	for _, c := range cases {
		fmt.Fprintf(&script, "console.log(allowRescue(%s));\n", c.watch)
	}
	out, err := exec.Command(node, "-e", script.String()).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	got := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(got) != len(cases) {
		t.Fatalf("want %d lines from node, got %q", len(cases), out)
	}
	for i, c := range cases {
		if got[i] != strconv.FormatBool(c.want) {
			t.Errorf("allowRescue(%s) = %s, want %v", c.watch, got[i], c.want)
		}
	}
}

// The page reads the event stream itself, from a fetch body that arrives
// in pieces cut anywhere: each frame is handed on whole, with its event
// name and its data lines joined, and a comment frame is skipped.
func TestThePageReadsTheEventStream(t *testing.T) {
	app := readUI(t, "ui/app.js")
	script := "(function () {\n" + jsFunction(t, app, "frameOf") + jsFunction(t, app, "readFrames") +
		`var parts = ["event: view\ndata: {\"a\"", ":1}\n\n: ping\n", "\nevent: activity\ndata: x\n\nevent: view\ndata: [1,\ndata: 2]\n\n", "data: plain\n\nevent: view\ndata: cut"];` + "\n" +
		`var enc = new TextEncoder();` + "\n" +
		`var body = {getReader: function () { return {read: function () { var p = parts.shift(); return Promise.resolve(p === undefined ? {done: true} : {done: false, value: enc.encode(p)}); }}; }};` + "\n" +
		`var got = [];` + "\n" +
		`readFrames(body, function (f) { got.push([f.event, f.text]); }).then(function () { console.log(JSON.stringify(got)); });` + "\n" +
		"}());\n"
	got := runNode(t, script)
	want := `[["view","{\"a\":1}"],["activity","x"],["view","[1,\n2]"],["message","plain"]]`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("frames %q, want %s", got, want)
	}
}

// The page takes the token out of the address it was opened on and out of
// its history entry, swaps it for what to keep, sending the key it already
// keeps, and keeps the answer. A token the server does not take leaves the
// kept key alone, and a server that does not answer leaves the token in
// the address for a reload. Every request then carries the kept key in a header.
func TestThePageKeepsTheKeyFromTheAddress(t *testing.T) {
	app := readUI(t, "ui/app.js")
	store := "  var KEY_STORE" + between(t, app, "  var KEY_STORE", "\n") + "\n"
	fns := store + jsFunction(t, app, "storedKey") + jsFunction(t, app, "keepKey") + jsFunction(t, app, "call") +
		jsFunction(t, app, "addressToken") + jsFunction(t, app, "dropToken") + jsFunction(t, app, "takeKey")
	run := func(search string, answer string) string {
		return "(function () {\n" +
			`var stored = {"ccb.key": "OLD"}; var sent = []; var replaced = [];` + "\n" +
			`var window = {location: {search: ` + strconv.Quote(search) + `, pathname: "/", hash: "#h"},` + "\n" +
			`  history: {replaceState: function (a, b, url) { replaced.push(url); }},` + "\n" +
			`  localStorage: {getItem: function (k) { return stored[k] || null; }, setItem: function (k, v) { stored[k] = v; }}};` + "\n" +
			`function fetch(url, opts) { sent.push([opts.method, url, opts.body, opts.headers.Authorization, opts.headers["Content-Type"]]); var a = ` + answer + `; if (!a) { return Promise.reject(new Error("down")); } return Promise.resolve({ok: a.status === 200, status: a.status, json: function () { return Promise.resolve(a.body); }}); }` + "\n" +
			fns +
			`takeKey().then(function () { console.log(JSON.stringify([stored["ccb.key"], replaced, sent])); });` + "\n" +
			"}());\n"
	}
	for _, c := range []struct{ search, answer, want string }{
		{"?token=KEY&x=1", `{status: 200, body: {ok: true, key: "NEW"}}`,
			`["NEW",["/?x=1#h"],[["POST","/api/key","{\"token\":\"KEY\"}","Bearer OLD","application/json"]]]`},
		{"?token=BAD", `{status: 401, body: {ok: false, message: "no"}}`,
			`["OLD",["/#h"],[["POST","/api/key","{\"token\":\"BAD\"}","Bearer OLD","application/json"]]]`},
		{"?token=KEY", `null`,
			`["OLD",[],[["POST","/api/key","{\"token\":\"KEY\"}","Bearer OLD","application/json"]]]`},
		{"?x=1", `{status: 500, body: null}`, `["OLD",[],[]]`},
		{"", `{status: 500, body: null}`, `["OLD",[],[]]`},
	} {
		got := runNode(t, run(c.search, c.answer))
		if len(got) != 1 || got[0] != c.want {
			t.Errorf("%q: %q, want %s", c.search, got, c.want)
		}
	}

	// call adds the kept key to the caller's headers without changing the
	// caller's own object, and adds nothing when no key is kept.
	script := "(function () {\n" +
		`var stored = {}; var sent = [];` + "\n" +
		`var window = {localStorage: {getItem: function (k) { return stored[k] || null; }, setItem: function (k, v) { stored[k] = v; }}};` + "\n" +
		`function fetch(url, opts) { sent.push(opts); return Promise.resolve(null); }` + "\n" +
		fns +
		`var init = {method: "PUT", headers: {"Content-Type": "application/json"}};` + "\n" +
		`call("/a", init); stored["ccb.key"] = "K"; call("/b", init); call("/c");` + "\n" +
		`console.log(JSON.stringify([sent, init]));` + "\n" +
		"}());\n"
	got := runNode(t, script)
	want := `[[{"method":"PUT","headers":{"Content-Type":"application/json"}},{"method":"PUT","headers":{"Content-Type":"application/json","Authorization":"Bearer K"}},{"headers":{"Authorization":"Bearer K"}}],{"method":"PUT","headers":{"Content-Type":"application/json"}}]`
	if len(got) != 1 || got[0] != want {
		t.Fatalf("call sent %q, want %s", got, want)
	}
}
