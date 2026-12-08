//go:build windows

package hexspace

import (
	"syscall"
	"unsafe"
)

var (
	benchKernel32 = syscall.NewLazyDLL("kernel32.dll")
	benchQPC      = benchKernel32.NewProc("QueryPerformanceCounter")
	benchQPCFreq  = benchQPFrequency()
)

func benchQPFrequency() int64 {
	var f int64
	benchKernel32.NewProc("QueryPerformanceFrequency").Call(uintptr(unsafe.Pointer(&f)))
	return f
}

func benchNow() int64 {
	var c int64
	benchQPC.Call(uintptr(unsafe.Pointer(&c)))
	return c/benchQPCFreq*1e9 + c%benchQPCFreq*1e9/benchQPCFreq
}
