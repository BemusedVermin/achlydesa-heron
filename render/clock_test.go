package render

import (
	"testing"
	"time"
)

func TestClock(t *testing.T) {
	now, err := Clock()
	if err != nil {
		t.Fatal(err)
	}
	a := now()
	time.Sleep(2 * time.Millisecond)
	b := now()
	if d := time.Duration(b - a); d < time.Millisecond || d > time.Second {
		t.Errorf("2ms sleep measured as %v", d)
	}
	if n := testing.AllocsPerRun(100, func() { now() }); n != 0 {
		t.Errorf("Clock reading allocates %v times", n)
	}
}
