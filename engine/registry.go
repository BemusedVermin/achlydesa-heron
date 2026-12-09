// Package engine is a headless, deterministic simulation core that provides patterns and no instances of them: it composes the subsystems (world, events, actions, content, templates, rules and the attached modules) into an Engine whose fields expose each of them.
package engine

import (
	"errors"

	"github.com/BemusedVermin/achlydesa-heron/engine/actions"
	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/events"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/sealing"
	"github.com/BemusedVermin/achlydesa-heron/engine/module"
	"github.com/BemusedVermin/achlydesa-heron/engine/rules"
	"github.com/BemusedVermin/achlydesa-heron/engine/templates"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

// Registry collects a game's types and Go logic before Load, one schema per subsystem; its zero value is ready to use, and the first successful Load or Resume seals it, so every later registration returns an error, and a sealed registry can still build any number of engines.
type Registry struct {
	ready   bool
	initErr error
	guard   sealing.Guard

	world     world.Schema
	content   content.Schema
	events    events.Schema
	modules   module.Schema
	rules     rules.Schema
	actions   actions.Handles
	templates templates.Handles
}

// init registers what every engine has, first and in a fixed order, because table, kind and event numbers are part of the state hash.
func (r *Registry) init() error {
	if r.ready {
		return r.initErr
	}
	r.ready = true
	r.world.Guard(&r.guard)
	r.content.Guard(&r.guard)
	r.events.Guard(&r.guard)
	r.modules.Guard(&r.guard)
	r.rules.Guard(&r.guard)
	r.world.ResourceOf()
	r.initErr = actions.RegisterTables(&r.actions, &r.world, &r.content)
	_, err := r.world.RegisterScoped()
	r.initErr = errors.Join(r.initErr, err,
		templates.Register(&r.templates, &r.world, &r.content),
		actions.RegisterTriggers(&r.actions, &r.content, &r.events))
	r.rules.Link(&r.events)
	return r.initErr
}

// World returns the schema that component, relation and mode types are registered in.
func (r *Registry) World() *world.Schema { r.init(); return &r.world }

// Content returns the schema that definition kinds are registered in.
func (r *Registry) Content() *content.Schema { r.init(); return &r.content }

// Events returns the schema that event types and presentation feeds are registered in.
func (r *Registry) Events() *events.Schema { r.init(); return &r.events }

// Modules returns the schema that attached modules, such as a space, are registered in.
func (r *Registry) Modules() *module.Schema { r.init(); return &r.modules }

// Rules returns the schema that checks, claims, effects, policies, systems and reactions are registered in.
func (r *Registry) Rules() *rules.Schema { r.init(); return &r.rules }

// Actions returns the handles of the action tables, kinds and the interrupted event.
func (r *Registry) Actions() *actions.Handles { r.init(); return &r.actions }

// Templates returns the handles of the template table and kind.
func (r *Registry) Templates() *templates.Handles { r.init(); return &r.templates }
