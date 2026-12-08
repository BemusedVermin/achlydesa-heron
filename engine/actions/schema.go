// Package actions owns agents and the actions they run: intents, claims on resources, timed phases and their effects, the decide, begin and advance systems, interruption, and the triggers that run effects when events happen to entities.
package actions

import (
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Builtin names a built-in system that a registered system runs after.
type Builtin uint8

// The built-in systems, in the order they run each tick.
const (
	Decide Builtin = iota
	Begin
	Advance
)

// Handles are the tables, definition kinds and event the actions subsystem registers first in every registry.
type Handles struct {
	Held        world.Table[HeldBy]
	Agents      world.Table[Agent]
	Running     world.Table[Running]
	Triggers    world.Table[Triggers]
	Interrupted events.Event[Interrupted] // emitted when an action ends before its last phase does

	ActionKind  uint16
	TriggerKind uint16
}

// RegisterTables registers the held_by, agent, running and triggers components and the action definition kind; the registry calls it right after the world's own resource_of.
func RegisterTables(h *Handles, tables *world.Schema, kinds *content.Schema) error {
	var err error
	if h.Held, err = world.CoreComponent[HeldBy](privilege.Token{}, tables, "held_by"); err != nil {
		return err
	}
	if h.Agents, err = world.CoreComponent[Agent](privilege.Token{}, tables, "agent"); err != nil {
		return err
	}
	if h.Running, err = world.CoreComponent[Running](privilege.Token{}, tables, "running"); err != nil {
		return err
	}
	if h.Triggers, err = world.CoreComponent[Triggers](privilege.Token{}, tables, "triggers"); err != nil {
		return err
	}
	h.ActionKind, err = content.Register[ActionDefinition](kinds, "action")
	return err
}

// RegisterTriggers registers the trigger definition kind and the interrupted event; the registry calls it after the template kind.
func RegisterTriggers(h *Handles, kinds *content.Schema, schema *events.Schema) error {
	var err error
	if h.TriggerKind, err = content.Register[TriggerDefinition](kinds, "trigger"); err != nil {
		return err
	}
	h.Interrupted, err = events.Register(schema, "interrupted", func(i Interrupted) core.Entity { return i.Agent })
	return err
}
