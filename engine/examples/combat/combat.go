package main

import (
	engine "github.com/BemusedVermin/achlydesa-heron/engine"
)

type Integrity struct {
	Value float32 `toml:"value"`
	Max   float32 `toml:"max"`
}

type Limb struct {
	Arm bool `toml:"arm"`
}

type Duelist struct {
	Strike engine.Ref[engine.ActionDef] `toml:"strike"`
}

type InReach struct {
	Reach float32 `toml:"reach"`
}

type ArcHit struct {
	Reach float32 `toml:"reach"`
	Force float32 `toml:"force"`
}

type Broken struct{ Part engine.Entity }

type Hit struct {
	Attacker, Victim engine.Entity
	Left             float32
}

type Fell struct{ Who engine.Entity }

var (
	integrity engine.Table[Integrity]
	limbs     engine.Table[Limb]
	duelists  engine.Table[Duelist]
	broken    engine.Events[Broken]
	hits      engine.Feed[Hit]
	falls     engine.Feed[Fell]
)

func register(r *engine.Registry) error {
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
	if falls, err = engine.Presentation[Fell](r); err != nil {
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
	return engine.On(r, broken, onBroken, 0)
}

var near []engine.Entity

func duel(c *engine.Ctx, buf []engine.Intent) []engine.Intent {
	d := duelists.Get(c.Engine, c.Agent)
	flat := flatOf(c.Engine)
	at, _ := flat.At(c.Agent)
	near = flat.Near(at, 5, near[:0])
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

func onBroken(c *engine.Ctx, b Broken) {
	engine.Despawn(c.Engine, b.Part)
	falls.Present(c.Engine, Fell{Who: b.Part})
}
