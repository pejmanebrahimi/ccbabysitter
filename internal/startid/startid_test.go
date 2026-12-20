package startid

import (
	"os"
	"runtime"
	"strings"
	"testing"
)

func TestStartTicks(t *testing.T) {
	// A name with spaces and a closing parenthesis of its own.
	line := "4242 (my (odd) name) S 1 4242 4242 0 -1 4194560 100 0 0 0 1 2 0 0 20 0 1 0 987654 1000 10 18446744073709551615"
	if got, ok := startTicks(line); !ok || got != "987654" {
		t.Fatalf("startTicks = %q, %v; want 987654, true", got, ok)
	}
	zombie := strings.Replace(line, ") S ", ") Z ", 1)
	dead := strings.Replace(line, ") S ", ") X ", 1)
	for _, bad := range []string{zombie, dead, "", "4242 (x) S 1 2 3", "4242 no parens at all", "1 (x) S 1 1 1 0 -1 0 0 0 0 0 0 0 0 0 20 0 1 0 abc 1"} {
		if got, ok := startTicks(bad); ok {
			t.Errorf("startTicks(%q) = %q, true; want false", bad, got)
		}
	}
}

func TestOfThisProcess(t *testing.T) {
	id, ok := Of(os.Getpid())
	if runtime.GOOS != "linux" {
		if ok {
			t.Fatalf("Of = %q, true on %s; want nothing", id, runtime.GOOS)
		}
		return
	}
	if !ok || len(strings.Fields(id)) != 2 {
		t.Fatalf("Of = %q, %v; want a boot id and a tick count", id, ok)
	}
	boot, _ := os.ReadFile("/proc/sys/kernel/random/boot_id")
	stat, _ := os.ReadFile("/proc/self/stat")
	ticks, _ := startTicks(string(stat))
	if want := strings.TrimSpace(string(boot)) + " " + ticks; id != want {
		t.Fatalf("Of = %q, want %q from /proc", id, want)
	}
	if again, _ := Of(os.Getpid()); again != id {
		t.Fatalf("Of changed between two reads: %q then %q", id, again)
	}
}
