package modifiers

import (
	"bytes"
	"testing"
	"testing/fstest"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
)

const quantities = `
[quantity.damage_taken]
[quantity.speed]
`

func load(t *testing.T, data string) (Modifiers, *engine.Engine, error) {
	t.Helper()
	r := &engine.Registry{}
	m, err := Register(r)
	if err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(r, fstest.MapFS{"t.toml": {Data: []byte(quantities + data)}}, 1)
	return m, s, err
}

func spawn(t *testing.T, s *engine.Engine, names ...string) []core.Entity {
	t.Helper()
	var out []core.Entity
	for _, n := range names {
		tmpl, ok := content.Lookup[templates.TemplateDefinition](s.Content, n)
		if !ok {
			t.Fatalf("no template %q", n)
		}
		e, err := s.Templates.Spawn(tmpl, core.Point{})
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if err := s.Step(core.Input{}); err != nil {
		t.Fatal(err)
	}
	return out
}

const stages = `
[template.host]
[[template.host.modifier]]
quantity = "damage_taken"
op = "mul"
value = 2
[[template.host.modifier]]
quantity = "damage_taken"
op = "clamp"
max = 30
priority = 5
[[template.host.modifier]]
quantity = "speed"
op = "add"
value = 100

[template.armour]
[[template.armour.modifier]]
quantity = "damage_taken"
op = "add"
value = -4
priority = -3
[[template.armour.modifier]]
quantity = "damage_taken"
op = "clamp"
min = 40
`

func TestStageAndPriorityOrder(t *testing.T) {
	m, s, err := load(t, stages)
	if err != nil {
		t.Fatal(err)
	}
	entities := spawn(t, s, "host", "armour")
	dmg, _ := content.Lookup[Quantity](s.Content, "damage_taken")
	speed, _ := content.Lookup[Quantity](s.Content, "speed")

	if got := m.Apply(s.World, dmg, 10, entities); got != 40 {
		t.Fatalf("damage_taken = %v, want 40", got)
	}
	if got := m.Apply(s.World, dmg, 20, entities); got != 40 {
		t.Fatalf("damage_taken = %v, want 40", got)
	}
	if got := m.Apply(s.World, dmg, 20, entities[:1]); got != 30 {
		t.Fatalf("host alone: damage_taken = %v, want 30", got)
	}
	if got := m.Apply(s.World, speed, 1, entities); got != 101 {
		t.Fatalf("speed = %v, want 101", got)
	}
	if got := m.Apply(s.World, dmg, 7, nil); got != 7 {
		t.Fatalf("no entities: %v, want 7", got)
	}
}

func TestPriorityWithinStage(t *testing.T) {
	data := `
[template.a]
[[template.a.modifier]]
quantity = "speed"
op = "clamp"
min = 50
priority = 1
[[template.a.modifier]]
quantity = "speed"
op = "clamp"
max = 10
priority = 2
`
	m, s, err := load(t, data)
	if err != nil {
		t.Fatal(err)
	}
	entities := spawn(t, s, "a")
	speed, _ := content.Lookup[Quantity](s.Content, "speed")
	if got := m.Apply(s.World, speed, 0, entities); got != 50 {
		t.Fatalf("max 10 (priority 2) then min 50 (priority 1) gave %v, want 50", got)
	}
}

func TestDecodeErrors(t *testing.T) {
	for _, bad := range []string{
		"[template.a]\n[[template.a.modifier]]\nquantity = \"nope\"\nop = \"add\"\nvalue = 1\n",
		"[template.a]\n[[template.a.modifier]]\nquantity = \"speed\"\nop = \"pow\"\nvalue = 1\n",
		"[template.a]\n[[template.a.modifier]]\nquantity = \"speed\"\nop = \"add\"\n",
		"[template.a]\n[[template.a.modifier]]\nquantity = \"speed\"\nop = \"clamp\"\nvalue = 1\n",
		"[template.a]\n[[template.a.modifier]]\nquantity = \"speed\"\nop = \"clamp\"\nmin = 2\nmax = 1\n",
		"[template.a]\n[[template.a.modifier]]\nquantity = \"speed\"\nop = \"mul\"\nvalue = 1\nextra = 3\n",
		"[template.a]\nmodifier = { quantity = \"speed\", op = \"add\", value = 1 }\n",
	} {
		if _, _, err := load(t, bad); err == nil {
			t.Fatalf("loaded without an error:\n%s", bad)
		}
	}
}

func TestSaveResume(t *testing.T) {
	_, s, err := load(t, stages)
	if err != nil {
		t.Fatal(err)
	}
	spawn(t, s, "host", "armour")
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	r2 := &engine.Registry{}
	if _, err := Register(r2); err != nil {
		t.Fatal(err)
	}
	s2, err := engine.Resume(r2, fstest.MapFS{"t.toml": {Data: []byte(quantities + stages)}}, &buf)
	if err != nil {
		t.Fatal(err)
	}
	if s.Hash() != s2.Hash() {
		t.Fatal("resumed state hashes differently")
	}
}
