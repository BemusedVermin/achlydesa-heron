// Package templates owns the entity templates data files declare and spawning from them: components, children, triggers, agents, mode scope and placement in the space.
package templates

import (
	"fmt"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/space"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// reservedKeys are the keys of a template section that name something other than a component.
var reservedKeys = []string{"policy", "every_tick", "scope", "child", "trigger", "place"}

// TemplateDefinition spawns an entity with its components, children, triggers, mode scope and whether the space places it.
type TemplateDefinition struct {
	policy     uint16
	everyTick  bool
	components []templateValue
	children   []templateChild
	triggers   []core.Reference[actions.TriggerDefinition]
	scope      core.ModeID
	scoped     bool
	unplaced   bool // place = false: the space never places the entity
}

type templateValue struct {
	table uint16
	value any
}

type templateChild struct {
	template core.Reference[TemplateDefinition]
	relation uint16 // table index + 1; 0 means the child is not related to its parent
}

// Spawned records the template that made an entity.
type Spawned struct {
	template core.Reference[TemplateDefinition]
}

// Template returns the template that made the entity.
func (sp *Spawned) Template() core.Reference[TemplateDefinition] { return sp.template }

// Handles are the table and definition kind the templates subsystem registers.
type Handles struct {
	Spawned world.Table[Spawned]
	Kind    uint16
}

// Register registers the spawned component and the template definition kind, and reserves the template keys that are not components.
func Register(h *Handles, tables *world.Schema, kinds *content.Schema) error {
	tables.Reserve(reservedKeys...)
	var err error
	if h.Spawned, err = world.CoreComponent[Spawned](privilege.Token{}, tables, "spawned"); err != nil {
		return err
	}
	h.Kind, err = content.Register[TemplateDefinition](kinds, "template")
	return err
}

// Dependencies are what the templates subsystem is built on.
type Dependencies struct {
	World           *world.World
	WorldController *world.Controller
	Content         *content.Definitions
	Log             *world.Log
	Modes           *world.Modes
	Space           *space.Host
	Actions         *actions.Actions
	Triggers        *actions.TriggerIndex
	Fail            func(error) // records an error met during the tick
}

// Templates is one engine's spawner.
type Templates struct {
	Handles
	dependencies Dependencies
}

// New returns the spawner of an engine, and teaches its content how to load templates.
func New(h Handles, dependencies Dependencies) (*Templates, error) {
	t := &Templates{Handles: h, dependencies: dependencies}
	err := dependencies.Log.Handle(world.CommandSpawn, world.CommandHandler{Apply: t.applySpawn, Save: t.saveCommand, Restore: t.restoreCommand})
	if err != nil {
		return nil, err
	}
	err = dependencies.Content.Hook("template", content.Hooks{Key: t.checkKey, Decode: t.decode, Check: t.check})
	if err != nil {
		return nil, err
	}
	return t, nil
}

// Spawn returns a new entity now and queues its template's components, which Table.Add calls made after it override.
func (t *Templates) Spawn(ref core.Reference[TemplateDefinition], at core.Point) (core.Entity, error) {
	e, err := t.dependencies.WorldController.Spawn()
	if err != nil {
		return core.Entity{}, err
	}
	t.dependencies.Log.Queue(world.Command{Kind: world.CommandSpawn, Table: ref.Kind(), Index: ref.ID(), Entity: e, At: at})
	return e, nil
}

func (t *Templates) applySpawn(c world.Command) error {
	if t.dependencies.World.Alive(c.Entity) {
		ref := core.MakeReference[TemplateDefinition](privilege.Token{}, c.Table, c.Index)
		t.build(c.Entity, ref, c.At)
		t.place(c.Entity, ref, c.At)
	}
	return nil
}

func (t *Templates) saveCommand(c world.Command) (world.SavedCommand, error) {
	return world.SavedCommand{Name: t.dependencies.Content.NameOf(t.Kind, c.Index)}, nil
}

func (t *Templates) restoreCommand(s world.SavedCommand) (world.Command, error) {
	id, ok := t.dependencies.Content.ID(t.Kind, s.Name)
	if !ok {
		return world.Command{}, fmt.Errorf("engine: %s %q in the save is no longer defined", t.dependencies.Content.KindName(t.Kind), s.Name)
	}
	return world.Command{Table: t.Kind, Index: id}, nil
}

func (t *Templates) build(e core.Entity, ref core.Reference[TemplateDefinition], at core.Point) {
	def := content.Get(t.dependencies.Content, ref)
	if def == nil {
		return
	}
	w := t.dependencies.WorldController
	for _, v := range def.components {
		w.SetValue(v.table, e, v.value)
	}
	world.Put(w, t.Spawned, e, Spawned{template: ref})
	if def.policy != 0 {
		t.dependencies.Actions.Enroll(privilege.Token{}, e, def.policy, def.everyTick)
	}
	if def.scoped {
		t.dependencies.Modes.ScopeNow(privilege.Token{}, e, def.scope)
	}
	for _, tr := range def.triggers {
		t.dependencies.Triggers.AddNow(privilege.Token{}, e, tr)
	}
	for _, ch := range def.children {
		child := w.Create()
		t.build(child, ch.template, at)
		t.place(child, ch.template, at)
		if ch.relation != 0 {
			t.dependencies.Fail(w.Relate(child, e, ch.relation-1))
		}
	}
}

func (t *Templates) place(e core.Entity, ref core.Reference[TemplateDefinition], at core.Point) {
	if def := content.Get(t.dependencies.Content, ref); def == nil || !def.unplaced {
		t.dependencies.Space.Place(e, at)
	}
}
