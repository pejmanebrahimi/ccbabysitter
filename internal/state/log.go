package state

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Entry is one line of the activity feed and the rolling log.
type Entry struct {
	Time      time.Time `json:"time"`
	Level     string    `json:"level"`
	Session   string    `json:"session,omitempty"`
	Automatic bool      `json:"automatic"`
	Reason    string    `json:"reason,omitempty"`
	Message   string    `json:"message"`
}

// Log appends to log.txt (rolling at maxBytes, keeping the newest half) and
// keeps the last 500 entries in memory as the activity feed. The feed is
// also kept in activity.jsonl, one entry a line, so it starts where it left
// off after a restart. Subscribers receive every entry written after they
// subscribe.
type Log struct {
	path     string
	feedPath string
	// feedLines is how many lines activity.jsonl holds, so it can be cut
	// back to the newest activityKept once it reaches twice that.
	feedLines int
	maxBytes  int64
	mu        sync.Mutex
	ring      []Entry
	subs      map[int]chan Entry
	nextSub   int
}

// activityKept is how many entries the activity feed keeps.
const activityKept = 500

// NewLog opens (creating if needed) log.txt inside dir.
func NewLog(dir string) (*Log, error) {
	if err := EnsureDir(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "log.txt")
	// A log left behind by an earlier build may be readable by other
	// accounts on the machine; it holds session names and working
	// directories, so it is tightened here rather than only on creation.
	_ = os.Chmod(path, fileMode)
	l := &Log{path: path, feedPath: filepath.Join(dir, "activity.jsonl"), maxBytes: 1 << 20, subs: map[int]chan Entry{}}
	_ = os.Chmod(l.feedPath, fileMode)
	if _, err := os.Stat(l.feedPath); errors.Is(err, os.ErrNotExist) {
		// A version before this one kept Activity in memory only; its
		// history is in log.txt, which is read once to start the file.
		l.ring = readLegacyLog(path)
		l.feedLines = 2 * activityKept // the next entry writes the file out
	} else {
		l.ring, l.feedLines = readFeed(l.feedPath)
	}
	return l, nil
}

// legacyLine is a line of log.txt: the time, the level padded to five, and
// the rest, which may end with the automatic reason.
var legacyLine = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2} \d{2}:\d{2}:\d{2}) (\S+) +(.*)$`)

// readLegacyLog reads the newest activityKept entries Activity showed back
// from log.txt, for the first start of a version that keeps them in
// activity.jsonl. A line names its session as "SESSION: " in front of the
// message, but a message can hold ": " too, so the session is left in the
// message. A missing or unreadable file gives none.
func readLegacyLog(path string) []Entry {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []Entry
	for _, line := range strings.Split(string(data), "\n") {
		m := legacyLine.FindStringSubmatch(line)
		if m == nil || m[2] == "DEBUG" {
			continue
		}
		at, err := time.ParseInLocation("2006-01-02 15:04:05", m[1], time.Local)
		if err != nil {
			continue
		}
		e := Entry{Time: at, Level: m[2], Message: m[3]}
		if i := strings.LastIndex(e.Message, " [automatic: "); i >= 0 && strings.HasSuffix(e.Message, "]") {
			e.Automatic = true
			e.Reason = e.Message[i+len(" [automatic: ") : len(e.Message)-1]
			e.Message = e.Message[:i]
		}
		out = append(out, e)
	}
	if len(out) > activityKept {
		out = out[len(out)-activityKept:]
	}
	return out
}

// readFeed reads back the newest activityKept entries of activity.jsonl and
// how many lines it holds. A missing file, or lines that cannot be read,
// only give fewer entries: they never stop a start.
func readFeed(path string) ([]Entry, int) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, 0
	}
	var out []Entry
	lines := 0
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 64*1024), 1<<20)
	for sc.Scan() {
		lines++
		var e Entry
		if json.Unmarshal(sc.Bytes(), &e) != nil || e.Time.IsZero() {
			continue
		}
		out = append(out, e)
	}
	// A line too long to read stops the scan: what came before is kept,
	// and the next entry writes the file out afresh from memory.
	if sc.Err() != nil {
		lines = 2 * activityKept
	}
	if len(out) > activityKept {
		out = out[len(out)-activityKept:]
	}
	return out, lines
}

// keepFeed appends e to activity.jsonl, and once the file holds twice
// activityKept lines, writes it again with the entries in memory only.
// Losing it only means Activity starts emptier after a restart.
func (l *Log) keepFeed(e Entry) {
	b, err := json.Marshal(e)
	if err != nil {
		return
	}
	if l.feedLines+1 >= 2*activityKept {
		var buf bytes.Buffer
		for _, r := range l.ring {
			if rb, err := json.Marshal(r); err == nil {
				buf.Write(rb)
				buf.WriteByte('\n')
			}
		}
		// Written beside it and renamed over it, so a crash part way never
		// leaves the history empty.
		tmp := l.feedPath + ".tmp"
		if os.WriteFile(tmp, buf.Bytes(), fileMode) == nil && os.Rename(tmp, l.feedPath) == nil {
			l.feedLines = len(l.ring)
		} else {
			_ = os.Remove(tmp)
		}
		return
	}
	f, err := os.OpenFile(l.feedPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, fileMode)
	if err != nil {
		return
	}
	_, _ = f.Write(append(b, '\n'))
	_ = f.Close()
	l.feedLines++
}

// Info records a routine message.
func (l *Log) Info(session, msg string) {
	l.write(Entry{Level: "INFO", Session: session, Message: msg})
}

// Debug records a line for whoever reads log.txt to find out what
// happened, and nothing a person using the page can act on: Activity and
// its subscribers never see it.
func (l *Log) Debug(session, msg string) {
	l.write(Entry{Level: "DEBUG", Session: session, Message: msg})
}

// Error records a failure.
func (l *Log) Error(session, msg string) {
	l.write(Entry{Level: "ERROR", Session: session, Message: msg})
}

// Auto records an action CC Babysitter took on its own, with the reason it took it.
func (l *Log) Auto(session, reason, msg string) {
	l.write(Entry{Level: "INFO", Session: session, Automatic: true, Reason: reason, Message: msg})
}

func (l *Log) write(e Entry) {
	e.Time = time.Now()
	line := fmt.Sprintf("%s %-5s %s%s%s", e.Time.Format("2006-01-02 15:04:05"), e.Level, tag(e), e.Message, reason(e))

	l.mu.Lock()
	f, err := os.OpenFile(l.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, fileMode)
	if err == nil {
		_, _ = f.WriteString(strings.ReplaceAll(line, "\n", " | ") + "\n")
		_ = f.Close()
		if fi, err := os.Stat(l.path); err == nil && fi.Size() > l.maxBytes {
			if data, err := os.ReadFile(l.path); err == nil {
				lines := strings.Split(string(data), "\n")
				_ = os.WriteFile(l.path, []byte(strings.Join(lines[len(lines)/2:], "\n")), fileMode)
			}
		}
	}
	if e.Level == "DEBUG" {
		l.mu.Unlock()
		return
	}
	l.ring = append(l.ring, e)
	if len(l.ring) > activityKept {
		l.ring = l.ring[len(l.ring)-activityKept:]
	}
	l.keepFeed(e)
	subs := make([]chan Entry, 0, len(l.subs))
	for _, c := range l.subs {
		subs = append(subs, c)
	}
	l.mu.Unlock()

	for _, c := range subs {
		select {
		case c <- e:
		default:
		}
	}
}

func tag(e Entry) string {
	if e.Session == "" {
		return ""
	}
	return e.Session + ": "
}

func reason(e Entry) string {
	if !e.Automatic {
		return ""
	}
	return " [automatic: " + e.Reason + "]"
}

// Recent returns up to n newest entries, oldest first, optionally filtered by session.
func (l *Log) Recent(n int, session string) []Entry {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []Entry
	for i := len(l.ring) - 1; i >= 0 && len(out) < n; i-- {
		if session == "" || l.ring[i].Session == session {
			out = append(out, l.ring[i])
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

// Subscribe returns a channel that receives every entry written from now on,
// and a cancel function to stop receiving. The writer never blocks on a slow
// or abandoned subscriber.
func (l *Log) Subscribe() (<-chan Entry, func()) {
	l.mu.Lock()
	id := l.nextSub
	l.nextSub++
	c := make(chan Entry, 64)
	l.subs[id] = c
	l.mu.Unlock()
	return c, func() { l.mu.Lock(); delete(l.subs, id); l.mu.Unlock() }
}
