package options

import (
	"math"
	"strings"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

func TestOptionsValidate(t *testing.T) {
	if err := DefaultOptions().Validate(); err != nil {
		t.Fatalf("DefaultOptions invalid: %v", err)
	}
	if (Options{}).Validate() == nil {
		t.Fatal("zero Options passed validation")
	}
	cases := []struct {
		name  string
		edit  func(*Options)
		field string
	}{
		{"zero min scale", func(o *Options) { o.Camera.MinScale = 0 }, "Camera.MinScale"},
		{"max below min", func(o *Options) { o.Camera.MaxScale = 0.1 }, "Camera.MaxScale"},
		{"start outside limits", func(o *Options) { o.Camera.StartScale = 1000 }, "Camera.StartScale"},
		{"zoom step not above 1", func(o *Options) { o.Camera.ZoomStep = 1 }, "Camera.ZoomStep"},
		{"NaN pick radius", func(o *Options) { o.Camera.PickPixels = float32(math.NaN()) }, "Camera.PickPixels"},
		{"zero ring width", func(o *Options) { o.Draw.RingWidth = 0 }, "Draw.RingWidth"},
		{"unknown filter", func(o *Options) { o.Draw.Filter = 99 }, "Draw.Filter"},
		{"duplicate key", func(o *Options) { o.Keys.Inspector = o.Keys.Overlay }, "Keys.Inspector"},
		{"out of range key", func(o *Options) { o.Keys.Inspector = -5 }, "Keys.Inspector"},
		{"pin and pan share a button", func(o *Options) { o.Mouse.Pan = o.Mouse.Pin }, "Mouse.Pan"},
		{"zero refresh", func(o *Options) { o.Layout.RefreshFrames = 0 }, "Layout.RefreshFrames"},
		{"zero stats window", func(o *Options) { o.Stats.Window = 0 }, "Stats.Window"},
		{"queue below a tick's input", func(o *Options) { o.Input.QueueCap = core.MaxInputActions - 1 }, "Input.QueueCap"},
	}
	for _, c := range cases {
		o := DefaultOptions()
		c.edit(&o)
		err := o.Validate()
		if err == nil || !strings.Contains(err.Error(), c.field) {
			t.Errorf("%s: Validate = %v, want an error naming %s", c.name, err, c.field)
		}
	}
	o := DefaultOptions()
	o.Keys.Overlay, o.Keys.Inspector, o.Mouse.Pin, o.Mouse.Pan = KeyNone, KeyNone, MouseNone, MouseNone
	if err := o.Validate(); err != nil {
		t.Errorf("unbound keys and buttons rejected: %v", err)
	}
}
