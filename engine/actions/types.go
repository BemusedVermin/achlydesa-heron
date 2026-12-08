package actions

import (
	"github.com/BemusedVermin/achlydesa-heron/engine/core"
)

// Intent is a policy's request to start an action.
type Intent struct {
	Agent, Target core.Entity
	Action        core.Reference[ActionDefinition]
	Aim           core.Point
}

// Claims is what a claim function fills: own resources and up to 4 world resources.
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

// Running holds an agent's running actions, up to 16, and its held own resources as a bitmask.
type Running struct {
	actions [16]uint32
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
	targetIdx uint32 // index in the targeting list of the intent's target, if it has one
	agent     core.Entity
	ref       core.Reference[ActionDefinition]
	def       *ActionDefinition // the definition the action started with, kept across hot reloads
	intent    Intent
	start     uint64
	end       uint64
	own       uint64
	world     [4]core.Entity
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
}
