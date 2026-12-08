//go:build windows

package bench

import (
	"syscall"
	"unsafe"
)

var (
	stressKernel32 = syscall.NewLazyDLL("kernel32.dll")
	stressQPC      = stressKernel32.NewProc("QueryPerformanceCounter")
	stressQPCFreq  = stressQPFrequency()
)

func stressQPFrequency() int64 {
	var f int64
	stressKernel32.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&f)))
	return f
}

// stressNow returns a monotonic QueryPerformanceCounter reading in nanoseconds (Go's Windows clock is too coarse per tick).
func stressNow() int64 {
	var c int64
	stressQPC.Call(uintptr(unsafe.Pointer(&c)))
	return c/stressQPCFreq*1e9 + c%stressQPCFreq*1e9/stressQPCFreq
}
