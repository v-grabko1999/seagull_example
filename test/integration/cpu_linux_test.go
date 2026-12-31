package integration

import "syscall"

func init() {
	benchCPU = func() int64 {
		var r syscall.Rusage
		if syscall.Getrusage(syscall.RUSAGE_SELF, &r) != nil {
			return -1
		}
		return r.Utime.Nano() + r.Stime.Nano()
	}
}
