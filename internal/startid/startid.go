// Package startid names a running process in a way that does not move with
// the wall clock, where the system allows it. On Linux that is the boot id
// together with the ticks since boot at which the process started, both of
// which a clock step after boot leaves alone. It only reads files, and has
// no dependencies, so the state package can use it directly.
package startid

import "strings"

// Of names the process pid as "BOOTID TICKS", and ok is false where the
// system gives no such name or it cannot be read.
func Of(pid int) (id string, ok bool) { return of(pid) }

// startTicks is field 22 of a /proc/PID/stat line of a running process, the ticks since boot at
// which the process started. The second field, the program's name, sits in
// parentheses and may itself hold spaces and parentheses, so the fields
// are counted from after the last closing one: field 3 is the first there.
func startTicks(stat string) (string, bool) {
	i := strings.LastIndexByte(stat, ')')
	if i < 0 {
		return "", false
	}
	f := strings.Fields(stat[i+1:])
	if len(f) < 20 {
		return "", false
	}
	// A process that has ended but not been reaped yet (Z), or is being
	// torn down (X), still has this file; it is not running.
	if f[0] == "Z" || f[0] == "X" {
		return "", false
	}
	t := f[19]
	for _, c := range t {
		if c < '0' || c > '9' {
			return "", false
		}
	}
	return t, t != ""
}
