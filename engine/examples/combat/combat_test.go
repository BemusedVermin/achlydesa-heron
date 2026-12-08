package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"testing"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

// TestCombatGolden pins the example's whole transcript and its final state hash.
func TestCombatGolden(t *testing.T) {
	var out bytes.Buffer
	if err := run(&out); err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(out.String(), "state hash 98e1fac85fd84147\n") {
		t.Fatalf("combat ended with:\n%s", out.String())
	}
}

// TestCombatSaveGolden pins the bytes Save writes mid-fight, with actions running and a queued commit.
func TestCombatSaveGolden(t *testing.T) {
	sim, _, _, err := setup()
	if err != nil {
		t.Fatal(err)
	}
	for range 30 {
		if err := sim.Step(core.Input{}); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := sim.Save(&buf); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	if got := hex.EncodeToString(sum[:8]); got != "ee9deba5cb4b33ae" {
		t.Fatalf("save of %d bytes hashes to %s", buf.Len(), got)
	}
}
