package engine

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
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

// nudge is an input event.
type nudge struct {
	Who   core.Entity
	Value int32
}

type toy struct {
	r       Registry
	hp      world.Table[hp]
	limb    world.Table[limb]
	poke    events.Event[poke]
	nudge   events.Event[nudge]
	nudged  []string // "source:value" of each nudge a reaction saw, in delivery order
	seen    int32    // the last nudge's value, as the policy saw it
	log     []string
	hits    int
	want    int
	swing   core.Reference[actions.ActionDefinition]
	post    core.Entity   // a world resource the "hold" action claims
	last    int32         // the last nudge's value, written by its reaction
	fail    error         // what the plan policy returns
	stopped []core.Entity // agents of delivered Interrupted events, in order
}

// testModule is an attached module that records what it is told and what the test places in it.
type testModule struct {
	Placed       map[string]float32
	queries      uint64
	binds        int
	placedAtBind int
	contentSeen  bool
	bindErr      error
	bound        *world.World
	despawned    []core.Entity
}

func newTestModule() *testModule { return &testModule{Placed: map[string]float32{}} }

func (m *testModule) Place(e core.Entity, x float32) {
	b, _ := e.MarshalJSON()
	m.Placed[string(b)] = x
}
func (m *testModule) Snapshot() ([]byte, error) { return json.Marshal(m.Placed) }
func (m *testModule) Restore(data []byte) error { return json.Unmarshal(data, &m.Placed) }
func (m *testModule) Hash() uint64              { return uint64(len(m.Placed)) }
func (m *testModule) Despawn(e core.Entity)     { m.despawned = append(m.despawned, e) }
func (m *testModule) Counters(buf []module.Count) []module.Count {
	return append(buf, module.Count{Name: "queries", Total: m.queries})
}
func (m *testModule) Bind(b module.Binding) error {
	m.binds++
	m.placedAtBind = len(m.Placed)
	m.bound = b.World
	_, m.contentSeen = content.Lookup[templates.TemplateDefinition](b.Content, "body")
	return m.bindErr
}

// carried returns e as engine c's own, the way a game carries an entity over Save and Resume: through its JSON encoding.
func carried(c *Engine, e core.Entity) core.Entity {
	var decoded core.Entity
	if b, err := e.MarshalJSON(); err != nil || decoded.UnmarshalJSON(b) != nil {
		return core.Entity{}
	}
	return c.World.Adopt(decoded)
}

func mustStep(t *testing.T, s *Engine) {
	t.Helper()
	if err := s.Step(); err != nil {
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

func newToy(t *testing.T) (*toy, *Engine, core.Entity) {
	t.Helper()
	return newToyIn(t, nil)
}

// newToyIn builds the toy with a module factory, or no module if it is nil; the module places the body at 3.
func newToyIn(t *testing.T, newModule func() *testModule, opts ...LoadOption) (*toy, *Engine, core.Entity) {
	t.Helper()
	ty := &toy{}
	r := &ty.r
	if newModule != nil {
		if err := module.Register(r.Modules(), "test", newModule); err != nil {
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
	if ty.nudge, err = events.RegisterInput(r.Events(), "nudge", func(n nudge) core.Entity { return n.Who }); err != nil {
		t.Fatal(err)
	}
	// Claims the first free arm, or a busy one so that the claim conflicts.
	err = rules.Claim(r.Rules(), "one_arm", func(c *rules.Context, _ struct{}, cl *actions.Claims) error {
		var first core.Entity
		for part := range c.World.Resources(c.Agent) {
			if first.IsZero() {
				first = part
			}
			if c.Actions.Free(part) {
				cl.Own = append(cl.Own, part)
				return nil
			}
		}
		cl.Own = append(cl.Own, first)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// Names a part the agent doesn't have, so the action must not start.
	if err := rules.Claim(r.Rules(), "missing", func(c *rules.Context, _ struct{}, cl *actions.Claims) error {
		cl.Own = append(cl.Own, core.Entity{})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := rules.Claim(r.Rules(), "self_claim", func(c *rules.Context, _ struct{}, cl *actions.Claims) error {
		cl.Own = append(cl.Own, c.Agent)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := rules.Claim(r.Rules(), "post", func(c *rules.Context, _ struct{}, cl *actions.Claims) error {
		cl.World = append(cl.World, ty.post)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "log", func(c *rules.Context, p logParameters) error {
		ty.log = append(ty.log, p.Msg)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	err = rules.Effect(r.Rules(), "hit", func(c *rules.Context, _ struct{}) error {
		if c.Mark(c.Agent) {
			ty.hits++
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = rules.Policy(r.Rules(), "plan", func(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
		ty.seen = ty.last
		for ; ty.want > 0; ty.want-- {
			buf = append(buf, actions.Intent{Action: ty.swing})
		}
		return buf, ty.fail
	})
	if err != nil {
		t.Fatal(err)
	}
	err = errors.Join(
		rules.On(r.Rules(), ty.nudge, func(c *rules.Context, n nudge) error {
			source, _ := c.Events.Source()
			ty.nudged = append(ty.nudged, fmt.Sprintf("%d:%d", source, n.Value))
			ty.last = n.Value
			return nil
		}, 0),
		rules.On(r.Rules(), ty.poke, func(c *rules.Context, p poke) error {
			ty.log = append(ty.log, "r0"+p.Tag)
			return nil
		}, 0),
		rules.On(r.Rules(), ty.poke, func(c *rules.Context, p poke) error {
			ty.log = append(ty.log, "r5"+p.Tag)
			return nil
		}, 5),
		rules.On(r.Rules(), r.Actions().Interrupted, func(c *rules.Context, i actions.Interrupted) error {
			ty.log = append(ty.log, "interrupted")
			ty.stopped = append(ty.stopped, i.Agent)
			return nil
		}, 0),
	)
	if err != nil {
		t.Fatal(err)
	}

	s, err := Load(r, toyData(toyActions), 7, opts...)
	if err != nil {
		t.Fatal(err)
	}
	ty.swing, _ = content.Lookup[actions.ActionDefinition](s.Content, "swing")
	body, _ := content.Lookup[templates.TemplateDefinition](s.Content, "body")
	e, err := s.Templates.Spawn(body)
	if err != nil {
		t.Fatal(err)
	}
	if m, ok := module.Find[*testModule](s.Modules); ok {
		m.Place(e, 3)
	}
	mustStep(t, s)
	return ty, s, e
}

func running(s *Engine, e core.Entity) int {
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
	ty, s, body := newToyIn(t, newTestModule)
	check := func(want Counters) {
		t.Helper()
		if got := s.Probe.Counters(); got != want {
			t.Fatalf("tick %d counters %+v, want %+v", s.Tick()-1, got, want)
		}
	}
	check(Counters{})
	ty.want = 2
	m, _ := module.Find[*testModule](s.Modules)
	m.queries += 2
	mustStep(t, s)
	check(Counters{ActionsStarted: 2, WheelSize: 2})
	if got := s.Probe.ModuleCounters(nil); !slices.Equal(got, []ModuleCount{{Module: "test", Name: "queries", Count: 2}}) {
		t.Fatalf("module counters %+v, want 2 queries", got)
	}
	mustStep(t, s)
	mustStep(t, s)
	check(Counters{WheelSize: 2}) // tick 3: both moved through the 0-tick phase into phase 2
	s.Actions.Interrupt(body, ty.swing)
	mustStep(t, s)
	check(Counters{ActionsEnded: 2, WheelSize: 2}) // stale entries stay until their bucket comes up
	mustStep(t, s)
	mustStep(t, s)
	check(Counters{})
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
	sub, _ := s.Templates.Spawn(armT)
	ty.post, _ = s.Templates.Spawn(armT)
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
		if len(s.worldController.OwnedBy(e)) > 0 {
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
	var r Registry
	if _, err := world.Component[hp](r.World(), "hp"); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "log", func(c *rules.Context, p logParameters) error { return nil }); err != nil {
		t.Fatal(err)
	}
	_, err := Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[action.x]\n\n[[action.x.phase]]\nticks = 1\ntcks = 2\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), "a.toml:5") {
		t.Fatalf("unknown field error %v, want it at a.toml:5", err)
	}
	_, err = Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[action.x]\n[[action.x.phase]]\nstart = [ { use = \"nope\" } ]\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), `unknown effect "nope"`) {
		t.Fatalf("unknown name error %v", err)
	}
	_, err = Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[action.x]\n[[action.x.phase]]\nticks = 1\n\n[action.y]\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), "a.toml:5") || !strings.Contains(err.Error(), "no phases") {
		t.Fatalf("phaseless action error %v, want it at a.toml:5", err)
	}
	_, err = Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.x]\n\n[[template.x.trigger]]\non = \"interrupted\"\n")}}, 1)
	if err == nil || !strings.Contains(err.Error(), "t.toml") || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("unnamed trigger error %v, want it at t.toml line 3", err)
	}
	_, err = Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[template.t]\nhp = 1\nbogus = 2\n")}}, 1)
	if err == nil || !strings.HasPrefix(err.Error(), `a.toml:3: template "t": unknown component "bogus"`) {
		t.Fatalf("unknown component error %v, want it at a.toml:3", err)
	}
	many := "[template.y]\n\n[template.x]\n" + strings.Repeat("[[template.x.child]]\ntemplate = \"y\"\nrelate = \"resource_of\"\n", 65)
	_, err = Load(&r, fstest.MapFS{"t.toml": {Data: []byte(many)}}, 1)
	if err == nil || !strings.Contains(err.Error(), "t.toml:196: ") || !strings.Contains(err.Error(), "65 children") {
		t.Fatalf("too many own resources error %v, want it at the 65th child, t.toml:196", err)
	}
}

func TestOnForeignEventsErrors(t *testing.T) {
	var a, b Registry
	ev, err := events.Register(a.Events(), "poke", func(p poke) core.Entity { return p.Who })
	if err != nil {
		t.Fatal(err)
	}
	if err := rules.On(b.Rules(), ev, func(*rules.Context, poke) error { return nil }, 0); err == nil {
		t.Fatal("On accepted an events handle from another registry")
	}
	if err := rules.On(b.Rules(), events.Event[poke]{}, func(*rules.Context, poke) error { return nil }, 0); err == nil {
		t.Fatal("On accepted a zero events handle")
	}
}

func TestEntityOfAnotherEngineIsRefused(t *testing.T) {
	ty, s, body := newToy(t)
	other, err := Load(&ty.r, toyData(toyActions), 7)
	if err != nil {
		t.Fatal(err)
	}
	template, _ := content.Lookup[templates.TemplateDefinition](other.Content, "body")
	if _, err := other.Templates.Spawn(template); err != nil {
		t.Fatal(err)
	}
	mustStep(t, other)
	if own := carried(other, body); !other.World.Alive(own) || own == body {
		t.Fatal("the other engine has no entity of the same ID and generation to alias")
	}
	if other.World.Alive(body) || other.Actions.Agents.Has(other.World, body) || !other.World.Adopt(body).IsZero() {
		t.Fatal("an engine accepted an entity of another engine")
	}
	if !s.World.Alive(body) || s.World.Adopt(body) != body {
		t.Fatal("an engine refused its own entity")
	}
}

func TestResourcesAfterUnrelateAndResume(t *testing.T) {
	ty, s, body := newToy(t)
	resume := func() *Engine {
		var buf bytes.Buffer
		if err := s.Save(&buf); err != nil {
			t.Fatal(err)
		}
		c, err := Resume(&ty.r, toyData(toyActions), &buf)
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
	list := func(c *Engine) []core.Entity {
		var got []core.Entity
		for r := range c.World.Resources(carried(c, body)) {
			got = append(got, carried(s, r))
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
	owner, _ := s.Templates.Spawn(arm)
	var parts []core.Entity
	for range 4 {
		p, _ := s.Templates.Spawn(arm)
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
	owner, _ := s.Templates.Spawn(arm)
	part, _ := s.Templates.Spawn(arm)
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
	if err := s.Step(); err == nil || !strings.Contains(err.Error(), "not the agent's resource") {
		t.Fatalf("invalid claim gave %v", err)
	}
	if n := running(s, body); n != 0 {
		t.Fatalf("running %d actions after an invalid claim, want 0", n)
	}
	if err := s.Actions.Agents.Add(s.World, body, actions.Agent{}); err == nil {
		t.Fatal("adding a core component returned no error")
	}
}

func TestInputDeliveredBySourceBeforeSystems(t *testing.T) {
	ty, s, body := newToy(t)
	for _, in := range []struct {
		source Source
		value  int32
	}{{2, 1}, {1, 2}, {2, 3}} {
		if err := Inject(s, in.source, ty.nudge, nudge{Who: body, Value: in.value}); err != nil {
			t.Fatal(err)
		}
	}
	if err := Inject(s, 0, ty.poke, poke{}); err == nil {
		t.Fatal("injected an event not registered as input")
	}
	mustStep(t, s)
	if want := []string{"1:2", "2:1", "2:3"}; !slices.Equal(ty.nudged, want) || ty.seen != 3 {
		t.Fatalf("delivered %v, policy saw %d; want %v and the last value the same tick", ty.nudged, ty.seen, want)
	}
	if _, err := events.RegisterInput(ty.r.Events(), "list", func(struct{ L []int }) core.Entity { return core.Entity{} }); err == nil {
		t.Fatal("an input event holding a slice registered")
	}
}

func TestOldSaveFormatRejected(t *testing.T) {
	ty, s, _ := newToy(t)
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	old := strings.Replace(buf.String(), `"Format":5`, `"Format":4`, 1)
	_, err := Resume(&ty.r, toyData(toyActions), strings.NewReader(old))
	if err == nil || !strings.Contains(err.Error(), "format 4") || !strings.Contains(err.Error(), "want 5") {
		t.Fatalf("old save gave %v", err)
	}
}

func TestSharedInlineTriggerName(t *testing.T) {
	var r Registry
	if _, err := events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who }); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "log", func(c *rules.Context, p logParameters) error { return nil }); err != nil {
		t.Fatal(err)
	}
	tmpl := func(name string, priority int) string {
		return fmt.Sprintf("[template.%s]\n\n[[template.%s.trigger]]\nname = \"shared\"\non = \"poke\"\npriority = %d\nrun = [ { use = \"log\", msg = \"x\" } ]\n", name, name, priority)
	}
	s, err := Load(&r, fstest.MapFS{"a.toml": {Data: []byte(tmpl("a", 1))}, "b.toml": {Data: []byte(tmpl("b", 1))}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	// Both templates name one trigger definition, so spawning either attaches the same one.
	for _, name := range []string{"a", "b"} {
		ref, _ := content.Lookup[templates.TemplateDefinition](s.Content, name)
		e, _ := s.Templates.Spawn(ref)
		mustStep(t, s)
		got := s.Actions.Triggers.Get(s.World, e).All(nil)
		if len(got) != 1 || content.Name(s.Content, got[0]) != "shared" {
			t.Fatalf("template %s attached %v", name, got)
		}
	}
	_, err = Load(&r, fstest.MapFS{"a.toml": {Data: []byte(tmpl("a", 1))}, "b.toml": {Data: []byte(tmpl("b", 2))}}, 1)
	if err == nil || !strings.Contains(err.Error(), "b.toml") || !strings.Contains(err.Error(), "line 3") {
		t.Fatalf("conflicting shared trigger gave %v, want it at b.toml line 3", err)
	}
}

func TestInlineTriggerListedTwice(t *testing.T) {
	var r Registry
	if _, err := events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who }); err != nil {
		t.Fatal(err)
	}
	trig := "\n[[template.a.trigger]]\nname = \"dup\"\non = \"poke\"\n"
	_, err := Load(&r, fstest.MapFS{"a.toml": {Data: []byte("[template.a]\n" + trig + trig)}}, 1)
	if err == nil || !strings.Contains(err.Error(), "a.toml") || !strings.Contains(err.Error(), "line 7") {
		t.Fatalf("repeated inline trigger gave %v, want it at a.toml line 7", err)
	}
}

func TestSystemReservedName(t *testing.T) {
	var r Registry
	noop := func(*rules.Environment, *rand.Rand) error { return nil }
	if err := rules.System(r.Rules(), "commit", actions.Decide, nil, noop); err == nil {
		t.Fatal("system named commit registered without error")
	}
	if err := rules.Effect(r.Rules(), "begin", func(*rules.Context, struct{}) error { return nil }); err == nil {
		t.Fatal("effect named begin registered without error")
	}
	if err := rules.System(r.Rules(), "move", actions.Decide, nil, noop); err != nil {
		t.Fatal(err)
	}
	if err := rules.Effect(r.Rules(), "move", func(*rules.Context, struct{}) error { return nil }); err == nil {
		t.Fatal("effect sharing a system's name registered without error")
	}
	if err := rules.Check(r.Rules(), "near", func(*rules.Context, struct{}) (bool, error) { return true, nil }); err != nil {
		t.Fatal(err)
	}
	if err := rules.System(r.Rules(), "near", actions.Decide, nil, noop); err == nil {
		t.Fatal("system sharing a check's name registered without error")
	}
}

func TestUnsaveableComponentRejected(t *testing.T) {
	var r Registry
	if _, err := world.Component[struct{ M map[string]int }](r.World(), "bag"); err == nil {
		t.Fatal("component with a map field registered without error")
	}
	if _, err := world.Component[struct{ C core.CheckReference }](r.World(), "held_check"); err == nil {
		t.Fatal("component with a CheckReference field registered without error")
	}
}

func TestUnsaveableEventRejected(t *testing.T) {
	var r Registry
	if _, err := events.Register(r.Events(), "bag", func(struct{ M map[string]int }) core.Entity { return core.Entity{} }); err == nil {
		t.Fatal("event with a map field registered without error")
	}
}

func TestInputHistoryKeepsLastTicks(t *testing.T) {
	var r Registry
	input, err := events.RegisterInput(r.Events(), "nudge", func(n nudge) core.Entity { return n.Who })
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(&r, fstest.MapFS{}, 1, InputHistory(3))
	if err != nil {
		t.Fatal(err)
	}
	for i := range 5 {
		if err := Inject(s, 7, input, nudge{Value: int32(i)}); err != nil {
			t.Fatal(err)
		}
		mustStep(t, s)
	}
	inputs := func(s *Engine) string {
		t.Helper()
		var buf bytes.Buffer
		if err := s.Save(&buf); err != nil {
			t.Fatal(err)
		}
		var f struct{ Inputs json.RawMessage }
		if err := json.Unmarshal(buf.Bytes(), &f); err != nil {
			t.Fatal(err)
		}
		return string(f.Inputs)
	}
	got := inputs(s)
	if want := `[[{"S":7,"T":"nudge","V":[[0,0],2]}],[{"S":7,"T":"nudge","V":[[0,0],3]}],[{"S":7,"T":"nudge","V":[[0,0],4]}]]`; got != want {
		t.Fatalf("saved input %s, want the last three ticks %s", got, want)
	}
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	c, err := Resume(&r, fstest.MapFS{}, &buf, InputHistory(3))
	if err != nil {
		t.Fatal(err)
	}
	if again := inputs(c); again != got {
		t.Fatalf("resumed input %s, want %s", again, got)
	}
}

func TestModuleResumedAndBoundOnce(t *testing.T) {
	ty, s, _ := newToyIn(t, newTestModule)
	m, _ := module.Find[*testModule](s.Modules)
	if m.binds != 1 || m.placedAtBind != 0 || !m.contentSeen || m.bound != s.World || len(m.Placed) != 1 {
		t.Fatalf("after Load: %d binds, %d placed at bind, content seen %v, %d placed", m.binds, m.placedAtBind, m.contentSeen, len(m.Placed))
	}
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	save := buf.Bytes()
	c, err := Resume(&ty.r, toyData(toyActions), bytes.NewReader(save))
	if err != nil {
		t.Fatal(err)
	}
	mc, _ := module.Find[*testModule](c.Modules)
	if mc == m || mc.binds != 1 || mc.placedAtBind != 1 || c.Hash() != s.Hash() {
		t.Fatalf("after Resume: shared %v, %d binds, %d placed at bind, hash matches %v", mc == m, mc.binds, mc.placedAtBind, c.Hash() == s.Hash())
	}
	m.Place(core.Entity{}, 1)
	if c.Hash() == s.Hash() {
		t.Fatal("the module's hash is not in the engine's")
	}
	bad := strings.Replace(string(save), `"Name":"test"`, `"Name":"gone"`, 1)
	if _, err := Resume(&ty.r, toyData(toyActions), strings.NewReader(bad)); err == nil || !strings.Contains(err.Error(), `"test"`) {
		t.Fatalf("a save without the module gave %v", err)
	}
}

func TestModuleRegistration(t *testing.T) {
	var r Registry
	if err := module.Register(r.Modules(), "a", newTestModule); err != nil {
		t.Fatal(err)
	}
	if module.Register(r.Modules(), "a", func() *bindFailure { return nil }) == nil || module.Register(r.Modules(), "b", newTestModule) == nil {
		t.Fatal("a repeated module name or instance type registered")
	}
	if err := module.Register(r.Modules(), "b", func() *bindFailure { return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(&r, fstest.MapFS{}, 1); err == nil || !strings.Contains(err.Error(), "no instance") {
		t.Fatalf("a factory returning nil gave %v", err)
	}
	var other Registry
	if err := module.Register(other.Modules(), "b", func() *bindFailure { return &bindFailure{} }); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(&other, fstest.MapFS{}, 1); err == nil || !strings.Contains(err.Error(), "no terrain") {
		t.Fatalf("Load returned %v, want the Bind error", err)
	}
}

// bindFailure is a module whose Bind fails.
type bindFailure struct{}

func (*bindFailure) Snapshot() ([]byte, error) { return nil, nil }
func (*bindFailure) Restore([]byte) error      { return nil }
func (*bindFailure) Bind(module.Binding) error { return errors.New("no terrain") }

func TestDeterminismAndResume(t *testing.T) {
	run := func() (*toy, *Engine) {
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
	c, err := Resume(&ty.r, toyData(toyActions), &buf)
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

func TestModuleToldOfDespawnsInCascadeOrder(t *testing.T) {
	_, s, body := newToyIn(t, newTestModule)
	m, _ := module.Find[*testModule](s.Modules)
	want := append(slices.Collect(s.World.Resources(body)), body)
	s.World.Despawn(body)
	if len(m.despawned) != 0 {
		t.Fatal("told before the commit")
	}
	mustStep(t, s)
	if !slices.Equal(m.despawned, want) {
		t.Fatalf("told of %v, want %v", m.despawned, want)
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
	var r Registry
	explore, err1 := r.World().RegisterMode("explore")
	combat, err2 := r.World().RegisterMode("combat")
	calls := 0
	err3 := rules.Policy(r.Rules(), "fight", func(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) { calls++; return buf, nil }, combat)
	if err := errors.Join(err1, err2, err3); err != nil {
		t.Fatal(err)
	}
	s, err := Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.foe]\npolicy = \"fight\"\n")}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	foe, _ := content.Lookup[templates.TemplateDefinition](s.Content, "foe")
	e, _ := s.Templates.Spawn(foe)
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

func TestClock(t *testing.T) {
	var r Registry
	var now int64
	plain, err := Load(&r, fstest.MapFS{}, 1, Clock(func() int64 { now += 1000; return now }))
	if err != nil {
		t.Fatal(err)
	}
	mustStep(t, plain)
	if plain.Probe.Timings(nil)[0].Time != time.Microsecond {
		t.Fatalf("timings %v from a 1 µs clock", plain.Probe.Timings(nil))
	}
}

func TestLimits(t *testing.T) {
	for _, bad := range []Limits{{RunningActions: 0, WorldClaims: 4, OwnResources: 64}, {RunningActions: 16, WorldClaims: -1, OwnResources: 64}, {RunningActions: 16, WorldClaims: 4, OwnResources: 65}} {
		if _, err := Load(&Registry{}, fstest.MapFS{}, 1, WithLimits(bad)); err == nil {
			t.Fatalf("limits %+v loaded", bad)
		}
	}
	one := DefaultLimits()
	one.RunningActions, one.OwnResources = 1, 2
	ty, s, body := newToyIn(t, nil, WithLimits(one))
	ty.want = 2
	mustStep(t, s)
	if n := running(s, body); n != 1 {
		t.Fatalf("running %d actions under a limit of 1", n)
	}
	arm, _ := content.Lookup[templates.TemplateDefinition](s.Content, "arm")
	extra, _ := s.Templates.Spawn(arm)
	mustStep(t, s)
	s.World.ResourceOf.Relate(s.World, extra, body)
	if err := s.Step(); err == nil || !strings.Contains(err.Error(), "at most 2 own resources") {
		t.Fatalf("a third own resource under a limit of 2 gave %v", err)
	}
	var buf bytes.Buffer
	if err := s.Save(&buf); err != nil {
		t.Fatal(err)
	}
	if _, err := Resume(&ty.r, toyData(toyActions), &buf); err == nil {
		t.Fatal("resumed a save made under other limits")
	}
}

// apply applies the queued commands outside a tick and returns the errors they met.
func apply(s *Engine) (errs []error) {
	s.log.Apply(func(err error) { errs = append(errs, err) }, s.halted)
	return errs
}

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
	var r Registry
	var post core.Entity
	var flinch core.Reference[actions.ActionDefinition]
	err := errors.Join(
		rules.Policy(r.Rules(), "idle", func(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) { return buf, nil }),
		rules.Effect(r.Rules(), "strike", func(c *rules.Context, p reachParameters) error {
			c.Actions.Start(actions.Intent{Agent: c.Intent.Object, Action: flinch, Object: c.Agent})
			return nil
		}),
		rules.Claim(r.Rules(), "grab", func(c *rules.Context, _ struct{}, cl *actions.Claims) error {
			cl.World = append(cl.World, post)
			return nil
		}),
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
	s, err := Load(&r, data, 1)
	if err != nil {
		t.Fatal(err)
	}
	fighter, _ := content.Lookup[templates.TemplateDefinition](s.Content, "fighter")
	postT, _ := content.Lookup[templates.TemplateDefinition](s.Content, "post")
	strike, _ := content.Lookup[actions.ActionDefinition](s.Content, "strike")
	flinch, _ = content.Lookup[actions.ActionDefinition](s.Content, "flinch")
	a, _ := s.Templates.Spawn(fighter)
	b, _ := s.Templates.Spawn(fighter)
	post, _ = s.Templates.Spawn(postT)
	mustStep(t, s)
	tick := s.Tick()
	s.Actions.Start(actions.Intent{Agent: a, Action: strike, Object: b})
	mustStep(t, s)
	h := s.Actions.Held.Get(s.World, post)
	st, _ := s.Actions.Running.Get(s.World, b).State(s.Actions, 0, nil)
	if h == nil || h.Agent() != b || running(s, b) != 1 || st.Elapsed != 1 || st.Intent.Object != a || s.Tick() != tick+1 {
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
	owner, _ := s.Templates.Spawn(arm)
	var parts []core.Entity
	for range 6 {
		p, _ := s.Templates.Spawn(arm)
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
	c, err := Resume(&ty.r, toyData(toyActions), &buf)
	if err != nil {
		t.Fatal(err)
	}
	var after []core.Entity
	for r := range c.World.Resources(carried(c, owner)) {
		after = append(after, carried(s, r))
	}
	if !slices.Equal(after, before) {
		t.Fatalf("resources %v after Resume, want %v", after, before)
	}
}

// queueEveryCommand queues one command of every kind a game can issue, without committing them.
func queueEveryCommand(t *testing.T) (*toy, *Engine) {
	t.Helper()
	ty, s, e := newToy(t)
	body, _ := content.Lookup[templates.TemplateDefinition](s.Content, "body")
	trigger, _ := content.Lookup[actions.TriggerDefinition](s.Content, "arm_poke")
	other, _ := s.Templates.Spawn(body)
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
	c, err := Resume(&ty.r, toyData(toyActions), &buf)
	if err != nil {
		t.Fatal(err)
	}
	if c.Hash() != a.Hash() {
		t.Fatal("resumed state hashes differently from the saved one")
	}
	for range 6 {
		errA, errC := a.Step(), c.Step()
		if (errA == nil) != (errC == nil) {
			t.Fatalf("original returned %v, resumed %v", errA, errC)
		}
	}
	if c.Hash() != a.Hash() {
		t.Fatal("resumed simulation diverged from the original")
	}
}

func TestRuleErrorStopsTheTickAndFailsTheEngine(t *testing.T) {
	ty, s, _ := newToy(t)
	mustStep(t, s)
	boom := errors.New("boom")
	ty.fail, ty.want = boom, 1
	tick := s.Tick()
	err := s.Step()
	var re *RuleError
	if !errors.As(err, &re) || !errors.Is(err, boom) || re.Tick != tick || re.System != "decide" || re.Rule != `policy "plan"` {
		t.Fatalf("Step returned %v, want boom from policy plan in decide at tick %d", err, tick)
	}
	if s.Tick() != tick || len(ty.log) != 0 {
		t.Fatal("the tick went on after the error")
	}
	ty.fail = nil
	if again := s.Step(); again != err {
		t.Fatalf("the next Step returned %v, want the same error", again)
	}
	if s.Hash() == 0 || !errors.Is(s.Save(io.Discard), boom) {
		t.Fatal("want Hash to work and Save to refuse a failed engine")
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
			if _, err := Resume(&ty.r, toyData(toyActions), bytes.NewReader(bad)); err == nil {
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

type bond struct{ world.RelationMarker }

type handles struct {
	hp   world.Table[hp]
	bond world.Links[bond]
	poke events.Event[poke]
	feed events.Feed[poke]
}

func newHandles(t *testing.T, extra int) (*handles, *Engine) {
	t.Helper()
	var r Registry
	h := &handles{}
	var err error
	for i := range extra {
		if _, err = world.Component[limb](r.World(), fmt.Sprintf("limb%d", i)); err != nil {
			break
		}
	}
	if err == nil {
		h.hp, err = world.Component[hp](r.World(), "hp")
	}
	if err == nil {
		h.bond, err = world.Relation[bond](r.World(), "bond")
	}
	if err == nil {
		h.poke, err = events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who })
	}
	if err == nil {
		h.feed, err = events.RegisterFeed[poke](r.Events())
	}
	if err != nil {
		t.Fatal(err)
	}
	s, err := Load(&r, fstest.MapFS{"t.toml": {Data: []byte("[template.t]\nhp = { v = 1 }\n")}}, 1)
	if err != nil {
		t.Fatal(err)
	}
	return h, s
}

// spawnOne returns a live entity of the engine.
func spawnOne(t *testing.T, s *Engine) core.Entity {
	t.Helper()
	def, _ := content.Lookup[templates.TemplateDefinition](s.Content, "t")
	e, err := s.Templates.Spawn(def)
	if err != nil {
		t.Fatal(err)
	}
	mustStep(t, s)
	return e
}

func TestHandlesOfAnotherRegistryAreSafe(t *testing.T) {
	// With no extra tables the handles have the same numbers as the other registry's; with extra ones they lie past its end.
	for _, extra := range []int{0, 3} {
		a, _ := newHandles(t, extra)
		_, sb := newHandles(t, 0)
		e := spawnOne(t, sb)
		if got := a.hp.Get(sb.World, e); got != nil || a.hp.Has(sb.World, e) {
			t.Fatal("a foreign table read a component")
		}
		if a.hp.Add(sb.World, e, hp{V: 1}) == nil || a.hp.Remove(sb.World, e) == nil {
			t.Fatal("a foreign table queued a change without an error")
		}
		a.bond.Relate(sb.World, e, e)
		a.bond.Unrelate(sb.World, e)
		if !a.bond.Target(sb.World, e).IsZero() {
			t.Fatal("a foreign relation found a target")
		}
		for range world.Query1(sb.World, a.hp) {
			t.Fatal("a foreign query yielded")
		}
		for range world.Query2(sb.World, a.hp, a.hp) {
			t.Fatal("a foreign query yielded")
		}
		for range world.Query3(sb.World, a.hp, a.hp, a.hp) {
			t.Fatal("a foreign query yielded")
		}
		for range world.Query4(sb.World, a.hp, a.hp, a.hp, a.hp) {
			t.Fatal("a foreign query yielded")
		}
		a.poke.Emit(sb.Events, poke{})
		a.feed.Present(sb.Events, poke{})
		if got := a.feed.Drain(sb.Events, nil); len(got) != 0 {
			t.Fatalf("drained %v from a foreign feed", got)
		}
		if err := sb.Step(); err != nil {
			t.Fatal(err)
		}
		var zero handles
		if zero.hp.Get(sb.World, e) != nil || zero.hp.Add(sb.World, e, hp{}) == nil || !zero.bond.Target(sb.World, e).IsZero() {
			t.Fatal("a zero handle reached a table")
		}
	}
}

func TestEntityOfAnotherWorldIsNotAlive(t *testing.T) {
	ha, sa := newHandles(t, 0)
	_, sb := newHandles(t, 0)
	var far core.Entity
	for range 50 {
		far = spawnOne(t, sa)
	}
	if sb.World.Alive(far) || ha.hp.Get(sb.World, far) != nil || !sb.World.OwnerOf(far).IsZero() {
		t.Fatal("an entity past the world's pool was alive")
	}
}

type sealedRelation struct{ world.RelationMarker }

type sealedDefinition struct{}

func TestRegistrationAfterLoadReturnsError(t *testing.T) {
	var r Registry
	ev, err := events.Register(r.Events(), "poke", func(p poke) core.Entity { return p.Who })
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Load(&r, fstest.MapFS{}, 1); err != nil {
		t.Fatal(err)
	}
	noop := func(*rules.Environment, *rand.Rand) error { return nil }
	registrations := map[string]func() error{
		"component": func() error { _, err := world.Component[hp](r.World(), "hp"); return err },
		"relation":  func() error { _, err := world.Relation[sealedRelation](r.World(), "sealed"); return err },
		"mode":      func() error { _, err := r.World().RegisterMode("play"); return err },
		"reserve":   func() error { return r.World().Reserve("key") },
		"kind":      func() error { _, err := content.Register[sealedDefinition](r.Content(), "sealed"); return err },
		"event": func() error {
			_, err := events.Register(r.Events(), "late", func(p poke) core.Entity { return p.Who })
			return err
		},
		"feed":   func() error { _, err := events.RegisterFeed[poke](r.Events()); return err },
		"module": func() error { return module.Register(r.Modules(), "m", newTestModule) },
		"input": func() error {
			_, err := events.RegisterInput(r.Events(), "input", func(n nudge) core.Entity { return n.Who })
			return err
		},
		"check": func() error {
			return rules.Check(r.Rules(), "c", func(*rules.Context, struct{}) (bool, error) { return true, nil })
		},
		"claim": func() error {
			return rules.Claim(r.Rules(), "c", func(*rules.Context, struct{}, *actions.Claims) error { return nil })
		},
		"effect": func() error { return rules.Effect(r.Rules(), "e", func(*rules.Context, struct{}) error { return nil }) },
		"policy": func() error {
			return rules.Policy(r.Rules(), "p", func(_ *rules.Context, b []actions.Intent) ([]actions.Intent, error) { return b, nil })
		},
		"schedule": func() error {
			return rules.Schedule(r.Rules(), func(_ *rules.Environment, b []core.Entity) ([]core.Entity, error) { return b, nil })
		},
		"reaction": func() error { return rules.On(r.Rules(), ev, func(*rules.Context, poke) error { return nil }, 0) },
		"system":   func() error { return rules.System(r.Rules(), "s", actions.Decide, nil, noop) },
	}
	for name, register := range registrations {
		if err := register(); !errors.Is(err, sealing.ErrSealed) {
			t.Errorf("%s registered after Load with error %v, want the sealed error", name, err)
		}
	}
}

func TestSealedRegistryBuildsManyEngines(t *testing.T) {
	var r Registry
	if _, err := r.World().RegisterMode("play"); err != nil {
		t.Fatal(err)
	}
	first, err := Load(&r, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Load(&r, fstest.MapFS{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if first.Hash() != second.Hash() {
		t.Fatal("two loads from one registry differ")
	}
	var save bytes.Buffer
	if err := first.Save(&save); err != nil {
		t.Fatal(err)
	}
	resumed, err := Resume(&r, fstest.MapFS{}, &save)
	if err != nil {
		t.Fatal(err)
	}
	if resumed.Hash() != first.Hash() {
		t.Fatal("resume from a sealed registry differs")
	}
	if _, err := r.World().RegisterMode("late"); err == nil {
		t.Fatal("registration after Resume succeeded")
	}
}
