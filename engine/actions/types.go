package actions

import (
	"fmt"

	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

// Intent is a policy's request to start an action; Object is the other entity it is about, if any, and the action ends if Object despawns.
type Intent struct {
	Agent  core.Entity
	Action core.Reference[ActionDefinition]
	Object core.Entity
}

// Limits bound what agents and actions hold; start from DefaultLimits, which Load and Resume use unless told otherwise.
type Limits struct {
	RunningActions int // actions one agent runs at once, from 1 to 255
	WorldClaims    int // world resources one action holds, from 0 to 255
	OwnResources   int // own resources one entity has, from 0 to 64 (one bit each of a 64-bit mask)
}

// DefaultLimits returns 16 running actions an agent, 4 world claims an action and 64 own resources an entity.
func DefaultLimits() Limits { return Limits{RunningActions: 16, WorldClaims: 4, OwnResources: 64} }

// Validate reports the first limit out of range.
func (l Limits) Validate() error {
	switch {
	case l.RunningActions < 1 || l.RunningActions > 255:
		return fmt.Errorf("engine: Limits.RunningActions must be from 1 to 255, got %d", l.RunningActions)
	case l.WorldClaims < 0 || l.WorldClaims > 255:
		return fmt.Errorf("engine: Limits.WorldClaims must be from 0 to 255, got %d", l.WorldClaims)
	case l.OwnResources < 0 || l.OwnResources > 64:
		return fmt.Errorf("engine: Limits.OwnResources must be from 0 to 64, got %d", l.OwnResources)
	}
	return nil
}

// Claims is what a claim function fills: own resources and up to Limits.WorldClaims world resources.
type Claims struct {
	Own   []core.Entity
	World []core.Entity
}

// ActionDefinition is an action decoded from an [action.<name>] section.
type ActionDefinition struct {
	Check  core.CheckReference `toml:"check"`
	Claim  core.ClaimReference `toml:"claim"`
	Phases []PhaseDefinition   `toml:"phase"`
}

// PhaseDefinition is one timed segment of an action; a phase of 0 ticks starts and ends in the same tick.
type PhaseDefinition struct {
	Name  string                 `toml:"name"` // optional, for game code and tools
	Ticks uint16                 `toml:"ticks"`
	Start []core.EffectReference `toml:"start"`
	Every []core.EffectReference `toml:"every"`
	End   []core.EffectReference `toml:"end"`
}

// Interrupted is the event emitted when an action ends before its last phase does.
type Interrupted struct {
	Agent  core.Entity
	Action core.Reference[ActionDefinition]
}

// Agent makes an entity an agent: it has a policy and is asked to decide when its schedule says.
type Agent struct {
	policy    uint16
	everyTick bool
	due       bool
}

// EveryTick reports whether the agent decides every tick, as the player's input policy does.
func (a *Agent) EveryTick() bool { return a.everyTick }

// Due reports whether the agent is due under the default rule: spawned, or an action ended, or idle since it last decided.
func (a *Agent) Due() bool { return a.due }

// Running holds an agent's running actions, up to Limits.RunningActions, and its held own resources as a bitmask.
type Running struct {
	actions []uint32 // Limits.RunningActions long
	count   uint8
	held    uint64
}

// HeldBy marks a world resource as held by a running action.
type HeldBy struct {
	agent  core.Entity
	action uint32
}

// Agent returns the agent whose action holds the resource.
func (h *HeldBy) Agent() core.Entity { return h.agent }

// instance is one running action.
type instance struct {
	live      bool
	inEvery   bool
	phase     uint8
	nworld    uint8
	gen       uint32
	everyIdx  uint32 // index in the every list while inEvery
	targetIdx uint32 // index in the targeting list of the intent's object, if it has one
	agent     core.Entity
	ref       core.Reference[ActionDefinition]
	def       *ActionDefinition // the definition the action started with, kept across hot reloads
	intent    Intent
	start     uint64
	end       uint64
	own       uint64
	world     []core.Entity // Limits.WorldClaims long
	marks     []core.Entity
}

// Host runs the functions game code registered; the actions subsystem calls it for every check, claim, effect and policy.
type Host interface {
	// RunCheck runs a check and reports whether the action may start.
	RunCheck(agent core.Entity, in *Intent, ref core.CheckReference) bool
	// RunClaim runs a claim, which appends to claims.
	RunClaim(agent core.Entity, in *Intent, ref core.ClaimReference, claims *Claims)
	// RunEffects runs effects for an agent, reading in before the first; action is the running instance's number plus one, or 0 outside an action.
	RunEffects(list []core.EffectReference, agent core.Entity, in *Intent, phase uint8, action uint32)
	// Schedule appends the agents due to decide this tick.
	Schedule(buf []core.Entity) []core.Entity
	// PolicyActive reports whether a policy is asked in the current mode.
	PolicyActive(policy uint16) bool
	// RunPolicy appends an agent's intents.
	RunPolicy(agent core.Entity, policy uint16, buf []Intent) []Intent
	// Halted reports whether a function has failed, after which the tick runs no further and every Run call does nothing.
	Halted() bool
}
