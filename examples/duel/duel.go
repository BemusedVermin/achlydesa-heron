package main

import (
	"image/color"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
	"github.com/BemusedVermin/achlydesa-heron/render/scene"
	"github.com/hajimehoshi/ebiten/v2"
)

// Integrity is how much damage a walker can take before it falls.
type Integrity struct {
	Value float32 `toml:"value"`
	Max   float32 `toml:"max"`
}

// Limb marks an own resource as a body part.
type Limb struct {
	Arm bool `toml:"arm"`
}

// Duelist names the action a walker strikes with.
type Duelist struct {
	Strike core.Reference[actions.ActionDefinition] `toml:"strike"`
}

// InReach is the in_reach check's parameters.
type InReach struct {
	Reach float32 `toml:"reach"`
}

// ArcHit is the arc_hit effect's parameters.
type ArcHit struct {
	Reach float32 `toml:"reach"`
	Force float32 `toml:"force"`
}

// Broken is the event of an entity losing all its integrity.
type Broken struct{ Part core.Entity }

// Hit is the presentation event of a strike landing.
type Hit struct {
	Attacker, Victim core.Entity
	Left             float32
}

var (
	integrity world.Table[Integrity]
	limbs     world.Table[Limb]
	duelists  world.Table[Duelist]
	broken    events.Event[Broken]
	hits      events.Feed[Hit]
)

func register(r *engine.Registry) error {
	if err := module.Register(r.Modules(), "flat", func() *flatSpace { return &flatSpace{} }); err != nil {
		return err
	}
	var err error
	if integrity, err = world.Component[Integrity](r.World(), "integrity"); err != nil {
		return err
	}
	if limbs, err = world.Component[Limb](r.World(), "limb"); err != nil {
		return err
	}
	if duelists, err = world.Component[Duelist](r.World(), "duelist"); err != nil {
		return err
	}
	if broken, err = events.Register(r.Events(), "broken", func(b Broken) core.Entity { return b.Part }); err != nil {
		return err
	}
	if hits, err = events.RegisterFeed[Hit](r.Events()); err != nil {
		return err
	}

	if err := rules.Check(r.Rules(), "in_reach", inReach); err != nil {
		return err
	}
	if err := rules.Claim(r.Rules(), "free_arm", freeArm); err != nil {
		return err
	}
	if err := rules.Effect(r.Rules(), "arc_hit", arcHit); err != nil {
		return err
	}
	if err := rules.Policy(r.Rules(), "duel", duel); err != nil {
		return err
	}
	return rules.On(r.Rules(), broken, func(c *rules.Context, b Broken) error {
		c.World.Despawn(b.Part)
		return nil
	}, 0)
}

var near []core.Entity

func duel(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
	d := duelists.Get(c.World, c.Agent)
	flat := flatOf(c.Modules)
	at, _ := flat.At(c.Agent)
	near = flat.Near(at, seekRadius, near[:0])
	for _, other := range near {
		if other == c.Agent || !integrity.Has(c.World, other) {
			continue
		}
		return append(buf, actions.Intent{Agent: c.Agent, Action: d.Strike, Object: other}), nil
	}
	return buf, nil
}

func inReach(c *rules.Context, p InReach) (bool, error) {
	flat := flatOf(c.Modules)
	from, ok1 := flat.At(c.Agent)
	to, ok2 := flat.At(c.Intent.Object)
	return ok1 && ok2 && flat.Distance(from, to) <= p.Reach, nil
}

func freeArm(c *rules.Context, _ struct{}, claims *actions.Claims) error {
	for part := range c.World.Resources(c.Agent) {
		l := limbs.Get(c.World, part)
		if l != nil && l.Arm && c.Actions.Free(part) {
			claims.Own = append(claims.Own, part)
			return nil
		}
	}
	return nil
}

func arcHit(c *rules.Context, p ArcHit) error {
	flat := flatOf(c.Modules)
	at, _ := flat.At(c.Agent)
	near = flat.Near(at, p.Reach, near[:0])
	for _, e := range near {
		if e == c.Agent {
			continue
		}
		in := integrity.Get(c.World, e)
		if in == nil || !c.Mark(e) {
			continue
		}
		in.Value -= p.Force
		hits.Present(c.Events, Hit{Attacker: c.Agent, Victim: e, Left: in.Value})
		if in.Value <= 0 {
			broken.Emit(c.Events, Broken{Part: e})
		}
	}
	return nil
}

// The scene's look and the policy's reach: the example's game choices.
const (
	seekRadius   = 1.2 // world units within which a walker picks a target
	flashTicks   = 6   // ticks a struck walker flashes
	spriteRadius = 0.3 // walker sprite radius, world units
)

var flashColor = color.RGBA{R: 255, G: 255, B: 255, A: 255}

type duelScene struct {
	hitBuf []Hit
	struck map[core.Entity]uint64
}

// Input injects nothing: the duel takes no input.
func (sc *duelScene) Input(_ *engine.Engine, _ scene.Camera, _, _ int, buf []struct{}) []struct{} {
	return buf
}

func (sc *duelScene) Stepped(s *engine.Engine) {
	sc.hitBuf = hits.Drain(s.Events, sc.hitBuf[:0])
	for _, h := range sc.hitBuf {
		sc.struck[h.Victim] = s.Tick()
	}
}

func (sc *duelScene) DrawUI(*engine.Engine, *ebiten.Image, scene.Camera) {}

func (sc *duelScene) Sprites(s *engine.Engine, buf []scene.Sprite) []scene.Sprite {
	flat := flatOf(s.Modules)
	for e, in := range world.Query1(s.World, integrity) {
		at, ok := flat.At(e)
		if !ok {
			continue
		}
		col := color.RGBA{A: 255}
		if t, hit := sc.struck[e]; hit && s.Tick()-t < flashTicks {
			col = flashColor
		} else {
			f := max(min(in.Value/in.Max, 1), 0)
			col.R, col.G = uint8(255*(1-f)), uint8(255*f)
		}
		buf = append(buf, scene.Sprite{Entity: e, At: scene.Vector{X: at.X, Y: at.Y}, Radius: spriteRadius, Color: col})
	}
	return buf
}
