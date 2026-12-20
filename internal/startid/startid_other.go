//go:build !linux

package startid

// of gives no name here: only Linux has been given one.
func of(int) (string, bool) { return "", false }
