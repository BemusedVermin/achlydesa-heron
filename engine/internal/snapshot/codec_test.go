package snapshot_test

import (
	"reflect"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

type shaped struct {
	Who   core.Entity
	Link  core.Reference[shaped]
	Items []float32
}

func TestShapeHasNoPackagePaths(t *testing.T) {
	got := snapshot.Shape(reflect.TypeFor[shaped]())
	if want := "{Who entity;Link reference;Items []float32;}"; got != want {
		t.Fatalf("shape %q, want %q", got, want)
	}
}
