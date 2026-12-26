package procmem

import (
	"syscall"
	"unsafe"
)

const processQueryLimitedInformation = 0x1000

var getProcessMemoryInfo = syscall.NewLazyDLL("kernel32.dll").NewProc("K32GetProcessMemoryInfo")

type memoryCounters struct {
	size                  uint32
	pageFaults            uint32
	peakWorkingSet        uintptr
	workingSet            uintptr
	quotaPeakPagedPool    uintptr
	quotaPagedPool        uintptr
	quotaPeakNonPagedPool uintptr
	quotaNonPagedPool     uintptr
	pagefileUsage         uintptr
	peakPagefileUsage     uintptr
}

func read(pids []int, out map[int]int64) {
	for _, pid := range pids {
		process, err := syscall.OpenProcess(processQueryLimitedInformation, false, uint32(pid))
		if err != nil {
			continue
		}
		counters := memoryCounters{}
		counters.size = uint32(unsafe.Sizeof(counters))
		ok, _, _ := getProcessMemoryInfo.Call(uintptr(process), uintptr(unsafe.Pointer(&counters)), uintptr(counters.size))
		_ = syscall.CloseHandle(process)
		if ok != 0 && counters.workingSet > 0 {
			out[pid] = int64(counters.workingSet)
		}
	}
}
