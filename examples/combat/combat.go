package main

import (
	"github.com/BemusedVermin/achlydesa-heron/engine"
	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

type Integrity struct {
	Value float32 `toml:"value"`
	Max   float32 `toml:"max"`
}

type Limb struct {
	Arm bool `toml:"arm"`
}

type Duelist struct {
	Strike core.Reference[actions.ActionDefinition] `toml:"strike"`
}

type InReach struct {
	Reach float32 `toml:"reach"`
}

type ArcHit struct {
	Reach float32 `toml:"reach"`
	Force float32 `toml:"force"`
}

type Broken struct{ Part core.Entity }

type Hit struct {
	Attacker, Victim core.Entity
	Left             float32
}

type Fell struct{ Who core.Entity }

var (
	integrity world.Table[Integrity]
	limbs     world.Table[Limb]
	duelists  world.Table[Duelist]
	broken    events.Event[Broken]
	hits      events.Feed[Hit]
	falls     events.Feed[Fell]
)

func register(r *engine.Registry) error {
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
	if falls, err = events.RegisterFeed[Fell](r.Events()); err != nil {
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
	return rules.On(r.Rules(), broken, onBroken, 0)
}

var near []core.Entity

func duel(c *rules.Context, buf []actions.Intent) ([]actions.Intent, error) {
	d := duelists.Get(c.World, c.Agent)
	flat := flatOf(c.Environment)
	at, _ := flat.At(c.Agent)
	near = flat.Near(at, 5, near[:0])
	for _, other := range near {
		if other == c.Agent || !integrity.Has(c.World, other) {
			continue
		}
		return append(buf, actions.Intent{Agent: c.Agent, Action: d.Strike, Object: other}), nil
	}
	return buf, nil
}

func inReach(c *rules.Context, p InReach) (bool, error) {
	flat := flatOf(c.Environment)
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
	flat := flatOf(c.Environment)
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

func onBroken(c *rules.Context, b Broken) error {
	c.World.Despawn(b.Part)
	falls.Present(c.Events, Fell{Who: b.Part})
	return nil
}
