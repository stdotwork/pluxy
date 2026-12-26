package procmem

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

const readTimeout = 2 * time.Second

func read(pids []int, out map[int]int64) {
	list := make([]string, len(pids))
	for i, pid := range pids {
		list[i] = strconv.Itoa(pid)
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	raw, _ := exec.CommandContext(ctx, "/bin/ps", "-o", "pid=,rss=", "-p", strings.Join(list, ",")).Output()
	for line := range strings.Lines(string(raw)) {
		fields := strings.Fields(line)
		if len(fields) != 2 {
			continue
		}
		pid, pidErr := strconv.Atoi(fields[0])
		kib, err := strconv.ParseInt(fields[1], 10, 64)
		if pidErr == nil && err == nil && kib > 0 {
			out[pid] = kib << 10
		}
	}
}
