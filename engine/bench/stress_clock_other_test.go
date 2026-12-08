//go:build !windows

package bench

import "time"

var stressEpoch = time.Now()

// stressNow returns monotonic nanoseconds since package init.
func stressNow() int64 { return int64(time.Since(stressEpoch)) }
