package main

import (
	"image/color"

	engine "github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/render"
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
	Strike engine.Ref[engine.ActionDef] `toml:"strike"`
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
type Broken struct{ Part engine.Entity }

// Hit is the presentation event of a strike landing.
type Hit struct {
	Attacker, Victim engine.Entity
	Left             float32
}

var (
	integrity engine.Table[Integrity]
	limbs     engine.Table[Limb]
	duelists  engine.Table[Duelist]
	broken    engine.Events[Broken]
	hits      engine.Feed[Hit]
)

func register(r *engine.Registry) error {
	if err := engine.UseSpace(r, func() engine.Space { return &flatSpace{} }); err != nil {
		return err
	}
	var err error
	if integrity, err = engine.Component[Integrity](r, "integrity"); err != nil {
		return err
	}
	if limbs, err = engine.Component[Limb](r, "limb"); err != nil {
		return err
	}
	if duelists, err = engine.Component[Duelist](r, "duelist"); err != nil {
		return err
	}
	if broken, err = engine.Event(r, "broken", func(b Broken) engine.Entity { return b.Part }); err != nil {
		return err
	}
	if hits, err = engine.Presentation[Hit](r); err != nil {
		return err
	}

	if err := engine.Check(r, "in_reach", inReach); err != nil {
		return err
	}
	if err := engine.Claim(r, "free_arm", freeArm); err != nil {
		return err
	}
	if err := engine.Effect(r, "arc_hit", arcHit); err != nil {
		return err
	}
	if err := engine.Policy(r, "duel", duel); err != nil {
		return err
	}
	return engine.On(r, broken, func(c *engine.Ctx, b Broken) { engine.Despawn(c.Engine, b.Part) }, 0)
}

var near []engine.Entity

func duel(c *engine.Ctx, buf []engine.Intent) []engine.Intent {
	d := duelists.Get(c.Engine, c.Agent)
	flat := flatOf(c.Engine)
	at, _ := flat.At(c.Agent)
	near = flat.Near(at, seekRadius, near[:0])
	for _, other := range near {
		if other == c.Agent || !integrity.Has(c.Engine, other) {
			continue
		}
		to, _ := flat.At(other)
		return append(buf, engine.Intent{Agent: c.Agent, Target: other, Action: d.Strike, Aim: to})
	}
	return buf
}

func inReach(c *engine.Ctx, p InReach) bool {
	flat := flatOf(c.Engine)
	from, ok1 := flat.At(c.Agent)
	to, ok2 := flat.At(c.Intent.Target)
	return ok1 && ok2 && flat.Distance(from, to) <= p.Reach
}

func freeArm(c *engine.Ctx, _ struct{}, claims *engine.Claims) {
	for part := range engine.Resources(c.Engine, c.Agent) {
		l := limbs.Get(c.Engine, part)
		if l != nil && l.Arm && engine.Free(c.Engine, part) {
			claims.Own = append(claims.Own, part)
			return
		}
	}
}

func arcHit(c *engine.Ctx, p ArcHit) {
	flat := flatOf(c.Engine)
	at, _ := flat.At(c.Agent)
	near = flat.Near(at, p.Reach, near[:0])
	for _, e := range near {
		if e == c.Agent {
			continue
		}
		in := integrity.Get(c.Engine, e)
		if in == nil || !c.Mark(e) {
			continue
		}
		in.Value -= p.Force
		hits.Present(c.Engine, Hit{Attacker: c.Agent, Victim: e, Left: in.Value})
		if in.Value <= 0 {
			broken.Emit(c.Engine, Broken{Part: e})
		}
	}
}

// The scene's look and the policy's reach: the example's game choices.
const (
	seekRadius   = 1.2 // metres within which a walker picks a target
	flashTicks   = 6   // ticks a struck walker flashes
	spriteRadius = 0.3 // walker sprite radius, metres
)

var flashColor = color.RGBA{R: 255, G: 255, B: 255, A: 255}

type scene struct {
	hitBuf []Hit
	struck map[engine.Entity]uint64
}

func (sc *scene) Input(_ *engine.Engine, _ render.Camera, _, _ int, buf []engine.InputAction) []engine.InputAction {
	return buf
}

func (sc *scene) Stepped(s *engine.Engine) {
	sc.hitBuf = hits.Drain(s, sc.hitBuf[:0])
	for _, h := range sc.hitBuf {
		sc.struck[h.Victim] = s.Tick()
	}
}

func (sc *scene) DrawUI(*engine.Engine, *ebiten.Image, render.Camera) {}

func (sc *scene) Sprites(s *engine.Engine, buf []render.Sprite) []render.Sprite {
	flat := flatOf(s)
	for e, in := range engine.Query1(s, integrity) {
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
		buf = append(buf, render.Sprite{Entity: e, At: at, Radius: spriteRadius, Color: col})
	}
	return buf
}
