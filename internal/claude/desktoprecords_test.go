package claude

import (
	"os"
	"path/filepath"
	"testing"
)

func writeRecord(t *testing.T, dir, name, body string) {
	t.Helper()
	sub := filepath.Join(dir, "acct", "org")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(sub, name), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopArchived(t *testing.T) {
	dir := t.TempDir()
	writeRecord(t, dir, "local_a.json", `{"sessionId":"local_a","cliSessionId":"aaaa-1","isArchived":true,"title":"x"}`)
	writeRecord(t, dir, "local_b.json", `{"sessionId":"local_b","cliSessionId":"bbbb-2","isArchived":false}`)
	writeRecord(t, dir, "local_c.json", `{"sessionId":"local_c","cliSessionId":"cccc-3"}`)
	writeRecord(t, dir, "local_d.json", `not json`)
	writeRecord(t, dir, "notes.txt", `{"cliSessionId":"eeee-5","isArchived":true}`)

	for _, tc := range []struct {
		id              string
		archived, known bool
	}{
		{"aaaa-1", true, true},
		{"bbbb-2", false, true},
		{"cccc-3", false, false}, // a record that does not say
		{"dddd-4", false, false}, // no record
		{"eeee-5", false, false}, // not a record file
	} {
		archived, known := DesktopArchived(dir, tc.id)
		if archived != tc.archived || known != tc.known {
			t.Errorf("DesktopArchived(%s) = %v, %v; want %v, %v", tc.id, archived, known, tc.archived, tc.known)
		}
	}
}

func TestDesktopArchivedUnknownWithoutAFolder(t *testing.T) {
	if archived, known := DesktopArchived("", "aaaa-1"); archived || known {
		t.Errorf("no folder = %v, %v; want false, false", archived, known)
	}
	if archived, known := DesktopArchived(filepath.Join(t.TempDir(), "missing"), "aaaa-1"); archived || known {
		t.Errorf("missing folder = %v, %v; want false, false", archived, known)
	}
}

func TestDesktopArchivedIgnoresCaseAndReadsOn(t *testing.T) {
	dir := t.TempDir()
	// A record that leaves the flag out does not hide a later one that
	// says archived.
	writeRecord(t, dir, "local_1.json", `{"cliSessionId":"abcd-1"}`)
	writeRecord(t, dir, "local_2.json", `{"cliSessionId":"ABCD-1","isArchived":true}`)
	if archived, known := DesktopArchived(dir, "abcd-1"); !archived || !known {
		t.Errorf("DesktopArchived = %v, %v; want true, true", archived, known)
	}
}

func TestDesktopArchivedUnknownWhenARecordNamingItCannotBeParsed(t *testing.T) {
	dir := t.TempDir()
	writeRecord(t, dir, "local_1.json", `{"cliSessionId":"ffff-6","isArchived":false`)
	if archived, known := DesktopArchived(dir, "ffff-6"); archived || known {
		t.Errorf("a broken record naming the id = %v, %v; want false, false", archived, known)
	}
	// Unknown also when another record says not archived: the broken one
	// might be the one that counts.
	writeRecord(t, dir, "local_2.json", `{"cliSessionId":"ffff-6","isArchived":false}`)
	if archived, known := DesktopArchived(dir, "ffff-6"); archived || known {
		t.Errorf("with a broken record beside it = %v, %v; want false, false", archived, known)
	}
}

func TestDesktopDeleted(t *testing.T) {
	dir := t.TempDir()
	writeRecord(t, dir, "deleted_aaaa-1", "1793820991759")
	writeRecord(t, dir, "local_b.json", `{"cliSessionId":"bbbb-2","isArchived":false}`)
	writeRecord(t, dir, "deleted_bbbb-2", "1793820991759")
	writeRecord(t, dir, "local_c.json", `{"cliSessionId":"cccc-3"}`)
	for _, tc := range []struct {
		id   string
		want bool
	}{
		{"aaaa-1", true},
		{"AAAA-1", true},
		{"bbbb-2", false}, // a record beside the marker: it is there again
		{"cccc-3", false},
		{"dddd-4", false}, // neither a record nor a marker says nothing
		{"*", false},      // never a pattern
		{"", false},
	} {
		if got := DesktopDeleted(dir, tc.id); got != tc.want {
			t.Errorf("DesktopDeleted(%q) = %v, want %v", tc.id, got, tc.want)
		}
	}
	if DesktopDeleted("", "aaaa-1") || DesktopDeleted(filepath.Join(dir, "missing"), "aaaa-1") {
		t.Error("without a folder nothing is known to be deleted")
	}

	// A record that names the id and cannot be parsed might be the one that
	// counts, so the marker is not trusted beside it.
	writeRecord(t, dir, "local_e.json", `{"cliSessionId":"aaaa-1"`)
	if DesktopDeleted(dir, "aaaa-1") {
		t.Error("with a broken record naming the id the marker must not count")
	}
}
