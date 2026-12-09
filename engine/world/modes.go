package world

import (
	"fmt"
	"slices"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// Scoped ties an entity to the mode it is despawned with.
type Scoped struct{ mode core.ModeID }

// Mode returns the mode the entity is despawned with.
func (sc *Scoped) Mode() core.ModeID { return sc.mode }

// ScopedIn returns a Scoped value for a mode, for the subsystem that builds entities.
func ScopedIn(mode core.ModeID) Scoped { return Scoped{mode: mode} }

// RegisterMode registers a mode; the first one registered is the mode a new simulation starts in.
func (s *Schema) RegisterMode(name string) (core.ModeID, error) {
	if err := s.init(); err != nil {
		return 0, err
	}
	if err := s.guard.Check(); err != nil {
		return 0, err
	}
	if slices.Contains(s.modes, name) {
		return 0, fmt.Errorf("engine: mode %q registered twice", name)
	}
	s.modes = append(s.modes, name)
	return core.ModeID(len(s.modes) - 1), nil
}

// RegisterScoped registers the core component that ties entities to modes and returns its handle.
func (s *Schema) RegisterScoped() (Table[Scoped], error) {
	t, err := CoreComponent[Scoped](privilege.Token{}, s, "scoped")
	s.scoped = t
	return t, err
}

// ModeNames returns the registered modes' names in registration order.
func (s *Schema) ModeNames() []string { return s.modes }

// Modes is the current mode and the changes of it.
type Modes struct {
	w       *World
	scoped  Table[Scoped]
	current core.ModeID
	doomed  []core.Entity
}

// NewModes returns the modes of a world, starting in the first registered mode.
func NewModes(w *World) (*Modes, error) {
	m := &Modes{w: w, scoped: w.schema.scoped}
	for kind, apply := range map[CommandKind]func(Command) error{CommandSetMode: m.applySet, CommandScope: m.applyScope} {
		if err := w.log.Handle(kind, CommandHandler{Apply: apply, Save: m.saveCommand, Restore: m.restoreCommand}); err != nil {
			return nil, err
		}
	}
	return m, nil
}

// Current returns the current mode.
func (m *Modes) Current() core.ModeID { return m.current }

// Set queues a mode change; entities scoped to the old mode are despawned.
func (m *Modes) Set(mode core.ModeID) {
	m.w.log.Queue(Command{Kind: CommandSetMode, Index: uint32(mode)})
}

// Scope queues tying an entity to a mode, so it is despawned when that mode ends.
func (m *Modes) Scope(e core.Entity, mode core.ModeID) {
	m.w.log.Queue(Command{Kind: CommandScope, Index: uint32(mode), Entity: e})
}

// ScopeNow ties an entity to a mode at once, for a commit that builds an entity.
func (m *Modes) ScopeNow(_ privilege.Token, e core.Entity, mode core.ModeID) { m.scopeNow(e, mode) }

func (m *Modes) scopeNow(e core.Entity, mode core.ModeID) {
	m.w.tables[m.scoped.id].(*store[Scoped]).put(e.Raw(privilege.Token{}), &Scoped{mode: mode})
}

// Name returns a registered mode's name, or "" if there is no such mode.
func (m *Modes) Name(mode core.ModeID) string {
	if int(mode) < len(m.w.schema.modes) {
		return m.w.schema.modes[mode]
	}
	return ""
}

// ByName returns the mode registered under name; the empty name is the only mode of a game that registers none.
func (m *Modes) ByName(name string) (core.ModeID, error) {
	if name == "" && len(m.w.schema.modes) == 0 {
		return 0, nil
	}
	i := slices.Index(m.w.schema.modes, name)
	if i < 0 {
		return 0, fmt.Errorf("engine: unknown mode %q in save", name)
	}
	return core.ModeID(i), nil
}

// Active reports whether the current mode is one of modes, or modes is empty, meaning every mode.
func (m *Modes) Active(modes []core.ModeID) bool {
	return len(modes) == 0 || slices.Contains(modes, m.current)
}

func (m *Modes) applySet(c Command) error {
	mode := core.ModeID(c.Index)
	if mode == m.current {
		return nil
	}
	old := m.current
	m.current = mode
	doomed := m.doomed[:0]
	for e, sc := range Query1(m.w, m.scoped) {
		if sc.mode == old {
			doomed = append(doomed, e)
		}
	}
	for _, e := range doomed {
		m.w.destroy(e)
	}
	m.doomed = doomed[:0]
	return nil
}

func (m *Modes) applyScope(c Command) error {
	if m.w.Alive(c.Entity) {
		m.scopeNow(c.Entity, core.ModeID(c.Index))
	}
	return nil
}

func (m *Modes) saveCommand(c Command) (SavedCommand, error) {
	return SavedCommand{Name: m.Name(core.ModeID(c.Index))}, nil
}

func (m *Modes) restoreCommand(s SavedCommand) (Command, error) {
	mode, err := m.ByName(s.Name)
	return Command{Index: uint32(mode)}, err
}

// Save puts the current mode's name in a save.
func (m *Modes) Save(out *snapshot.Writer) error { return out.Put("Mode", m.Name(m.current)) }

// Restore loads the current mode.
func (m *Modes) Restore(in *snapshot.Reader) error {
	var name string
	if err := in.Get("Mode", &name); err != nil {
		return err
	}
	var err error
	m.current, err = m.ByName(name)
	return err
}

// Hash adds the current mode to the state hash.
func (m *Modes) Hash(h *determinism.Hasher) { h.Uint64(uint64(m.current)) }
