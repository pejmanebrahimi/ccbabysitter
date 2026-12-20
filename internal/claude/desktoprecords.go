package claude

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// DesktopSessionsDir is the folder where Claude Desktop keeps a record of
// each of its Claude Code sessions, or "" where that is not known. Only
// the macOS place has been checked, so every other system gets "".
func DesktopSessionsDir() string {
	if runtime.GOOS != "darwin" {
		return ""
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Library", "Application Support", "Claude", "claude-code-sessions")
}

// desktopRecord is the part of a Claude Desktop session record that is
// read: the Claude Code session it belongs to and whether it is archived.
// It is Desktop's own format, not a documented one.
type desktopRecord struct {
	CLISessionID string `json:"cliSessionId"`
	IsArchived   *bool  `json:"isArchived"`
}

// maxDesktopRecord is the largest record file read. Records seen are well
// under 1 MiB; a larger file is not taken for one.
const maxDesktopRecord = 4 << 20

// DesktopArchived reports whether Claude Desktop's record for the Claude
// Code session id says it is archived. The records are the .json files two
// folders down in dir (one folder for the account, one for the
// organization), and ids are compared without regard to case. known is
// false whenever no record says either way: dir is "" or cannot be read, no
// record names id, or every record that does leaves isArchived out. A
// record that says archived is enough. Short of that, a file that cannot be
// read or parsed, or is too large, makes the answer unknown, since it might
// be the record. The files are only read.
func DesktopArchived(dir, id string) (archived, known bool) {
	if dir == "" || id == "" {
		return false, false
	}
	files, err := filepath.Glob(filepath.Join(dir, "*", "*", "*.json"))
	if err != nil {
		return false, false
	}
	lower := []byte(strings.ToLower(id))
	doubt := false
	for _, f := range files {
		if fi, err := os.Stat(f); err != nil || fi.Size() > maxDesktopRecord {
			doubt = true
			continue
		}
		data, err := os.ReadFile(f)
		if err != nil {
			doubt = true
			continue
		}
		// A record can be large, and only one naming id is parsed.
		if !bytes.Contains(bytes.ToLower(data), lower) {
			continue
		}
		var r desktopRecord
		if json.Unmarshal(data, &r) != nil {
			doubt = true
			continue
		}
		if !strings.EqualFold(r.CLISessionID, id) || r.IsArchived == nil {
			continue
		}
		if *r.IsArchived {
			return true, true
		}
		archived, known = false, true
	}
	if doubt {
		return false, false
	}
	return archived, known
}
