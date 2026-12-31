package measurement

import "syscall"

func init() {
	readCPU = func() int64 {
		var r syscall.Rusage
		if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
			return -1
		}
		return r.Utime.Nano() + r.Stime.Nano()
	}
}
