package engine_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/space"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

type hp struct {
	V int `toml:"v"`
}

type limb struct {
	Arm bool `toml:"arm"`
}

type poke struct {
	Who core.Entity
	Tag string
}

type logParameters struct {
	Msg string `toml:"msg"`
}

type toy struct {
	r       engine.Registry
	hp      world.Table[hp]
	limb    world.Table[limb]
	poke    events.Event[poke]
	log     []string
	hits    int
	want    int
	swing   core.Reference[actions.ActionDefinition]
	post    core.Entity // a world resource the "hold" action claims
	input   core.Input
	leaked  bool          // a non-policy function saw input
	stopped []core.Entity // agents of delivered Interrupted events, in order
}

// testSpace records where entities were placed and counts its queries.
type testSpace struct {
	Placed  map[string]core.Point
	queries uint64
}

func (sp *testSpace) Place(e core.Entity, p core.Point) {
	b, _ := e.MarshalJSON()
	sp.Placed[string(b)] = p
}
func (sp *testSpace) At(e core.Entity) (core.Point, bool) {
	b, _ := e.MarshalJSON()
	p, ok := sp.Placed[string(b)]
	return p, ok
}
func (sp *testSpace) Snapshot() ([]byte, error) { return json.Marshal(sp) }
func (sp *testSpace) Restore(data []byte) error { return json.Unmarshal(data, sp) }
func (sp *testSpace) SpaceQueries() uint64      { return sp.queries }
func (sp *testSpace) Near(core.Point, float32, []core.Entity) []core.Entity {
	sp.queries++
	return nil
}
func (sp *testSpace) CellAt(core.Point) core.Cell { sp.queries++; return 0 }
func (sp *testSpace) Center(core.Cell) core.Point { return core.Point{} }
func (sp *testSpace) Neighbors(_ core.Cell, buf []core.Step) []core.Step {
	sp.queries++
	return buf
}
func (sp *testSpace) Distance(core.Point, core.Point) float32 { sp.queries++; return 0 }
func (sp *testSpace) Visible(core.Point, core.Point) bool     { sp.queries++; return true }

func mustStep(t *testing.T, s *engine.Engine) {
	t.Helper()
	if err := s.Step(core.Input{}); err != nil {
		t.Fatal(err)
	}
}

const toyActions = `
[action.swing]
claim = { use = "one_arm" }

[[action.swing.phase]]
name = "windup"
ticks = 2
start = [ { use = "log", msg = "s0" } ]
end = [ { use = "log", msg = "e0" } ]

[[action.swing.phase]]
ticks = 0
start = [ { use = "log", msg = "s1" } ]
end = [ { use = "log", msg = "e1" } ]

[[action.swing.phase]]
ticks = 3
every = [ { use = "hit" } ]

[action.bad]
claim = { use = "self_claim" }

[[action.bad.phase]]
ticks = 1

[action.need]
claim = { use = "missing" }

[[action.need.phase]]
ticks = 1

[action.hold]
claim = { use = "post" }

[[action.hold.phase]]
ticks = 50
`

const toyTemplates = `
[template.body]
policy = "plan"
every_tick = true
hp = { v = 10 }

[[template.body.trigger]]
name = "body_poke"
on = "poke"
scope = "self"
priority = 5
run = [ { use = "log", msg = "body" } ]

[[template.body.child]]
template = "arm"
relate = "resource_of"

[[template.body.child]]
template = "arm"
relate = "resource_of"

[template.arm]
limb = { arm = true }

[[template.arm.trigger]]
name = "arm_poke"
on = "poke"
scope = "resource_of"
run = [ { use = "log", msg = "arm" } ]
`

func toyData(actions string) fstest.MapFS {
	return fstest.MapFS{
		"actions.toml":   {Data: []byte(actions)},
		"templates.toml": {Data: []byte(toyTemplates)},
	}
}

func newToy(t *testing.T) (*toy, *engine.Engine, core.Entity) {
	t.Helper()
	return newToyIn(t, nil)
}

// newToyIn builds the toy with a space function, or no space if it is nil.
func newToyIn(t *testing.T, newSpace func() core.Space) (*toy, *engine.Engine, core.Entity) {
	t.Helper()
	ty := &toy{}
	r := &ty.r
	if newSpace != nil {
		if err := space.Use(r.Space(), newSpace); err != nil {
			t.Fatal(err)
		}
	}
	var err error
	if ty.hp, err = world.Component[hp](r.World(), "hp"); err != nil {
		t.Fatal(err)
	}
	if ty.limb, err = world.Component[limb](r.World(), "limb"); err != nil {
		t.Fatal(err)
	}
	if ty.poke, err = events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who }); err != nil {
		t.Fatal(err)
	}
	// Claims the first free arm, or a busy one so that the claim conflicts.
	err = rules.Claim(r.Rules(), "one_arm", func(c *rules.Context, _ struct{}, cl *actions.Claims) {
		var first core.Entity
		for part := range c.World.Resources(c.Agent) {
			if first.IsZero() {
				first = part
			}
			if c.Actions.Free(part) {
				cl.Own = append(cl.Own, part)
				return
			}
		}
		cl.Own = append(cl.Own, first)
	})
	if err != nil {
		t.Fatal(err)
	}
	// Names a part the agent doesn't have, so the action must not start.
	if err := rules.Claim(r.Rules(), "missing", func(c *rules.Context, _ struct{}, cl *actions.Claims) { cl.Own = append(cl.Own, core.Entity{}) }); err != nil {
		t.Fatal(err)
	}
	if err := rules.Claim(r.Rules(), "self_claim", func(c *rules.Context, _ struct{}, cl *actions.Claims) { cl.Own = append(cl.Own, c.Agent) }); err != nil {
		t.Fatal(err)
	}
	if err := rules.Claim(r.Rules(), "post", func(c *rules.Context, _ struct{}, cl *actions.Claims) { cl.World = append(cl.World, ty.post) }); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "log", func(c *rules.Context, p logParameters) {
		ty.leaked = ty.leaked || len(c.Input.Actions) > 0
		ty.log = append(ty.log, p.Msg)
	}); err != nil {
		t.Fatal(err)
	}
	err = rules.Effect(r.Rules(), "hit", func(c *rules.Context, _ struct{}) {
		if c.Mark(c.Agent) {
			ty.hits++
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	err = rules.Policy(r.Rules(), "plan", func(c *rules.Context, buf []actions.Intent) []actions.Intent {
		ty.input = c.Input
		for ; ty.want > 0; ty.want-- {
			buf = append(buf, actions.Intent{Action: ty.swing})
		}
		return buf
	})
	if err != nil {
		t.Fatal(err)
	}
	err = errors.Join(
		rules.On(r.Rules(), ty.poke, func(c *rules.Context, p poke) {
			ty.leaked = ty.leaked || len(c.Input.Actions) > 0
			ty.log = append(ty.log, "r0"+p.Tag)
		}, 0),
		rules.On(r.Rules(), ty.poke, func(c *rules.Context, p poke) { ty.log = append(ty.log, "r5"+p.Tag) }, 5),
		rules.On(r.Rules(), r.Actions().Interrupted, func(c *rules.Context, i actions.Interrupted) {
			ty.log = append(ty.log, "interrupted")
			ty.stopped = append(ty.stopped, i.Agent)
		}, 0),
	)
	if err != nil {
		t.Fatal(err)
	}

	s, err := engine.Load(r, toyData(toyActions), 7)
	if err != nil {
		t.Fatal(err)
	}
	ty.swing, _ = content.Lookup[actions.ActionDefinition](s.Content, "swing")
	body, _ := content.Lookup[templates.TemplateDefinition](s.Content, "body")
	e, err := s.Templates.Spawn(body, core.Point{X: 3})
	if err != nil {
		t.Fatal(err)
	}
	mustStep(t, s)
	return ty, s, e
}

func running(s *engine.Engine, e core.Entity) int {
	return len(s.Actions.Running.Get(s.World, e).Actions(s.Actions, nil))
}

func TestClaimsPhasesAndEvery(t *testing.T) {
	ty, s, body := newToy(t)
	ty.want = 3
	mustStep(t, s) // tick 1: two swings start, the third finds both arms held
	if n := running(s, body); n != 2 {
		t.Fatalf("running %d actions, want 2", n)
	}
	for arm := range s.World.Resources(body) {
		if s.Actions.Free(arm) {
			t.Fatal("an arm held by a swing reports free")
		}
	}
	if !slices.Equal(ty.log, []string{"s0", "s0"}) {
		t.Fatalf("log after start %v", ty.log)
	}
	mustStep(t, s) // tick 2
	mustStep(t, s) // tick 3: phase 0 ends, the 0-tick phase starts and ends, phase 2 starts
	if want := []string{"s0", "s0", "e0", "s1", "e1", "e0", "s1", "e1"}; !slices.Equal(ty.log, want) {
		t.Fatalf("log %v, want %v", ty.log, want)
	}
	for range 3 {
		mustStep(t, s)
	}
	if ty.hits != 2 {
		t.Fatalf("hits %d, want one per action because of Mark", ty.hits)
	}
	if n := running(s, body); n != 0 {
		t.Fatalf("running %d actions after the last phase, want 0", n)
	}
	for arm := range s.World.Resources(body) {
		if !s.Actions.Free(arm) {
			t.Fatal("an arm stayed held after its action ended")
		}
	}
}

func TestTickCounters(t *testing.T) {
	ty, s, body := newToyIn(t, func() core.Space { return &testSpace{Placed: map[string]core.Point{}} })
	check := func(want engine.Counters) {
		t.Helper()
		if got := s.Probe.Counters(); got != want {
			t.Fatalf("tick %d counters %+v, want %+v", s.Tick()-1, got, want)
		}
	}
	check(engine.Counters{}) // tick 0: placing the body and its two arms is not a query
	ty.want = 2
	s.Space.Instance().Near(core.Point{}, 1, nil)
	s.Space.Instance().Visible(core.Point{}, core.Point{X: 1})
	mustStep(t, s)
	check(engine.Counters{ActionsStarted: 2, WheelSize: 2, SpaceQueries: 2})
	mustStep(t, s)
	mustStep(t, s)
	check(engine.Counters{WheelSize: 2}) // tick 3: both moved through the 0-tick phase into phase 2
	s.Actions.Interrupt(body, ty.swing)
	mustStep(t, s)
	check(engine.Counters{ActionsEnded: 2, WheelSize: 2}) // stale entries stay until their bucket comes up
	mustStep(t, s)
	mustStep(t, s)
	check(engine.Counters{})
}

func TestDespawnedResourceInterruptsHolder(t *testing.T) {
	ty, s, body := newToy(t)
	ty.want = 1
	mustStep(t, s)
	var held core.Entity
	for arm := range s.World.Resources(body) {
		if !s.Actions.Free(arm) {
			held = arm
		}
	}
	s.World.Despawn(held)
	mustStep(t, s)
	if n := running(s, body); n != 0 {
		t.Fatalf("running %d actions after losing the held arm, want 0", n)
	}
	if !slices.Contains(ty.log, "interrupted") {
		t.Fatalf("no Interrupted event delivered: %v", ty.log)
	}
}

func TestDespawnCascadesToOwnResources(t *testing.T) {
	ty, s, body := newToy(t)
	armT, _ := content.Lookup[templates.TemplateDefinition](s.Content, "arm")
	var arms []core.Entity
	for arm := range s.World.Resources(body) {
		arms = append(arms, arm)
	}
	sub, _ := s.Templates.Spawn(armT, core.Point{})
	ty.post, _ = s.Templates.Spawn(armT, core.Point{})
	s.World.ResourceOf.Relate(s.World, sub, arms[1])
	hold, _ := content.Lookup[actions.ActionDefinition](s.Content, "hold")
	s.Actions.Start(actions.Intent{Agent: body, Action: hold})
	mustStep(t, s)
	if !s.Actions.Held.Has(s.World, ty.post) {
		t.Fatal("the world resource is not held")
	}
	s.World.Despawn(body)
	mustStep(t, s)
	for _, e := range []core.Entity{body, arms[0], arms[1], sub} {
		if s.World.Alive(e) {
			t.Fatalf("%v outlived its owner's despawn", e)
		}
		if engine.OwnedCount(s, e) > 0 {
			t.Fatalf("%v kept its resource list", e)
		}
	}
	if !s.World.Alive(ty.post) || s.Actions.Held.Has(s.World, ty.post) {
		t.Fatal("the held world resource was despawned or stayed held")
	}
	if n := slices.Index(ty.log, "interrupted"); n < 0 || slices.Contains(ty.log[n+1:], "interrupted") {
		t.Fatalf("log %v, want exactly one Interrupted event", ty.log)
	}
}

func TestEventOrder(t *testing.T) {
	ty, s, body := newToy(t)
	ty.poke.Emit(s.Events, poke{Who: body, Tag: "a"})
	ty.poke.EmitFirst(s.Events, poke{Who: body, Tag: "b"})
	mustStep(t, s)
	want := []string{
		"r5b", "body", "r0b", "arm", "arm",
		"r5a", "body", "r0a", "arm", "arm",
	}
	if !slices.Equal(ty.log, want) {
		t.Fatalf("delivery order %v, want %v", ty.log, want)
	}
}

func TestReloadKeepsRunningDefinition(t *testing.T) {
	ty, s, body := newToy(t)
	ty.want = 1
	mustStep(t, s)
	shorter := strings.Replace(toyActions, "ticks = 3", "ticks = 1", 1)
	if err := s.Reload(toyData(shorter)); err != nil {
		t.Fatal(err)
	}
	for range 4 {
		mustStep(t, s)
	}
	if n := running(s, body); n != 1 {
		t.Fatal("the running action took the reloaded, shorter definition")
	}
	mustStep(t, s)
	if n := running(s, body); n != 0 {
		t.Fatal("the running action did not end on its original schedule")
	}
	if got := content.Get(s.Content, ty.swing).Phases[2].Ticks; got != 1 {
		t.Fatalf("reloaded definition has %d ticks, want 1", got)
	}
}

func TestLoadErrorsNameFileAndLine(t *testing.T) {
	var r engine.Registry
	if _, err := world.Component[hp](r.World(), "hp"); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "log", func(c *rules.Context, p logParameters) {}); err != nil {
		t.Fatal(err)
	}
	_, err := engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[action.x]\n\n[[action.x.phase]]\nticks = 1\ntcks = 2\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), "a.toml:5") {
		t.Fatalf("unknown field error %v, want it at a.toml:5", err)
	}
	_, err = engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[action.x]\n[[action.x.phase]]\nstart = [ { use = \"nope\" } ]\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), `unknown effect "nope"`) {
		t.Fatalf("unknown name error %v", err)
	}
	_, err = engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[action.x]\n[[action.x.phase]]\nticks = 1\n\n[action.y]\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), "a.toml:5") || !strings.Contains(err.Error(), "no phases") {
		t.Fatalf("phaseless action error %v, want it at a.toml:5", err)
	}
	_, err = engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.x]\n\n[[template.x.trigger]]\non = \"interrupted\"\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), "t.toml") || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("unnamed trigger error %v, want it at t.toml line 3", err)
	}
	_, err = engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[template.t]\nhp = 1\nbogus = 2\n")}}, 1)
	if err == nil || !strings.HasPrefix(err.Error(), `a.toml:3: template "t": unknown component "bogus"`) {
		t.Fatalf("unknown component error %v, want it at a.toml:3", err)
	}
	many := "[template.y]\n\n[template.x]\n" + strings.Repeat("[[template.x.child]]\ntemplate = \"y\"\nrelate = \"resource_of\"\n", 65)
	_, err = engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte(many)}}, 1)
	if err == nil || !strings.Contains(err.Error(), "t.toml:196: ") || !strings.Contains(err.Error(), "65 children") {
		t.Fatalf("too many own resources error %v, want it at the 65th child, t.toml:196", err)
	}
}

func TestOnForeignEventsErrors(t *testing.T) {
	var a, b engine.Registry
	ev, err := events.Register(a.Events(), "poke", func(p poke) core.Entity { return p.Who })
	if err != nil {
		t.Fatal(err)
	}
	if err := rules.On(b.Rules(), ev, func(*rules.Context, poke) {}, 0); err == nil {
		t.Fatal("On accepted an events handle from another registry")
	}
	if err := rules.On(b.Rules(), events.Event[poke]{}, func(*rules.Context, poke) {}, 0); err == nil {
		t.Fatal("On accepted a zero events handle")
	}
}

func TestResourcesAfterUnrelateAndResume(t *testing.T) {
	ty, s, body := newToy(t)
	resume := func() *engine.Engine {
		var buf bytes.Buffer
		if err := s.Save(&buf); err != nil {
			t.Fatal(err)
		}
		c, err := engine.Resume(&ty.r, toyData(toyActions), &buf)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	var arms []core.Entity
	for arm := range s.World.Resources(body) {
		arms = append(arms, arm)
	}
	for _, arm := range arms {
		s.World.ResourceOf.Unrelate(s.World, arm)
	}
	mustStep(t, s)
	list := func(s *engine.Engine) []core.Entity {
		var got []core.Entity
		for r := range s.World.Resources(body) {
			got = append(got, r)
		}
		return got
	}
	if got := list(s); len(got) != 0 {
		t.Fatalf("resources after unrelating all %v, want none", got)
	}
	if got := list(resume()); len(got) != 0 {
		t.Fatalf("resumed resources after unrelating all %v, want none", got)
	}
	s.World.ResourceOf.Relate(s.World, arms[0], body)
	mustStep(t, s)
	if got := list(s); !slices.Equal(got, arms[:1]) {
		t.Fatalf("resources after regaining one %v, want %v", got, arms[:1])
	}
	if allocs := testing.AllocsPerRun(100, func() {
		for range s.World.Resources(body) {
		}
	}); allocs != 0 {
		t.Fatalf("Resources made %v allocations after regaining one, want 0", allocs)
	}
	if got := list(resume()); !slices.Equal(got, arms[:1]) {
		t.Fatalf("resumed resources %v, want %v", got, arms[:1])
	}
}

func TestResourcesOrderMatchesSwapRemove(t *testing.T) {
	_, s, _ := newToy(t)
	arm, _ := content.Lookup[templates.TemplateDefinition](s.Content, "arm")
	owner, _ := s.Templates.Spawn(arm, core.Point{})
	var parts []core.Entity
	for range 4 {
		p, _ := s.Templates.Spawn(arm, core.Point{})
		s.World.ResourceOf.Relate(s.World, p, owner)
		parts = append(parts, p)
	}
	mustStep(t, s)
	s.World.ResourceOf.Unrelate(s.World, parts[1])
	mustStep(t, s)
	var got []core.Entity
	for r := range s.World.Resources(owner) {
		got = append(got, r)
	}
	if want := []core.Entity{parts[0], parts[3], parts[2]}; !slices.Equal(got, want) {
		t.Fatalf("resources after removing the second %v, want the last moved into its place %v", got, want)
	}
}

func TestResourcesOfNonAgent(t *testing.T) {
	_, s, _ := newToy(t)
	arm, _ := content.Lookup[templates.TemplateDefinition](s.Content, "arm")
	owner, _ := s.Templates.Spawn(arm, core.Point{})
	part, _ := s.Templates.Spawn(arm, core.Point{})
	s.World.ResourceOf.Relate(s.World, part, owner)
	mustStep(t, s)
	var got []core.Entity
	for r := range s.World.Resources(owner) {
		got = append(got, r)
	}
	if !slices.Equal(got, []core.Entity{part}) {
		t.Fatalf("resources of a non-agent owner %v, want [%v]", got, part)
	}
	n := 0
	if allocs := testing.AllocsPerRun(100, func() {
		for range s.World.Resources(owner) {
			n++
		}
	}); allocs != 0 {
		t.Fatalf("Resources on a non-agent owner made %v allocations, want 0", allocs)
	}
}

func TestInvalidUseReturnsErrors(t *testing.T) {
	ty, s, body := newToy(t)
	ty.swing, _ = content.Lookup[actions.ActionDefinition](s.Content, "bad")
	ty.want = 1
	if err := s.Step(core.Input{}); err == nil || !strings.Contains(err.Error(), "not the agent's resource") {
		t.Fatalf("invalid claim gave %v", err)
	}
	if n := running(s, body); n != 0 {
		t.Fatalf("running %d actions after an invalid claim, want 0", n)
	}
	if err := s.Actions.Agents.Add(s.World, body, actions.Agent{}); err == nil {
		t.Fatal("adding a core component returned no error")
	}
}

func TestInputReachesOnlyPolicy(t *testing.T) {
	ty, s, body := newToy(t)
	ty.want = 1
	ty.poke.Emit(s.Events, poke{Who: body})
	if err := s.Step(core.Input{Actions: []core.InputAction{{Action: 3}}}); err != nil {
		t.Fatal(err)
	}
	if len(ty.input.Actions) != 1 || ty.input.Actions[0].Action != 3 {
		t.Fatalf("policy saw input %v", ty.input)
	}
	if len(ty.log) == 0 || ty.leaked {
		t.Fatalf("effects, triggers or reactions saw input (log %v)", ty.log)
	}
}

func TestOldSaveFormatRejected(t *testing.T) {
	ty, s, _ := newToy(t)
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(buf.String(), `"Format":3`, `"Format":2`, 1)
	_, err := engine.Resume(&ty.r, toyData(toyActions), strings.NewReader(old))
	if err == nil || !strings.Contains(err.Error(), "format 2") || !strings.Contains(err.Error(), "want 3") {
		t.Fatalf("old save gave %v", err)
	}
}

func TestSharedInlineTriggerName(t *testing.T) {
	var r engine.Registry
	if _, err := events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who }); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "log", func(c *rules.Context, p logParameters) {}); err != nil {
		t.Fatal(err)
	}
	tmpl := func(name string, priority int) string {
		return fmt.Sprintf("[template.%s]\n\n[[template.%s.trigger]]\nname = \"shared\"\non = \"poke\"\npriority = %d\nrun = [ { use = \"log\", msg = \"x\" } ]\n", name, name, priority)
	}
	s, err := engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte(tmpl("a", 1))}, "b.toml": {Data: []byte(tmpl("b", 1))}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Both templates name one trigger definition, so spawning either attaches the same one.
	for _, name := range []string{"a", "b"} {
		ref, _ := content.Lookup[templates.TemplateDefinition](s.Content, name)
		e, _ := s.Templates.Spawn(ref, core.Point{})
		mustStep(t, s)
		got := s.Actions.Triggers.Get(s.World, e).All(nil)
		if len(got) != 1 || content.Name(s.Content, got[0]) != "shared" {
			t.Fatalf("template %s attached %v", name, got)
		}
	}
	_, err = engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte(tmpl("a", 1))}, "b.toml": {Data: []byte(tmpl("b", 2))}}, 1)
	if err == nil || !strings.Contains(err.Error(), "b.toml") || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("conflicting shared trigger gave %v, want it at b.toml line 3", err)
	}
}

func TestInlineTriggerListedTwice(t *testing.T) {
	var r engine.Registry
	if _, err := events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who }); err != nil {
		t.Fatal(err)
	}
	trig := "\n[[template.a.trigger]]\nname = \"dup\"\non = \"poke\"\n"
	_, err := engine.Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[template.a]\n" + trig + trig)}}, 1)
	if err == nil || !strings.Contains(err.Error(), "a.toml") || !strings.Contains(err.Error(), "line 7") {
		t.Fatalf("repeated inline trigger gave %v, want it at a.toml line 7", err)
	}
}

func TestSystemReservedName(t *testing.T) {
	var r engine.Registry
	noop := func(*rules.Environment, *rand.Rand) {}
	if err := rules.System(r.Rules(), "commit", actions.Decide, nil, noop); err == nil {
		t.Fatal("system named commit registered without error")
	}
	if err := rules.Effect(r.Rules(), "begin", func(*rules.Context, struct{}) {}); err == nil {
		t.Fatal("effect named begin registered without error")
	}
	if err := rules.System(r.Rules(), "move", actions.Decide, nil, noop); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "move", func(*rules.Context, struct{}) {}); err == nil {
		t.Fatal("effect sharing a system's name registered without error")
	}
	if err := rules.Check(r.Rules(), "near", func(*rules.Context, struct{}) bool { return true }); err != nil {
		t.Fatal(err)
	}
	if err := rules.System(r.Rules(), "near", actions.Decide, nil, noop); err == nil {
		t.Fatal("system sharing a check's name registered without error")
	}
}

func TestUnsaveableComponentRejected(t *testing.T) {
	var r engine.Registry
	if _, err := world.Component[struct{ M map[string]int }](r.World(), "bag"); err == nil {
		t.Fatal("component with a map field registered without error")
	}
	if _, err := world.Component[struct{ C core.CheckReference }](r.World(), "held_check"); err == nil {
		t.Fatal("component with a CheckReference field registered without error")
	}
}

func TestUnsaveableEventRejected(t *testing.T) {
	var r engine.Registry
	if _, err := events.Register(r.Events(), "bag", func(struct{ M map[string]int }) core.Entity { return core.Entity{} }); err == nil {
		t.Fatal("event with a map field registered without error")
	}
}

func TestInputHistoryKeepsLastTicks(t *testing.T) {
	var r engine.Registry
	s, err := engine.Load(&r, fstest.MapFS{}, 1, engine.InputHistory(3))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := s.Step(core.Input{Actions: []core.InputAction{{Action: uint16(i)}}}); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	var f struct{ Inputs []core.Input }
	if err := json.Unmarshal(buf.Bytes(), &f); err != nil {
		t.Fatal(err)
	}
	var got []uint16
	for _, in := range f.Inputs {
		got = append(got, in.Actions[0].Action)
	}
	if !slices.Equal(got, []uint16{2, 3, 4}) {
		t.Fatalf("saved input of ticks %v, want the last three: [2 3 4]", got)
	}
}

func TestChildrenPlacedAndSpaceResumed(t *testing.T) {
	sp := &testSpace{Placed: map[string]core.Point{}}
	ty, s, _ := newToyIn(t, func() core.Space { return sp })
	if len(sp.Placed) != 3 {
		t.Fatalf("placed %d entities, want the body and its two arms", len(sp.Placed))
	}
	for _, p := range sp.Placed {
		if p.X != 3 {
			t.Fatalf("placed at %v, want the spawn point", p)
		}
	}
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	sp.Placed = map[string]core.Point{}
	if _, err := engine.Resume(&ty.r, toyData(toyActions), &buf); err != nil {
		t.Fatal(err)
	}
	if len(sp.Placed) != 3 {
		t.Fatalf("restored %d placed entities, want 3", len(sp.Placed))
	}
}

func TestDeterminismAndResume(t *testing.T) {
	run := func() (*toy, *engine.Engine) {
		ty, s, _ := newToy(t)
		ty.want = 2
		mustStep(t, s)
		ty.poke.Emit(s.Events, poke{Tag: "x"})
		return ty, s
	}
	ty, a := run()
	_, b := run()
	if a.Hash() != b.Hash() {
		t.Fatal("same seed and inputs gave different hashes")
	}

	var buf bytes.Buffer
	if err := a.Save(&buf); err != nil {
		t.Fatal(err)
	}
	c, err := engine.Resume(&ty.r, toyData(toyActions), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if c.Hash() != a.Hash() {
		t.Fatal("resumed state hashes differently from the saved one")
	}
	for range 8 {
		mustStep(t, a)
		mustStep(t, c)
	}
	if c.Hash() != a.Hash() {
		t.Fatal("resumed simulation diverged from the original")
	}
}

func TestInspectListsComponentsRelationsAndNames(t *testing.T) {
	_, s, body := newToy(t)
	var part core.Entity
	for r := range s.World.Resources(body) {
		part = r
		break
	}
	got := world.Inspect(s.World, part, nil)
	var names []string
	for _, en := range got {
		names = append(names, en.Name)
	}
	if !slices.Equal(names, []string{"resource_of", "triggers", "spawned", "limb"}) {
		t.Fatalf("inspected %v", names)
	}
	if got[0].Target != body {
		t.Fatalf("resource_of target %v, want %v", got[0].Target, body)
	}
	sp := got[2].Value.(templates.Spawned)
	tr := got[1].Value.(actions.Triggers)
	if content.Name(s.Content, sp.Template()) != "arm" || content.Name(s.Content, tr.All(nil)[0]) != "arm_poke" || got[3].Value.(limb) != (limb{Arm: true}) {
		t.Fatalf("inspected values %+v", got)
	}
	s.World.Despawn(body)
	mustStep(t, s)
	if s.World.Alive(part) || len(world.Inspect(s.World, part, nil)) != 0 || s.Modes.Name(9) != "" || (core.Entity{}).String() != "none" {
		t.Fatal("a despawned entity still inspects")
	}
}

// bindSpace is a testSpace that records its Bind calls.
type bindSpace struct {
	*testSpace
	binds       int
	placed      int  // entities placed when Bind last ran
	contentSeen bool // whether Bind could look up a definition
	err         error
}

func (sp *bindSpace) Bind(b space.Binding) error {
	sp.binds++
	sp.placed = len(sp.Placed)
	_, sp.contentSeen = content.Lookup[templates.TemplateDefinition](b.Content, "body")
	return sp.err
}

func TestSpaceBindOnceBeforePlace(t *testing.T) {
	sp := &bindSpace{testSpace: &testSpace{Placed: map[string]core.Point{}}}
	ty, s, _ := newToyIn(t, func() core.Space { return sp })
	if sp.binds != 1 || sp.placed != 0 || !sp.contentSeen || len(sp.Placed) != 3 {
		t.Fatalf("after Load: %d binds, %d placed at bind, content seen %v, %d placed", sp.binds, sp.placed, sp.contentSeen, len(sp.Placed))
	}
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	save := buf.Bytes()
	sp.Placed = map[string]core.Point{}
	if _, err := engine.Resume(&ty.r, toyData(toyActions), bytes.NewReader(save)); err != nil || sp.binds != 2 || sp.placed != 3 {
		t.Fatalf("after Resume: %v, %d binds, %d placed at bind, want the restored 3", err, sp.binds, sp.placed)
	}
	sp.err = errors.New("no terrain")
	if _, err := engine.Resume(&ty.r, toyData(toyActions), bytes.NewReader(save)); !errors.Is(err, sp.err) {
		t.Fatalf("Resume returned %v, want the Bind error", err)
	}
}

// listSpace is a testSpace that also records its world and the entities it forgets.
type listSpace struct {
	*testSpace
	bound  *world.World
	forgot []core.Entity
}

func newListSpace() core.Space {
	return &listSpace{testSpace: &testSpace{Placed: map[string]core.Point{}}}
}

func (sp *listSpace) Bind(b space.Binding) error { sp.bound = b.World; return nil }
func (sp *listSpace) Forget(e core.Entity)       { sp.forgot = append(sp.forgot, e) }
func (sp *listSpace) Hash() uint64               { return uint64(len(sp.Placed)) }

func TestEnginesFromOneRegistryOwnTheirSpaces(t *testing.T) {
	ty, a, _ := newToyIn(t, newListSpace)
	b, err := engine.Load(&ty.r, toyData(toyActions), 7)
	if err != nil {
		t.Fatal(err)
	}
	spa, _ := space.As[*listSpace](a.Space)
	spb, _ := space.As[*listSpace](b.Space)
	if spa == spb || spa.bound != a.World || spb.bound != b.World || len(spa.Placed) != 3 || len(spb.Placed) != 0 {
		t.Fatalf("spaces shared or misbound: %d and %d placed", len(spa.Placed), len(spb.Placed))
	}
	var save bytes.Buffer
	if err := a.Save(&save); err != nil {
		t.Fatal(err)
	}
	c, err := engine.Resume(&ty.r, toyData(toyActions), &save)
	if err != nil {
		t.Fatal(err)
	}
	spc, _ := space.As[*listSpace](c.Space)
	body, _ := content.Lookup[templates.TemplateDefinition](b.Content, "body")
	if _, err := b.Templates.Spawn(body, core.Point{}); err != nil {
		t.Fatal(err)
	}
	mustStep(t, b)
	mustStep(t, a)
	mustStep(t, c)
	if spc == spa || spc.bound != c.World || len(spa.Placed) != 3 || len(spb.Placed) != 3 || len(spc.Placed) != 3 || a.Hash() != c.Hash() {
		t.Fatalf("placed %d, %d, %d; resumed hash matches %v", len(spa.Placed), len(spb.Placed), len(spc.Placed), a.Hash() == c.Hash())
	}
}

func TestSpaceForgetsDespawnsInCascadeOrder(t *testing.T) {
	_, s, body := newToyIn(t, newListSpace)
	sp, _ := space.As[*listSpace](s.Space)
	want := append(slices.Collect(s.World.Resources(body)), body)
	s.World.Despawn(body)
	if len(sp.forgot) != 0 {
		t.Fatal("forgot before the commit")
	}
	mustStep(t, s)
	if !slices.Equal(sp.forgot, want) {
		t.Fatalf("forgot %v, want %v", sp.forgot, want)
	}
}

func TestTemplatePlaceFalse(t *testing.T) {
	_, s, _ := newToyIn(t, newListSpace)
	sp, _ := space.As[*listSpace](s.Space)
	data := toyData(toyActions)
	data["ghost.toml"] = &fstest.MapFile{Data: []byte("[template.ghost]\nplace = false\n\n[[template.ghost.child]]\ntemplate = \"arm\"\n")}
	if err := s.Reload(data); err != nil {
		t.Fatal(err)
	}
	ghost, _ := content.Lookup[templates.TemplateDefinition](s.Content, "ghost")
	g, err := s.Templates.Spawn(ghost, core.Point{})
	if err != nil {
		t.Fatal(err)
	}
	mustStep(t, s)
	if _, placed := sp.At(g); placed || len(sp.Placed) != 4 {
		t.Fatalf("ghost placed %v, %d placed, want only its arm added", placed, len(sp.Placed))
	}
	data["ghost.toml"] = &fstest.MapFile{Data: []byte("[template.ghost]\nplace = 1\n")}
	if err := s.Reload(data); err == nil {
		t.Fatal("place = 1 loaded")
	}
}

func TestDefaultScheduleAndDue(t *testing.T) {
	ty, s, body := newToy(t)
	if !s.Actions.Agents.Get(s.World, body).Due() || !slices.Equal(actions.DefaultSchedule(s.Actions, nil), []core.Entity{body}) {
		t.Fatal("an idle agent is not due")
	}
	ty.want = 1
	mustStep(t, s)
	if s.Actions.Agents.Get(s.World, body).Due() {
		t.Fatal("an agent running an action is still due")
	}
}

func TestPolicyModesGateAgents(t *testing.T) {
	var r engine.Registry
	explore, err1 := r.World().RegisterMode("explore")
	combat, err2 := r.World().RegisterMode("combat")
	calls := 0
	err3 := rules.Policy(r.Rules(), "fight", func(c *rules.Context, buf []actions.Intent) []actions.Intent { calls++; return buf }, combat)
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}
	s, err := engine.Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.foe]\npolicy = \"fight\"\n")}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	foe, _ := content.Lookup[templates.TemplateDefinition](s.Content, "foe")
	e, _ := s.Templates.Spawn(foe, core.Point{})
	mustStep(t, s)
	mustStep(t, s)
	if calls != 0 || s.Modes.Current() != explore || !s.Actions.Agents.Get(s.World, e).Due() {
		t.Fatalf("asked %d times outside its mode", calls)
	}
	s.Modes.Set(combat)
	mustStep(t, s)
	mustStep(t, s)
	if calls == 0 {
		t.Fatal("not asked in its mode")
	}
}

func TestSpaceHashAndClock(t *testing.T) {
	_, s, _ := newToyIn(t, newListSpace)
	if h, ok := s.Space.Hash(); !ok || h != 3 {
		t.Fatalf("space hash %d, %v", h, ok)
	}
	var r engine.Registry
	var now int64
	plain, err := engine.Load(&r, fstest.MapFS{}, 1, engine.Clock(func() int64 { now += 1000; return now }))
	if err != nil {
		t.Fatal(err)
	}
	mustStep(t, plain)
	if _, ok := plain.Space.Hash(); ok || plain.Probe.Timings(nil)[0].Time != time.Microsecond {
		t.Fatalf("timings %v from a 1 µs clock", plain.Probe.Timings(nil))
	}
}

// apply runs the queued commands outside a tick and returns the errors they met.
func apply(s *engine.Engine) []error { return engine.ApplyCommands(s) }

func TestMissingClaimedPartBlocksStart(t *testing.T) {
	_, s, body := newToy(t)
	need, _ := content.Lookup[actions.ActionDefinition](s.Content, "need")
	s.Actions.Start(actions.Intent{Agent: body, Action: need})
	if err := errors.Join(apply(s)...); err != nil || running(s, body) != 0 {
		t.Fatalf("an action missing a claimed part started (%d running) or failed with %v", running(s, body), err)
	}
}

func TestRunningStateAndHolder(t *testing.T) {
	_, s, body := newToy(t)
	ref, _ := content.Lookup[actions.ActionDefinition](s.Content, "swing")
	s.Actions.Start(actions.Intent{Agent: body, Action: ref})
	apply(s)
	mustStep(t, s)
	st, held := s.Actions.Running.Get(s.World, body).State(s.Actions, 0, nil)
	if content.Name(s.Content, st.Action) != "swing" || st.Phase != 0 || st.PhaseName != "windup" || st.Elapsed+st.Remaining != 2 || len(held) != 1 {
		t.Fatalf("state %+v holding %v", st, held)
	}
	agent, i, ok := s.Actions.HolderOf(held[0])
	if agent != body || i != 0 || !ok {
		t.Fatalf("holder %v %d %v", agent, i, ok)
	}
	for arm := range s.World.Resources(body) {
		if _, _, ok := s.Actions.HolderOf(arm); ok != (arm == held[0]) {
			t.Fatal("a free arm has a holder")
		}
	}
}

type reachParameters struct {
	Reach float32 `toml:"reach"`
}

func TestEffectStartsActionSameTick(t *testing.T) {
	var r engine.Registry
	var post core.Entity
	var flinch core.Reference[actions.ActionDefinition]
	err := errors.Join(
		rules.Policy(r.Rules(), "idle", func(c *rules.Context, buf []actions.Intent) []actions.Intent { return buf }),
		rules.Effect(r.Rules(), "strike", func(c *rules.Context, p reachParameters) {
			c.Actions.Start(actions.Intent{Agent: c.Intent.Target, Action: flinch, Aim: core.Point{X: p.Reach}})
		}),
		rules.Claim(r.Rules(), "grab", func(c *rules.Context, _ struct{}, cl *actions.Claims) { cl.World = append(cl.World, post) }),
	)
	if err != nil {
		t.Fatal(err)
	}
	data := fstest.MapFS{"a.toml": {Data: []byte(`
[template.fighter]
policy = "idle"

[template.post]

[action.strike]
[[action.strike.phase]]
ticks = 3
start = [ { use = "strike", reach = 1.5 } ]

[action.flinch]
claim = { use = "grab" }
[[action.flinch.phase]]
ticks = 5
`)}}
	s, err := engine.Load(&r, data, 1)
	if err != nil {
		t.Fatal(err)
	}
	fighter, _ := content.Lookup[templates.TemplateDefinition](s.Content, "fighter")
	postT, _ := content.Lookup[templates.TemplateDefinition](s.Content, "post")
	strike, _ := content.Lookup[actions.ActionDefinition](s.Content, "strike")
	flinch, _ = content.Lookup[actions.ActionDefinition](s.Content, "flinch")
	a, _ := s.Templates.Spawn(fighter, core.Point{})
	b, _ := s.Templates.Spawn(fighter, core.Point{})
	post, _ = s.Templates.Spawn(postT, core.Point{})
	mustStep(t, s)
	tick := s.Tick()
	s.Actions.Start(actions.Intent{Agent: a, Target: b, Action: strike})
	mustStep(t, s)
	h := s.Actions.Held.Get(s.World, post)
	st, _ := s.Actions.Running.Get(s.World, b).State(s.Actions, 0, nil)
	if h == nil || h.Agent() != b || running(s, b) != 1 || st.Elapsed != 1 || st.Intent.Aim.X != 1.5 || s.Tick() != tick+1 {
		t.Fatalf("flinch not started by the strike in the same tick: held %v, %d running, %+v", h, running(s, b), st)
	}
	s.Actions.Start(actions.Intent{Agent: b, Action: flinch}) // its post is held: doesn't start
	s.Actions.Start(actions.Intent{Agent: a, Action: strike}) // claims nothing: a second instance starts
	mustStep(t, s)
	if running(s, b) != 1 || running(s, a) != 2 {
		t.Fatalf("second starts: %d flinches, %d strikes, want 1 and 2", running(s, b), running(s, a))
	}
	eff := s.Effects(strike, 0, nil)
	if len(eff) != 1 || eff[0].Name != "strike" || eff[0].When != rules.WhenStart || eff[0].Parameters.(reachParameters).Reach != 1.5 {
		t.Fatalf("effects %+v", eff)
	}
}

func TestResourcesOrderSurvivesResume(t *testing.T) {
	ty, s, _ := newToy(t)
	arm, _ := content.Lookup[templates.TemplateDefinition](s.Content, "arm")
	owner, _ := s.Templates.Spawn(arm, core.Point{})
	var parts []core.Entity
	for range 6 {
		p, _ := s.Templates.Spawn(arm, core.Point{})
		parts = append(parts, p)
	}
	mustStep(t, s)
	for _, i := range []int{3, 1, 5, 0, 4, 2} {
		s.World.ResourceOf.Relate(s.World, parts[i], owner)
	}
	mustStep(t, s)
	s.World.Despawn(parts[1])
	s.World.ResourceOf.Unrelate(s.World, parts[3])
	mustStep(t, s)
	before := slices.Collect(s.World.Resources(owner))
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	c, err := engine.Resume(&ty.r, toyData(toyActions), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if after := slices.Collect(c.World.Resources(owner)); !slices.Equal(after, before) {
		t.Fatalf("resources %v after Resume, want %v", after, before)
	}
}

// queueEveryCommand queues one command of every kind a game can issue, without committing them.
func queueEveryCommand(t *testing.T) (*toy, *engine.Engine) {
	t.Helper()
	ty, s, e := newToy(t)
	body, _ := content.Lookup[templates.TemplateDefinition](s.Content, "body")
	trigger, _ := content.Lookup[actions.TriggerDefinition](s.Content, "arm_poke")
	other, _ := s.Templates.Spawn(body, core.Point{X: 1})
	ty.hp.Add(s.World, e, hp{V: 3})
	ty.limb.Remove(s.World, e)
	s.Triggers.Add(e, trigger)
	s.Triggers.Remove(e, trigger)
	s.Actions.Start(actions.Intent{Agent: e, Action: ty.swing})
	s.Actions.Interrupt(other, ty.swing)
	s.Modes.Scope(other, 0)
	s.World.ResourceOf.Relate(s.World, other, e)
	s.World.ResourceOf.Unrelate(s.World, other)
	s.Modes.Set(0)
	s.World.Despawn(other)
	return ty, s
}

func TestSaveWithQueuedCommandsResumes(t *testing.T) {
	ty, a := queueEveryCommand(t)
	var buf bytes.Buffer
	if err := a.Save(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"Cmds":[{`) {
		t.Fatal("the save holds no queued commands")
	}
	c, err := engine.Resume(&ty.r, toyData(toyActions), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if c.Hash() != a.Hash() {
		t.Fatal("resumed state hashes differently from the saved one")
	}
	for range 6 {
		errA, errC := a.Step(core.Input{}), c.Step(core.Input{})
		if (errA == nil) != (errC == nil) {
			t.Fatalf("original returned %v, resumed %v", errA, errC)
		}
	}
	if c.Hash() != a.Hash() {
		t.Fatal("resumed simulation diverged from the original")
	}
}

func TestTamperedSaveReturnsErrors(t *testing.T) {
	ty, s := queueEveryCommand(t)
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	tamper := map[string]func(cmds []any){
		"unknown command kind":   func(cmds []any) { cmds[0].(map[string]any)["Kind"] = 99 },
		"unknown component name": func(cmds []any) { cmds[0].(map[string]any)["Name"] = "no_such_component" },
		"relation not a relation": func(cmds []any) {
			for _, c := range cmds {
				if c.(map[string]any)["Kind"] == float64(world.CommandRelate) {
					c.(map[string]any)["Name"] = "hp"
				}
			}
		},
		"wrong value type": func(cmds []any) {
			for _, c := range cmds {
				if _, ok := c.(map[string]any)["V"]; ok {
					c.(map[string]any)["V"] = "not a value"
				}
			}
		},
	}
	for name, change := range tamper {
		var doc map[string]any
		if err := json.Unmarshal(buf.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		change(doc["Cmds"].([]any))
		bad, _ := json.Marshal(doc)
		func() {
			defer func() {
				if r := recover(); r != nil {
					t.Errorf("%s: Resume panicked: %v", name, r)
				}
			}()
			if _, err := engine.Resume(&ty.r, toyData(toyActions), bytes.NewReader(bad)); err == nil {
				t.Errorf("%s: Resume accepted the save", name)
			}
		}()
	}
}

func TestBadReferencesReturnNil(t *testing.T) {
	_, s, _ := newToy(t)
	var none core.Reference[templates.TemplateDefinition]
	if content.Get(s.Content, none) != nil {
		t.Fatal("the zero reference found a definition")
	}
	// A reference of one kind read as another kind finds nothing.
	swing, _ := content.Lookup[actions.ActionDefinition](s.Content, "swing")
	if got := content.Get(s.Content, core.Reference[templates.TemplateDefinition](swing)); got != nil {
		t.Fatalf("an action reference read as a template found %v", got)
	}
}
