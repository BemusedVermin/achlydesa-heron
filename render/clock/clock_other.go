//go:build !windows

// Package clock provides the monotonic nanosecond clock to give engine.Clock.
package clock

import "time"

// Clock returns a monotonic nanosecond clock for engine.Clock: on Windows it reads QueryPerformanceCounter, much finer than Go's default there, so the overlay's system timings are not all zero; elsewhere it is Go's monotonic clock. It returns an error if the counter is unavailable. The clock it returns is for one goroutine at a time.
func Clock() (func() int64, error) {
	start := time.Now()
	return func() int64 { return int64(time.Since(start)) }, nil
}
