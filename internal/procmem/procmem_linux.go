package procmem

import (
	"os"
	"strconv"
	"strings"

	"github.com/stdotwork/pluxy/internal/private"
)

func read(pids []int, out map[int]int64) {
	page := int64(os.Getpagesize())
	for _, pid := range pids {
		raw, err := private.ReadFile("/proc/" + strconv.Itoa(pid) + "/statm")
		if err != nil {
			continue
		}
		fields := strings.Fields(string(raw))
		if len(fields) < 2 {
			continue
		}
		if n, err := strconv.ParseInt(fields[1], 10, 64); err == nil && n > 0 {
			out[pid] = n * page
		}
	}
}
