package world

import (
	"fmt"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
)

// CommandKind says what a command does; the subsystem that owns the change handles it.
type CommandKind uint8

// The command kinds. The numbers are saved, so new kinds go last.
const (
	CommandSpawn CommandKind = iota
	CommandDespawn
	CommandAdd
	CommandRemove
	CommandRelate
	CommandUnrelate
	CommandAddTrigger
	CommandRemoveTrigger
	CommandInterrupt
	CommandSetMode
	CommandScope
	CommandStart
	kindCount
)

// Command is one queued structural change; Table and Index mean different things per kind.
type Command struct {
	Kind   CommandKind
	Table  uint16
	Index  uint32
	Entity core.Entity
	Other  core.Entity
}

// SavedCommand is a command as a save holds it: a name instead of the IDs that renumber.
type SavedCommand struct {
	Kind   CommandKind
	Name   string      `json:",omitempty"`
	Entity core.Entity `json:"E"`
	Other  core.Entity `json:"E2"`
	Value  any         `json:"V,omitempty"`
}

// CommandHandler is how the subsystem that owns a kind applies, saves and restores its commands.
type CommandHandler struct {
	Apply   func(c Command) error
	Save    func(c Command) (SavedCommand, error)
	Restore func(s SavedCommand) (Command, error)
}

// Log is the queue of commands waiting for the next commit.
type Log struct {
	cmds     []Command
	handlers [kindCount]CommandHandler
}

// NewLog returns an empty log.
func NewLog() *Log { return &Log{} }

// Handle sets how a kind's commands are applied; each kind has one owner.
func (l *Log) Handle(k CommandKind, h CommandHandler) error {
	if k >= kindCount {
		return fmt.Errorf("engine: command kind %d is unknown", k)
	}
	if l.handlers[k].Apply != nil {
		return fmt.Errorf("engine: command kind %d already has a handler", k)
	}
	l.handlers[k] = h
	return nil
}

// Queue adds a command at the back of the log.
func (l *Log) Queue(c Command) { l.cmds = append(l.cmds, c) }

// Len returns the number of commands waiting.
func (l *Log) Len() int { return len(l.cmds) }

// Apply runs every waiting command in order, including those queued while it runs, reports each error and empties the log; once halted reports true it stops, and the commands not yet applied stay queued.
func (l *Log) Apply(fail func(error), halted func() bool) {
	for i := 0; i < len(l.cmds); i++ {
		c := l.cmds[i]
		if c.Kind >= kindCount || l.handlers[c.Kind].Apply == nil {
			fail(fmt.Errorf("engine: command kind %d has no handler", c.Kind))
			continue
		}
		apply := l.handlers[c.Kind].Apply
		if err := apply(c); err != nil {
			fail(err)
		}
		if halted() {
			l.cmds = append(l.cmds[:0], l.cmds[i+1:]...)
			return
		}
	}
	l.cmds = l.cmds[:0]
}

// Hash adds the number of waiting commands to the state hash.
func (l *Log) Hash(h *determinism.Hasher) { h.Uint64(uint64(len(l.cmds))) }

// Save puts the waiting commands in a save.
func (l *Log) Save(w *snapshot.Writer) error {
	var out []SavedCommand
	for _, c := range l.cmds {
		if c.Kind >= kindCount || l.handlers[c.Kind].Save == nil {
			return fmt.Errorf("engine: command kind %d has no handler", c.Kind)
		}
		s, err := l.handlers[c.Kind].Save(c)
		if err != nil {
			return err
		}
		s.Kind = c.Kind
		s.Entity, s.Other = c.Entity, c.Other
		out = append(out, s)
	}
	return w.Put("Cmds", out)
}

// Restore queues the commands a save held.
func (l *Log) Restore(r *snapshot.Reader) error {
	var saved []SavedCommand
	if err := r.Get("Cmds", &saved); err != nil {
		return err
	}
	for _, s := range saved {
		if s.Kind >= kindCount || l.handlers[s.Kind].Restore == nil {
			return fmt.Errorf("engine: command kind %d in the save is unknown", s.Kind)
		}
		c, err := l.handlers[s.Kind].Restore(s)
		c.Kind, c.Entity, c.Other = s.Kind, s.Entity, s.Other
		l.Queue(c)
		if err != nil {
			return err
		}
	}
	return nil
}
