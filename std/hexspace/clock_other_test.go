//go:build !windows

package hexspace

import "time"

var benchEpoch = time.Now()

func benchNow() int64 { return int64(time.Since(benchEpoch)) }
