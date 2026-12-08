//go:build windows

// Package clock provides the monotonic nanosecond clock to give engine.Clock.
package clock

import (
	"fmt"
	"syscall"
	"unsafe"
)

var (
	kernel32 = syscall.NewLazyDLL("kernel32.dll")
	qpc      = kernel32.NewProc("QueryPerformanceCounter")
	qpf      = kernel32.NewProc("QueryPerformanceFrequency")
)

// Clock returns a monotonic nanosecond clock for engine.Clock: on Windows it reads QueryPerformanceCounter, much finer than Go's default there, so the overlay's system timings are not all zero; elsewhere it is Go's monotonic clock. It returns an error if the counter is unavailable. The clock it returns is for one goroutine at a time.
func Clock() (func() int64, error) {
	if err := qpc.Find(); err != nil {
		return nil, err
	}
	var freq int64
	if ok, _, errno := syscall.SyscallN(qpf.Addr(), uintptr(unsafe.Pointer(&freq))); ok == 0 || freq <= 0 {
		return nil, fmt.Errorf("render: QueryPerformanceFrequency failed (%v, frequency %d)", errno, freq)
	}
	addr := qpc.Addr()
	var c int64
	p := uintptr(unsafe.Pointer(&c))
	return func() int64 {
		syscall.SyscallN(addr, p)
		return c/freq*1e9 + c%freq*1e9/freq
	}, nil
}
