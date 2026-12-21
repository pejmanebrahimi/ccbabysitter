package main

import (
	"fmt"
	"io"
	"os"
	"runtime"
	"strings"
)

// kangarooGrid is the page's calm kangaroo with the baby beside her, from
// internal/web/ui/art.js: one character per pixel, a dot for nothing.
var kangarooGrid = []string{
	"........o.o.....",
	".......obobo....",
	".......obobo....",
	"......obbbboo...",
	"......obbpbbbo..",
	".......obbbbo...",
	".......obboo....",
	"......obbbbo....",
	".....obbllbo....",
	".....obllbbo.HH.",
	"....obbllbo.HSSH",
	"ooooobbllbo..SS.",
	"bbbbbbbbbbo.CCCC",
	"oooobbbbbbo..CC.",
	"....oooooo..S..S",
	"................",
}

// kangarooColours are the page's colours for the grid's pixels, as the
// closest of a terminal's 256. The outline and the baby's hair take the
// page's lighter brown, since the darker ones vanish on a dark background.
var kangarooColours = map[byte]int{
	'o': 94, 'b': 173, 'l': 223, 'p': 16, 'H': 94, 'S': 223, 'C': 152,
}

// kangaroo draws the grid two pixel rows to a line, with half blocks: the
// upper half in the text's colour and the lower in its background, or the
// half there is when the other is nothing.
func kangaroo() string {
	const (
		upper = string(rune(0x2580))
		lower = string(rune(0x2584))
	)
	var b strings.Builder
	for y := 0; y < len(kangarooGrid); y += 2 {
		top, bottom := kangarooGrid[y], kangarooGrid[y+1]
		width := max(len(strings.TrimRight(top, ".")), len(strings.TrimRight(bottom, ".")))
		b.WriteString("  ")
		for x := 0; x < width; x++ {
			up, hasUp := kangarooColours[top[x]]
			down, hasDown := kangarooColours[bottom[x]]
			switch {
			case hasUp && hasDown:
				fmt.Fprintf(&b, "\x1b[38;5;%d;48;5;%dm%s\x1b[0m", up, down, upper)
			case hasUp:
				fmt.Fprintf(&b, "\x1b[38;5;%dm%s\x1b[0m", up, upper)
			case hasDown:
				fmt.Fprintf(&b, "\x1b[38;5;%dm%s\x1b[0m", down, lower)
			default:
				b.WriteByte(' ')
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// showsKangaroo reports whether a terminal can show the kangaroo: it has
// 256 colours and the block characters, and NO_COLOR does not turn colour
// off. On Windows that is Windows Terminal, since an older console may not
// have them.
func showsKangaroo(goos string, terminal bool, getenv func(string) string) bool {
	if !terminal || getenv("NO_COLOR") != "" {
		return false
	}
	if goos == "windows" {
		return getenv("WT_SESSION") != ""
	}
	// COLORTERM is inherited by a plainer terminal started from this one,
	// so what TERM rules out stays ruled out.
	term := getenv("TERM")
	if term == "" || term == "dumb" || term == "linux" || strings.HasPrefix(term, "vt") || (!strings.Contains(term, "256color") && getenv("COLORTERM") == "") {
		return false
	}
	locale := getenv("LC_ALL")
	if locale == "" {
		locale = getenv("LC_CTYPE")
	}
	if locale == "" {
		locale = getenv("LANG")
	}
	locale = strings.ToLower(locale)
	return strings.Contains(locale, "utf-8") || strings.Contains(locale, "utf8")
}

// greet draws the kangaroo above the start information when out is a
// terminal that can show her, and nothing otherwise.
func greet(out io.Writer) {
	f, ok := out.(*os.File)
	if ok && showsKangaroo(runtime.GOOS, isTerminal(f), os.Getenv) {
		withEscapes(f, func() { fmt.Fprint(out, kangaroo()) })
	}
}
