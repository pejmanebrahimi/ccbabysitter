package startid

import (
	"os"
	"strconv"
	"strings"
)

func of(pid int) (string, bool) {
	boot, err := os.ReadFile("/proc/sys/kernel/random/boot_id")
	if err != nil {
		return "", false
	}
	b := strings.TrimSpace(string(boot))
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil || b == "" {
		return "", false
	}
	ticks, ok := startTicks(string(stat))
	if !ok {
		return "", false
	}
	return b + " " + ticks, true
}
