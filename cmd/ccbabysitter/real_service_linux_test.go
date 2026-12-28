//go:build linux

package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"ccbabysitter.dev/ccbabysitter/internal/procs"
	"ccbabysitter.dev/ccbabysitter/internal/state"
)

// The end-to-end test of the Linux service. It installs a real build of
// CC Babysitter as the systemd user service, restarts the user's service
// manager as root, and checks that the service comes back by itself and
// answers. It changes the machine's service setup and needs sudo without a
// password, so it runs only when CCB_E2E=1 is set and CCB_E2E_BIN names a
// ccbabysitter program built for this machine, on a machine meant for it.
// Everywhere else it skips.
//
// The program is copied into a folder of its own in the home folder, with
// its own state folder there (XDG_DATA_HOME, which the service is given
// too), so the machine's own state folder is not touched. At the end it
// uninstalls the service and removes that folder.
//
// Restarting the user manager ends every process the user manager started,
// but not a login session such as an ssh session. The test refuses to run
// as one of the user manager's own processes, such as from a terminal a
// desktop started, where the restart would end the test before it cleans
// up.
//
//	go test -c -o ccbabysitter.test ./cmd/ccbabysitter
//	CCB_E2E=1 CCB_E2E_BIN=/path/to/ccbabysitter ./ccbabysitter.test -test.run TestRealServiceRestart -test.v
func TestRealServiceRestart(t *testing.T) {
	if os.Getenv("CCB_E2E") != "1" {
		t.Skip("set CCB_E2E=1 to run the end-to-end test of the Linux service")
	}
	src := os.Getenv("CCB_E2E_BIN")
	if src == "" {
		t.Skip("set CCB_E2E_BIN to a ccbabysitter program to run the end-to-end test of the Linux service")
	}
	if !filepath.IsAbs(src) {
		t.Fatal("CCB_E2E_BIN must be an absolute path")
	}
	if err := exec.Command("sudo", "-n", "true").Run(); err != nil {
		t.Fatal("the test restarts the user manager with sudo, which must work without a password here:", err)
	}
	uid := strconv.Itoa(os.Getuid())
	if underUserManager(uid) {
		t.Fatal("this test runs under the user manager it restarts, which would end it; run it from a login such as an ssh session")
	}
	if serviceInstalled() {
		t.Fatal("a ccbabysitter service is already installed on this machine; uninstall it first")
	}
	// A copy that already runs would watch the same sessions as the
	// service the test installs.
	state.UseRealProcessChecks(procs.NewReal().Exists)
	if state.IsHeld(state.DefaultDir()) {
		t.Fatal("CC Babysitter is already running on this machine; quit it first")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	// In the home folder: install refuses a program in the temporary folder.
	root, err := os.MkdirTemp(home, ".ccbabysitter-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	// Kept when the service may still be installed, since the unit names
	// the program in it and its state folder says whether CC Babysitter
	// turned lingering on: uninstall run from there cleans up by hand.
	keep := false
	t.Cleanup(func() {
		if keep {
			t.Errorf("cleanup: kept %s; uninstall by hand with XDG_DATA_HOME=%s %s uninstall --yes", root, filepath.Join(root, "data"), filepath.Join(root, "ccbabysitter"))
			return
		}
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("cleanup: %v", err)
		}
	})
	bin := filepath.Join(root, "ccbabysitter")
	if err := copyProgram(src, bin); err != nil {
		t.Fatal(err)
	}
	env := append(os.Environ(), "XDG_DATA_HOME="+filepath.Join(root, "data"))
	keep = true
	t.Cleanup(func() {
		if code, out := runProgram(env, bin, "uninstall", "--yes"); code != 0 {
			t.Errorf("cleanup: uninstall = %d, so the service may be left installed:\n%s", code, out)
			return
		}
		if serviceInstalled() {
			t.Errorf("cleanup: uninstall left the service file in place")
			return
		}
		keep = false
	})

	if code, out := runProgram(env, bin, "install"); code != 0 {
		t.Fatalf("install = %d:\n%s", code, out)
	}
	before := waitForRestartedService(t, env, bin, 0)
	// On a machine with no display a new background session is babysat on
	// its own; the service the test installs leaves the machine's sessions
	// alone.
	if code, out := runProgram(env, bin, "settings", "auto-babysit", "off"); code != 0 {
		t.Fatalf("settings auto-babysit off = %d:\n%s", code, out)
	}

	if out, err := exec.Command("sudo", "-n", "systemctl", "restart", "user@"+uid+".service").CombinedOutput(); err != nil {
		t.Fatalf("restarting the user manager: %v\n%s", err, out)
	}
	after := waitForRestartedService(t, env, bin, before)
	t.Logf("the service came back after the user manager restarted: process %d, then %d", before, after)
}

// waitForRestartedService waits until the ccbabysitter service is active with a
// main process other than notPID, and status reaches it, and returns that
// process.
func waitForRestartedService(t *testing.T, env []string, bin string, notPID int) int {
	t.Helper()
	deadline := time.Now().Add(time.Minute)
	var last string
	for time.Now().Before(deadline) {
		pid, active := serviceMainPID()
		if active && pid != 0 && pid != notPID {
			code, out := runProgram(env, bin, "status")
			if code == 0 {
				return pid
			}
			last = fmt.Sprintf("process %d is active, but status = %d:\n%s", pid, code, out)
		} else {
			last = fmt.Sprintf("active: %v, process %d", active, pid)
		}
		time.Sleep(time.Second)
	}
	t.Fatalf("the service was not back and answering within a minute; last seen: %s", last)
	return 0
}

// serviceMainPID asks the user manager for the service's main process and
// whether it is active. A user manager that does not answer, or not within
// 10 seconds, as while it restarts, reads as not active.
func serviceMainPID() (int, bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "systemctl", "--user", "show", "ccbabysitter", "-p", "MainPID", "-p", "ActiveState").Output()
	if err != nil {
		return 0, false
	}
	var pid int
	var active bool
	for _, line := range strings.Split(string(out), "\n") {
		k, v, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch k {
		case "MainPID":
			pid, _ = strconv.Atoi(v)
		case "ActiveState":
			active = v == "active"
		}
	}
	return pid, active
}

// underUserManager reports whether this process runs under the user's
// service manager, user@UID.service, which its cgroup path names.
func underUserManager(uid string) bool {
	text, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return false
	}
	return strings.Contains(string(text), "/user@"+uid+".service/")
}

// runProgram runs the program with env and returns its exit code and its
// output, both streams together.
func runProgram(env []string, bin string, args ...string) (int, string) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), string(out)
		}
		return -1, fmt.Sprintf("%v\n%s", err, out)
	}
	return 0, string(out)
}

// copyProgram copies the program at src to dst, which can be run.
func copyProgram(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}
