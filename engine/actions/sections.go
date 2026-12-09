package actions

import (
	"fmt"
	"reflect"

	"github.com/BemusedVermin/achlydesa-heron/engine/content"
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/determinism"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/privilege"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/scheduling"
	"github.com/BemusedVermin/achlydesa-heron/engine/internal/snapshot"
	"github.com/BemusedVermin/achlydesa-heron/engine/world"
)

func (a *Actions) definition(ref core.Reference[ActionDefinition]) *ActionDefinition {
	return content.Get(a.dependencies.Content, ref)
}

type savedAction struct {
	Live    bool
	InEvery bool
	Gen     uint32
	Agent   core.Entity
	Action  string
	Intent  any
	Phase   uint8
	Start   uint64
	End     uint64
	Own     uint64
	World   []core.Entity
	Marks   []core.Entity
}

// Save puts the running actions, the free slots, the timing wheel and the every list in a save.
func (a *Actions) Save(w *snapshot.Writer) error {
	codec := a.dependencies.WorldController.Codec()
	var actions []savedAction
	for i := range a.instances {
		in := &a.instances[i]
		sa := savedAction{Live: in.live, InEvery: in.inEvery, Gen: in.gen}
		if in.live {
			intent, err := codec.Encode(reflect.ValueOf(&in.intent).Elem())
			if err != nil {
				return err
			}
			sa.Agent, sa.Action, sa.Intent = in.agent, a.dependencies.Content.NameOf(a.ActionKind, in.ref.ID()), intent
			sa.Phase, sa.Start, sa.End, sa.Own = in.phase, in.start, in.end, in.own
			sa.World = append(sa.World, in.world[:in.nworld]...)
			sa.Marks = append(sa.Marks, in.marks...)
		}
		actions = append(actions, sa)
	}
	var wheel [][][2]uint32
	for i := range scheduling.Size {
		var b [][2]uint32
		for _, we := range a.wheel.Bucket(i) {
			b = append(b, [2]uint32{we.ID, we.Gen})
		}
		wheel = append(wheel, b)
	}
	for _, f := range []struct {
		name string
		v    any
	}{{"Actions", actions}, {"Free", a.free}, {"Wheel", wheel}, {"Every", a.every.AppendLive(nil)}} {
		if err := w.Put(f.name, f.v); err != nil {
			return err
		}
	}
	return nil
}

// Restore loads what Save put.
func (a *Actions) Restore(r *snapshot.Reader) error {
	codec := a.dependencies.WorldController.Codec()
	var actions []savedAction
	var wheel [][][2]uint32
	var every []uint32
	for name, dst := range map[string]any{"Actions": &actions, "Free": &a.free, "Wheel": &wheel, "Every": &every} {
		if err := r.Get(name, dst); err != nil {
			return err
		}
	}
	limits := a.dependencies.Limits
	for e, r := range world.Query1(a.dependencies.World, a.Running) {
		if len(r.actions) != limits.RunningActions {
			return fmt.Errorf("engine: agent %v in the save runs up to %d actions, but Limits.RunningActions is %d", e, len(r.actions), limits.RunningActions)
		}
	}
	a.instances = make([]instance, len(actions))
	for i, sa := range actions {
		in := &a.instances[i]
		in.live, in.inEvery, in.gen = sa.Live, sa.InEvery, sa.Gen
		in.world = make([]core.Entity, limits.WorldClaims)
		if !sa.Live {
			continue
		}
		id, ok := a.dependencies.Content.ID(a.ActionKind, sa.Action)
		ref := core.MakeReference[ActionDefinition](privilege.Token{}, a.ActionKind, id)
		def := a.definition(ref)
		if !ok || def == nil {
			return fmt.Errorf("engine: running action %q is no longer defined", sa.Action)
		}
		in.ref, in.def = ref, def
		if int(sa.Phase) >= len(def.Phases) {
			return fmt.Errorf("engine: running action %q no longer has phase %d", sa.Action, sa.Phase)
		}
		if err := codec.Decode(reflect.ValueOf(&in.intent).Elem(), sa.Intent); err != nil {
			return err
		}
		in.agent, in.phase, in.start, in.end, in.own = sa.Agent, sa.Phase, sa.Start, sa.End, sa.Own
		if len(sa.World) > limits.WorldClaims {
			return fmt.Errorf("engine: running action %q holds %d world resources, but Limits.WorldClaims is %d", sa.Action, len(sa.World), limits.WorldClaims)
		}
		in.nworld = uint8(len(sa.World))
		copy(in.world, sa.World)
		in.marks = append(in.marks, sa.Marks...)
		a.addTargeting(uint32(i))
	}
	a.every.Set(every)
	for i, id := range every {
		if int(id) >= len(a.instances) {
			return fmt.Errorf("engine: save lists action %d in phases with every effects, but has %d actions", id, len(a.instances))
		}
		a.instances[id].everyIdx = uint32(i)
	}
	for b, bucket := range wheel {
		for _, we := range bucket {
			a.wheel.Add(uint64(b), scheduling.Entry{ID: we[0], Gen: we[1]})
		}
	}
	return nil
}

// Hash adds every live action to the state hash.
func (a *Actions) Hash(h *determinism.Hasher) {
	for id := range a.instances {
		in := &a.instances[id]
		if !in.live {
			continue
		}
		h.Uint64(uint64(id))
		h.Uint64(uint64(in.ref.ID()))
		h.Uint64(uint64(in.phase))
		h.Uint64(in.start)
		h.Uint64(in.end)
		h.Uint64(in.own)
		h.Value(reflect.ValueOf(&in.intent).Elem())
		h.Value(reflect.ValueOf(&in.world).Elem())
		h.Value(reflect.ValueOf(&in.marks).Elem())
	}
}
