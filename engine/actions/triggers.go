package actions

import (
	"fmt"
	"reflect"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/loading"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// TriggerDefinition runs effects when an event of a type happens within a scope of the entity carrying it.
type TriggerDefinition struct {
	On       EventReference         `toml:"on"`
	Scope    ScopeReference         `toml:"scope"`
	Priority int16                  `toml:"priority"`
	Run      []core.EffectReference `toml:"run"`
}

// EventReference names a registered event type.
type EventReference struct{ id uint16 } // event index + 1; 0 means none

// UnmarshalTOML decodes an event name for resolution at load.
func (r *EventReference) UnmarshalTOML(v any) error {
	res, err := loading.Resolve(loading.NamespaceEvent, nil, v)
	if err != nil {
		return err
	}
	r.id = uint16(res.ID)
	return nil
}

// Unsaveable marks the type as one a save cannot hold.
func (EventReference) Unsaveable() {}

// ID returns the event type's index plus one; 0 means none.
func (r EventReference) ID() uint16 { return r.id }

const (
	scopeSelf uint8 = iota
	scopeAny
	scopeRelation
)

// ScopeReference says whose events a trigger hears: self, any, or the target of a registered relation.
type ScopeReference struct {
	kind     uint8
	relation uint16
}

// UnmarshalTOML decodes a scope name for resolution at load.
func (r *ScopeReference) UnmarshalTOML(v any) error {
	res, err := loading.Resolve(loading.NamespaceScope, nil, v)
	if err != nil {
		return err
	}
	*r = ScopeReference{kind: uint8(res.ID), relation: uint16(res.Parameters)}
	return nil
}

// Unsaveable marks the type as one a save cannot hold.
func (ScopeReference) Unsaveable() {}

// Triggers holds the triggers attached to an entity.
type Triggers struct {
	list []core.Reference[TriggerDefinition]
}

// All appends the entity's triggers to buf and returns it.
func (t *Triggers) All(buf []core.Reference[TriggerDefinition]) []core.Reference[TriggerDefinition] {
	return append(buf, t.list...)
}

type triggerEntry struct {
	e    core.Entity
	def  uint32
	born uint64
	slot uint16
}

// TriggerIndex is every attached trigger, indexed by the event type it listens to.
type TriggerIndex struct {
	a       *Actions
	byEvent [][]triggerEntry
	intent  Intent // the intent of the trigger running, so passing it to the host does not allocate
}

// NewTriggerIndex returns the trigger index of an engine's actions; the engine wires it into the event bus and the despawn hooks.
func NewTriggerIndex(a *Actions, schema *events.Schema) (*TriggerIndex, error) {
	t := &TriggerIndex{a: a, byEvent: make([][]triggerEntry, schema.Count())}
	handlers := []struct {
		kind  world.CommandKind
		apply func(world.Command) error
	}{{world.CommandAddTrigger, t.applyAdd}, {world.CommandRemoveTrigger, t.applyRemove}}
	for _, hd := range handlers {
		err := a.dependencies.Log.Handle(hd.kind, world.CommandHandler{Apply: hd.apply, Save: t.saveCommand, Restore: t.restoreCommand})
		if err != nil {
			return nil, err
		}
	}
	resolveEvent := func(_ reflect.Type, v any) (loading.Resolved, error) {
		name, _ := v.(string)
		id, ok := schema.Index(name)
		if !ok {
			return loading.Resolved{}, fmt.Errorf("unknown event %q", name)
		}
		return loading.Resolved{ID: uint32(id) + 1}, nil
	}
	worldSchema := a.dependencies.WorldController.Schema()
	resolveScope := func(_ reflect.Type, v any) (loading.Resolved, error) {
		name, _ := v.(string)
		switch name {
		case "self":
			return loading.Resolved{ID: uint32(scopeSelf)}, nil
		case "any":
			return loading.Resolved{ID: uint32(scopeAny)}, nil
		}
		i, ok := worldSchema.Index(name)
		if !ok || !worldSchema.Info(int(i)).Relation {
			return loading.Resolved{}, fmt.Errorf("unknown scope %q: want self, any or a relation", name)
		}
		return loading.Resolved{ID: uint32(scopeRelation), Parameters: uint32(i)}, nil
	}
	if err := a.dependencies.Content.Namespace(privilege.Token{}, loading.NamespaceEvent, resolveEvent); err != nil {
		return nil, err
	}
	if err := a.dependencies.Content.Namespace(privilege.Token{}, loading.NamespaceScope, resolveScope); err != nil {
		return nil, err
	}
	return t, nil
}

func (t *TriggerIndex) ref(id uint32) core.Reference[TriggerDefinition] {
	return core.MakeReference[TriggerDefinition](privilege.Token{}, t.a.TriggerKind, id)
}

// Add queues attaching a trigger to an entity.
func (t *TriggerIndex) Add(e core.Entity, ref core.Reference[TriggerDefinition]) {
	t.a.dependencies.Log.Queue(world.Command{Kind: world.CommandAddTrigger, Index: ref.ID(), Entity: e})
}

// Remove queues detaching a trigger from an entity.
func (t *TriggerIndex) Remove(e core.Entity, ref core.Reference[TriggerDefinition]) {
	t.a.dependencies.Log.Queue(world.Command{Kind: world.CommandRemoveTrigger, Index: ref.ID(), Entity: e})
}

func (t *TriggerIndex) applyAdd(c world.Command) error {
	if t.a.dependencies.World.Alive(c.Entity) {
		t.AddNow(privilege.Token{}, c.Entity, t.ref(c.Index))
	}
	return nil
}

func (t *TriggerIndex) applyRemove(c world.Command) error {
	if t.a.dependencies.World.Alive(c.Entity) {
		t.removeNow(c.Entity, t.ref(c.Index))
	}
	return nil
}

func (t *TriggerIndex) saveCommand(c world.Command) (world.SavedCommand, error) {
	return world.SavedCommand{Name: t.a.dependencies.Content.NameOf(t.a.TriggerKind, c.Index)}, nil
}

func (t *TriggerIndex) restoreCommand(s world.SavedCommand) (world.Command, error) {
	id, ok := t.a.dependencies.Content.ID(t.a.TriggerKind, s.Name)
	if !ok {
		return world.Command{}, fmt.Errorf("engine: %s %q in the save is no longer defined", t.a.dependencies.Content.KindName(t.a.TriggerKind), s.Name)
	}
	return world.Command{Table: t.a.TriggerKind, Index: id}, nil
}

// AddNow attaches a trigger to an entity at once, for a commit that builds an entity from a template.
func (t *TriggerIndex) AddNow(_ privilege.Token, e core.Entity, ref core.Reference[TriggerDefinition]) {
	w := t.a.dependencies.World
	tr := t.a.Triggers.Get(w, e)
	if tr == nil {
		world.Put(t.a.dependencies.WorldController, t.a.Triggers, e, Triggers{})
		tr = t.a.Triggers.Get(w, e)
	} else {
		t.unindex(e, tr)
	}
	tr.list = append(tr.list, ref)
	t.index(e, tr)
}

func (t *TriggerIndex) removeNow(e core.Entity, ref core.Reference[TriggerDefinition]) {
	tr := t.a.Triggers.Get(t.a.dependencies.World, e)
	if tr == nil {
		return
	}
	t.unindex(e, tr)
	if i := slices.Index(tr.list, ref); i >= 0 {
		tr.list = slices.Delete(tr.list, i, i+1)
	}
	t.index(e, tr)
}

func (t *TriggerIndex) index(e core.Entity, tr *Triggers) {
	for slot, ref := range tr.list {
		d := content.Get(t.a.dependencies.Content, ref)
		if d == nil || d.On.id == 0 {
			continue
		}
		ev := d.On.id - 1
		t.byEvent[ev] = append(t.byEvent[ev], triggerEntry{e: e, def: ref.ID(), born: t.a.dependencies.WorldController.Born(e), slot: uint16(slot)})
	}
}

func (t *TriggerIndex) unindex(e core.Entity, tr *Triggers) {
	for _, ref := range tr.list {
		if d := content.Get(t.a.dependencies.Content, ref); d != nil && d.On.id != 0 {
			ev := d.On.id - 1
			t.byEvent[ev] = slices.DeleteFunc(t.byEvent[ev], func(x triggerEntry) bool { return x.e == e })
		}
	}
}

// Rebuild indexes every attached trigger again, after the definitions are reloaded.
func (t *TriggerIndex) Rebuild(_ privilege.Token) {
	for i := range t.byEvent {
		t.byEvent[i] = t.byEvent[i][:0]
	}
	for e, tr := range world.Query1(t.a.dependencies.World, t.a.Triggers) {
		t.index(e, tr)
	}
}

// Despawn drops a despawned entity's triggers from the index (world.Despawner).
func (t *TriggerIndex) Despawn(_ privilege.Token, e core.Entity) {
	if tr := t.a.Triggers.Get(t.a.dependencies.World, e); tr != nil {
		t.unindex(e, tr)
	}
}

func (t *TriggerIndex) inScope(sc ScopeReference, carrier, subject core.Entity) bool {
	switch sc.kind {
	case scopeSelf:
		return carrier == subject
	case scopeAny:
		return true
	default:
		return t.a.dependencies.WorldController.Target(sc.relation, carrier) == subject
	}
}

// Handlers appends the triggers listening to an event type about subject (events.HandlerSource).
func (t *TriggerIndex) Handlers(_ privilege.Token, event uint16, subject core.Entity, buf []events.Handler) []events.Handler {
	for _, x := range t.byEvent[event] {
		d := content.Get(t.a.dependencies.Content, t.ref(x.def))
		if d == nil || !t.inScope(d.Scope, x.e, subject) {
			continue
		}
		buf = append(buf, events.Handler{Priority: d.Priority, Trigger: true, Order: x.born<<16 | uint64(x.slot), Carrier: x.e, Argument: x.def})
	}
	return buf
}

// Run runs a trigger's effects for its carrier (events.HandlerSource).
func (t *TriggerIndex) Run(_ privilege.Token, h events.Handler, subject core.Entity) {
	d := content.Get(t.a.dependencies.Content, t.ref(h.Argument))
	t.intent = Intent{Agent: h.Carrier, Object: subject}
	t.a.host.RunEffects(d.Run, h.Carrier, &t.intent, 0, 0)
}

// Save writes nothing: the triggers are components, and the index is rebuilt.
func (t *TriggerIndex) Save(*snapshot.Writer) error { return nil }

// Restore rebuilds the index from the restored components.
func (t *TriggerIndex) Restore(*snapshot.Reader) error {
	t.Rebuild(privilege.Token{})
	return nil
}
