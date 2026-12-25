package procmem

func Resident(pids []int) map[int]int64 {
	out := map[int]int64{}
	if len(pids) > 0 {
		read(pids, out)
	}
	return out
}
