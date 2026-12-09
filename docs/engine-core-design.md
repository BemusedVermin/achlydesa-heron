# Engine Core — Design

Dec 7, 2026 · @Liam McGuire

## Terms

Every term has exactly one meaning here and in the code. The core provides patterns; limbs, items, needs and genomes are instances a game builds from them, so none of those words appear below.

| Term | Means | Example instance |
| --- | --- | --- |
| Tick | One fixed step of the simulation; the rate is set by the runner, and the core counts only ticks | Tick 3,600 |
| Entity | An ID that components and relations attach to | A creature, an arm, a jar |
| Component | A plain Go struct attached to an entity | `Position`, a game's `Stock` |
| Relation | A typed link from one entity to another | An arm is a resource of a creature; a jar is inside a pack |
| System | A function that runs once per tick over the world, in the modes it registered for | Motion, gas spreading |
| Mode | A named state of the whole simulation that decides which systems run and which entities exist | Exploring, dialogue, a menu |
| Resource | An entity an action holds exclusively while it runs: one of the agent's own parts, or a shared thing in the world | An arm, a jaw, a workbench |
| Action | A timed transition an agent performs: a check, a claim on resources, and phases with effects | Gather, drink, pick up |
| Phase | One timed segment of an action, with ordered lists of effects; nothing else is called a phase | Reach 18 ticks, gather 4, return 22 |
| Check | Registered Go that decides whether an action may start | Object within reach |
| Claim | Registered Go that picks which resources an action holds | One free hand |
| Effect | Registered Go that runs at a phase's start, on every tick of it, at its end, or from a trigger | Heal whatever stands within reach |
| Agent | An entity with a policy | The player, a rat, a graft with a will of its own |
| Policy | Registered Go that turns what an agent can see into intents | Read player input, wander, plan |
| Schedule | Registered Go that decides which agents are due to decide this tick | The default due rule (see Agents), player phase then enemy phase |
| Intent | A policy's request to start an action, optionally about one other entity, its object | Gather from that bush |
| Input | Typed events injected from outside the simulation by a source, delivered at the start of the next tick and recorded for replay | A `Command{Action: gather}` from player 1 |
| Module | Per-engine state attached by name outside the core, which the engine builds, binds, saves, restores, hashes and tells of despawns | A space: a hex-and-depth grid, a graph of rooms |
| Event | A typed message delivered at the next commit | `Emptied{Container}` |
| Reaction | Registered Go that runs for every event of one type | Despawn the emptied container |
| Trigger | Data attached to an entity: when an event of a type happens within a scope, run a list of effects | A charm that glows when its bearer is healed |
| Presentation event | A typed message from the simulation to the client only; nothing in the simulation reads it | An item was gathered, play a sound |
| Command | A queued structural change, applied at the next commit | Spawn, despawn, relate, interrupt, change mode |
| Commit | The point after each system where commands and events apply | After Begin, before Advance |
| Definition | A typed record decoded from data, looked up by ID | An action's phases and effects |
| Template | A definition that spawns an entity with its components, relations and triggers | `walker`, `walker_arm` |

## Scope and invariants

The core is a headless, deterministic engine for simulating many agents. It provides eight patterns (observation, from E2, extends Agents rather than adding a ninth) and contains no instance of any of them: no bodies, limbs, items, needs, damage or genomes. Games build those from the patterns, a standard library offers reusable instances, and the renderer is a separate client that reads state.

### The patterns

| Pattern | The core provides | A game supplies |
| --- | --- | --- |
| State | Entities, components, relations, the command buffer | Its component and relation types |
| Systems | Ordered per-tick execution, commits, RNG streams, modes | Its systems |
| Actions | Checks, claims on resources, timed phases, effects, the concurrency rule | Action definitions, checks, claims, effects |
| Agents | Policies, intents, and when agents are asked to decide | Policies |
| Reactions | Typed events delivered at commits; global reactions; triggers attached to entities; a defined order for all of them | Event types, reactions and triggers |
| Modules | The contract for attached per-engine state: build, bind, save, restore, hash, despawn notices, counters | A space module, and any other |
| Abstraction | Hot, warm and cold tiers, with projection and lifting between them (E3) | Coarse versions of its systems |
| Instantiation | The registry, data decoding, references, templates, hot reload | Registrations and data files |

### Layers

- **Core:** the patterns. Imports only Ark and a TOML decoder.
- **Standard library:** reusable instances built only from the core's public API, such as a hex-and-depth space module with motion, and shape queries. Later, a goal planner and genetics. Optional and replaceable.
- **Game:** a game's own components, effects, policies, systems and data.

### Invariants

1. **Imports point down.** The core imports nothing from the standard library, game or client. The standard library imports nothing from the game.
2. **No instances in the core.** Core code defines no instance or setting nouns (limb, body, item, damage, need, genome, thrukk, and so on), and no domain concepts either: no position, space, aim or tick rate. The module boundary and review enforce this.
3. **Headless.** Core and standard library never import Ebitengine, so whole simulations run with no window.
4. **Deterministic on one machine and build.** Same seed, data and inputs give the same state after any number of ticks.
5. **Systems only read the outputs of earlier systems.** Structural changes go through commands and apply at commits.
6. **Logic in Go, data in files.** Data holds values and references only and decodes into registered Go types at startup.
7. **Each package owns its components.** Other packages read them through read methods and change them only through the owner's commands or input components. Go's package privacy enforces this at compile time.
8. **Optimizable without API changes.** Every pattern is defined so it can run as flat loops over dense data (see Performance and optimization).

## Formal model

The core is one pure function folded over time, and each pattern is a piece of that function. The implementation mutates in place for speed; this model is what it must mean, and the state hash checks that it does.

Notation: `A → B` is a function, `A × B` a pair, `[A]` a list, `Set A` a set, `A ⇀ B` a partial function (defined on some inputs only).

### The fold

`State` is everything that changes: components, relations, running actions, tick, RNG states, event queues, module states. `Defs` is the frozen definitions decoded from data. `Input` is one tick's injected input events, each with its source, ordered by source and then by injection order.

```
step : Defs × Input × State → State
stateₙ = foldl (step defs) state₀ [input₁, …, inputₙ]
```

Determinism is the statement that `step` is a function: the RNG state is inside `State`, so nothing outside the arguments affects the result. Hot reload swaps `defs` between ticks, which changes the function being folded, not the history.

### Systems

```
system : State → State × Commands
commit : State × Commands → State
step   = commitₖ ∘ systemₖ ∘ … ∘ commit₁ ∘ system₁
```

`Commands` is a list combined by concatenation. A system is a writer-monad computation: it returns a result plus a log that accumulates under a monoid, and `commit` runs the log. Chaining systems with commits is Kleisli composition, so each system can be tested alone: give it a state, check the state and commands it returns.

### State

Each component type `T` is a table `table_T : Entity ⇀ T`, and each relation type is a binary relation `Entity × Entity`. A query is a natural join of tables on the entity key. Archetypes are only the physical layout that makes those joins fast.

### Actions

```
Action = ( check  : State × Agent × Intent → Bool
         , claim  : State × Agent × Intent → Set (OwnResource + Missing) × Set WorldResource
         , phases : [Phase] )
Phase  = ( ticks : ℕ
         , start, every, end : [State × Agent × Intent → Commands] )   -- ordered lists

canStart(agent, a)  ⇔  check(a)
                     ∧ every r in own(a) and world(a) exists   -- a Missing part blocks the start
                     ∧ own(a) ∩ held(agent) = ∅
                     ∧ no r in own(a) is held by another agent's world claim
                     ∧ no w in world(a) is held by a world claim
                     -- w may be another agent's own resource its owner is using:
                     -- the claim still starts, and pre-empts the owner's action

start(intent) ∈ Commands   -- applied in log order at the commit; begins the action iff canStart,
                           -- exactly as a policy's intent; a no-op if the agent or the intent's
                           -- object is gone
```

This is a timed Petri net. A Petri net models concurrency with tokens held in places and transitions that consume them; the timed variant lets a transition hold its tokens for a duration. Here resources are tokens, and an action is a transition that holds its claimed resources for the sum of its phases. Own resources are tokens only their agent can ever take; world resources are tokens any agent can compete for. Two actions run at once exactly when their claims are disjoint; the one exception is pre-emption, where a world claim on a resource another agent owns and is using takes it and interrupts the owner's action. This gives the concurrency rule precise, well-studied semantics. Limbs with independent clocks, two agents reaching for the same door, or an agent that can only do one thing at a time are all instances of this one rule.

### Agents

```
due     : State → Set Agent             -- the schedule
observe : State × Agent → Observation
policy  : Observation → [Intent]
```

Because `observe` is a projection, an agent can't act on what it hasn't seen. Until the observation pattern lands in E2, `observe` is the identity and policies read state directly.

### Modules

```
build    : () → ModuleState                       -- once per Load or Resume
bind     : ModuleState × Defs × World ⇀ ModuleState  -- optional
despawn  : ModuleState × Entity → ModuleState     -- optional, in despawn order
hash     : ModuleState → ℕ                        -- optional, part of the state hash
snapshot : ModuleState → Bytes
restore  : Bytes ⇀ ModuleState
```

A module is part of `State` that the core neither interprets nor queries. Space is the main instance: a hex-and-depth grid, a graph of rooms or a continuous plane is a module that answers its own locality queries through its own package.

### Data as defunctionalized Go

Defunctionalization (Reynolds, 1972) turns function values into data: a tag plus captured arguments, and one `apply` that dispatches on the tag. Any program passing functions around can be rewritten this way without losing behavior, which is why data files never need code.

```
FnRef = (name : Name, params : Params)        -- what a data file holds
apply : FnRef → (Context → Result)                -- the registry
load  : Files × Registry → Either LoadError Defs
```

Name resolution turns the partial lookup `Name ⇀ ID` into a total one, or reports where it isn't defined.

### Abstraction

```
project : HotState → WarmState
lift    : WarmState → HotState
```

Level of detail must satisfy `project ∘ lift = id`, and the square of a warm step against enough hot steps must commute on the summary statistics the warm tier tracks. The E3 test: run both paths from one start many times and compare outcome distributions.

| Formal piece | Core part |
| --- | --- |
| `step` and the fold | `Engine.Step`, the state hash, headless runs |
| `system`, `commit` | Registered systems, the command buffer |
| `table_T`, relations | Ark components, relations and queries |
| `Action`, `canStart` | Checks, claims, phases, the timing wheel |
| `observe`, `policy` | Policies and intents (observation in E2) |
| `build`, `bind`, `despawn`, `hash`, `snapshot`, `restore` | The module contract (`engine/module`) |
| `apply`, `load` | The registry and data loading |
| `project`, `lift` | Abstraction tiers (E3) |

## Package layout

Imports point one way. The core depends only on Ark and a TOML decoder; the standard library depends only on the core; the renderer depends only on the core and Ebitengine and only renders: it steps the engine, draws sprites through a camera, and shows the timings overlay and entity inspector, with every choice in `options.Options` (`render/options`). It knows no space, map or layout, and draws in unitless world units (`scene.Vector`). The game draws its world (hex, square or continuous) in its own `scene.Painter`, and yields sprites through `scene.Scene` (both in `render/scene`); the game depends on all three, and its `main` is the client that runs them. Data files are decoded by the core's loader, not imported by anything.

```
engine   imports  Ark, TOML decoder
std      imports  engine
render   imports  engine, Ebitengine
game     imports  engine, std, render
```

The game packages hold only that game's logic: its components, effects, checks, claims, policies, reactions and systems, each registered with the core. Everything reusable lives in the standard library, built from the same public API the game uses.

The Heron repo is a Go workspace: `go.work` at the root lists seven modules, one directory each, under `github.com/BemusedVermin/achlydesa-heron`. `engine/` is the core package, with the stress scene in `engine/bench/`, and is the only library module that requires Ark and the TOML decoder. `physics/` requires nothing (the physics library: colliders, broadphase, move-and-slide, queries; it knows no engine); `std/` requires only `engine` and `physics`; `render/` requires only `engine` and Ebitengine. Its root package holds only the `Viewer`; the rest are nested packages: `render/options`, `render/scene` (`Scene`, `Painter`, `Sprite`, `Camera`), `render/atlas` (sprite sheets), `render/clock` and `render/internal/...`. The examples are client modules of their own under `examples/`: `examples/combat` (headless, requires `engine` only, with its own toy space module), `examples/duel` (the same toy space in the viewer, requires `engine` and `render`, no std) and `examples/wander`, the reference for what a game does: it requires `engine`, `std`, `physics` and `render`, and its own files (not a library) hold a hexspace `scene.Painter` with its projection, grid, terrain tiles, body sprites, layer choice and keys. `go build ./...` from the root does not reach into the modules, so the root `justfile` has a `check` recipe that runs build, vet and test in each one, examples included.

The engine module is composed of subsystems. The `engine` root holds only the `Engine` (whose fields expose each subsystem) and the `Registry` (the registration surface, with one accessor per subsystem). Each subsystem owns its state and its user-facing API, and packages import only downward:

| Package | Owns |
| --- | --- |
| `engine/core` | The types everyone shares: `Entity`, `Reference[T]`, `ModeID`, `Clock` |
| `engine/world` | Entities, component and relation tables, queries, own resources, despawn hooks, the ordered command log and the modes |
| `engine/events` | Typed event queues, reactions and trigger handlers in priority order, injected input and its recording, presentation feeds |
| `engine/content` | Definitions by kind, name lookup and the TOML loader |
| `engine/actions` | Agents, actions, claims, intents, phases, effects, the built-in systems and triggers |
| `engine/module` | The attached modules: registration by name, one instance per engine, binding, despawn notices, hashing, saving, counters |
| `engine/templates` | Entity templates and spawning from them (kept out of `content` because `content` is imported by `actions`, which `templates` needs: merging them would make `content -> actions -> content`) |
| `engine/rules` | The registered game logic: checks, claims, effects, policies, systems, reactions, the schedule, the `Environment` and the `Context` |

Self-contained data structures that use none of those types live under `engine/internal/`, which nothing outside the module can import:

- `scheduling`: the timing wheel (action slots bucketed by the tick their phase ends) and the every-list (actions in a phase with `every` effects, in entry order, removed by tombstone and compacted each advance).
- `lookup`: running actions indexed by their intent's object, so a despawn finds them without a scan, and each owner's resource list, in relate order with swap-remove, saved and restored as is.
- `determinism`: the named random streams derived from the seed, with their save, restore and hash, and the FNV-1a hashing of state behind `Engine.Hash`.
- `snapshot`: the section book that saves, restores and hashes the subsystems in a fixed order, and the reflective value codec.
- `probe`: the per-system and per-function timings, the per-tick counters and the module counters.

The game lives in its own repo, `achlydesa-oneirocracy`, a sibling directory of this one. Its single module, `github.com/BemusedVermin/achlydesa-oneirocracy`, has its `go.mod` at the repo root and requires `engine`, `std` and `render`. During development it finds Heron through a `go.work` in its root that uses `../achlydesa-heron/engine`, `../achlydesa-heron/std` and `../achlydesa-heron/render` and replaces the three requirements with those directories. That `go.work` is not committed. The game repo's `justfile` has a `check` recipe that runs build, vet and test over the game module.

## Simulation loop

The loop is a list of systems run in order, once per tick. The core is fixed-step with no tick rate of its own: the runner sets the rate, and the renderer's viewer steps once per Ebitengine update. The core owns the loop, its three built-in systems (Decide, Begin and Advance, defined under Core types) and the commit after every system. The standard library and the game add their own systems after the built-in ones they depend on.

```go
func (s *Engine) Step() error // one tick: deliver the injected input, then every system, each followed by a commit
```

- `Step` first records the input injected since the last tick and delivers it, with any events queued since the last tick, before the first system. Then it runs each system, applies the commands that system queued, and moves to the next system. That is the only place structural changes happen.
- **No panics.** An error met while applying commands, such as an invalid claim or a relation the core can't apply, doesn't stop the tick: `Step` finishes it, then returns every error it met, joined.
- **Rule errors.** Every registered function (check, claim, effect, policy, schedule, reaction, system) returns an error. The first non-nil one stops the tick at that point, deterministically: no later function, built-in step or commit runs, commands not yet applied stay queued, events not yet delivered are dropped, and the tick is not counted. `Step` returns it as a `*engine.RuleError` (`Tick`, `System`, which is `input` for a reaction to the injected input, `Rule` such as `effect "heal"`, wrapped `Err`) and the engine is failed: every later `Step` returns the same error without running, while `Hash` and every read still work; `Save` returns an error, since the state is mid-tick. Recovery is the caller's: Resume an earlier save. The success path allocates nothing.
- In the client, `Step` is called from Ebitengine's `Update`. Headless runs call it in a plain loop, as fast as the CPU allows.
- **RNG streams:** one seeded `math/rand/v2` PCG source per registered system, registered function and reaction, derived from the world seed and a prefixed name: `system:<name>`, `fn:<name>`, or `on:<i>` for a reaction, `i` being its registration index. One more stream, `core`, serves a context that runs no registered function. Adding a random call in one system never shifts another system's sequence.
- **State hash:** `Engine.Hash` hashes the world after a tick. Two runs with the same seed and inputs must match. This is the determinism check. It covers the tick, the mode, the spawn counter, every RNG state, every entity's registered components and relation targets, each running action's definition, phase, timing, held resources, intent and marks, the number of queued commands and events, and, in registration order, the hash of every module that implements `module.Hasher`. It doesn't cover the contents and order of queued events, or a module without a `Hasher`. Heavier divergence checks, such as event contents, belong in a debug build mode, not the default.
- **Tick time** is measured per system and shown in the client's debug overlay. `Engine.Probe.Timings` appends one `Timing` per system in run order, each timed alone without the commit after it, then one per registered function (check, claim, effect or policy), named by its registration name and summing its calls in the tick, then a final `commit` entry summing the tick's commits. Function entries overlap the system and commit entries they ran inside, so the entries must not be summed. Reactions have no entry of their own; their time is in `commit`. Times come from Go's monotonic clock unless `Load` or `Resume` is given `engine.Clock(now)`, for runners on platforms where that clock is too coarse to time a system (about 0.5 ms on Windows). The built-in systems are named `decide`, `begin` and `advance`; those three names and `commit` are reserved, so `System` and the function registrations return an error for them. Systems and registered functions share one namespace, so a name already used by either is an error.

### Input, reactions and the client

- **Input is part of the fold.** Input is typed events the game registers with `events.RegisterInput(r.Events(), name, subject)`: event types whose values are copied whole, so they may hold no pointer, slice or map, and must be saveable; registration checks both. The client maps devices to these events and injects them between ticks with `engine.Inject(sim, source, handle, value)`, where `source` (`engine.Source`) names who sent it, such as a player, a device or a network peer. At the next `Step` the tick's input is ordered by source, then by injection order within a source, recorded, and delivered through the ordinary event machinery (`rules.On`, triggers) before the first system, so the same tick's policies see what the reactions wrote; a reaction reads the sender with `Events.Source()`. A tick holds at most `InputLimit` events (`engine.InputLimit(n)`, default 16); `Inject` returns `engine.ErrInputFull` past it, so recording never allocates per tick. The core keeps the last `InputHistory` ticks of input (`engine.InputHistory(ticks)`, default 3600 ticks; `Resume` takes the same options) and Save writes them, oldest first, each event as its source, type name and value in the same encoding as saved events, without clearing them. An earlier snapshot plus the input recorded since it replays exactly; a save holds the last `InputHistory` ticks of input before its own snapshot, so replaying them needs a snapshot the game kept from that earlier tick. `Context` carries no input.
- **Reaction chains can't hang a tick.** An event emitted by a reaction is delivered at the next commit, so a chain advances one step per commit and carries over to the next tick if it's still going.
- **The client reads state only between steps,** through queries and read methods. Ebitengine runs `Update` and `Draw` on one loop, so that's safe today. If the simulation ever moves to its own thread, the client switches to a snapshot taken after each step, with no change to game code.

### Modes

A mode is a named state of the whole simulation, such as exploring, a dialogue scene or a menu. It decides which systems run and which entities exist. Modes are registered with `engine.Mode(r, name)`.

- A system lists the modes it runs in when registered; an empty list means every mode. The three built-in systems run in every mode.
- A policy can list modes the same way; outside them its agents are not asked to decide, but actions they already started keep running to their end (see Agents).
- Changing mode is a command (`Engine.Modes.Set`), so it takes effect at the next commit and is recorded like any other change.
- An entity can be scoped to a mode, from a template (`scope = "dialogue"`) or in Go with `Engine.Modes.Scope`. Entities scoped to a mode are despawned when that mode ends; everything else persists.
- In an adventure game, dialogue scenes and menus are modes. In a deckbuilder: map, combat and shop.

## Modules

The core has no space and no position. Space, and any other per-engine state the core should carry without understanding it, is an attached module: a library or the game registers it, and the engine builds, binds, saves, restores, hashes and tells it of despawns. Game code reaches a module only through the module's own package, such as `hexspace.From(sim.Modules)`.

### The contract

```go
// package module
type Module interface {
    Snapshot() ([]byte, error) // the instance's state, stored by Save
    Restore(data []byte) error // given what Snapshot returned, by Resume
}

type Binder    interface{ Bind(b Binding) error }          // optional: needs the content or the world; Binding holds both
type Hasher    interface{ Hash() uint64 }                  // optional: its state belongs in the engine's hash
type Despawner interface{ Despawn(e core.Entity) }         // optional: told of each despawned entity
type Counter   interface{ Counters(buf []Count) []Count }  // optional: running totals for the probe
type Configured interface{ Configuration() ([]byte, error) } // optional: a configuration a save must match

func Register[T Module](s *Schema, name string, factory func() T) error
func Find[T Module](h *Host) (T, bool)
```

- `module.Register(r.Modules(), name, factory)` registers a module under a unique name; every Load and Resume calls the factory to build that engine's own instance, so engines built from one registry never share module state. One instance type may be registered once, so `Find[T]` is unambiguous; a module package's own `From` is that call. An empty name, a nil factory, a duplicate name or type, a factory that returns no instance, and any registration after the registry is sealed return an error.
- Modules are kept in registration order, which is also their order in saves, in the hash and in despawn notices.
- A `Binder` is bound once by Load and Resume, after definitions load and the module is restored, and its error is returned.
- A `Despawner` is told about each despawned entity at the commit that despawns it, in despawn order, cascades included, after the actions and triggers and while the entity's components are still readable.
- A `Hasher`'s hash is part of `Engine.Hash`.
- A `Counter` reports running totals, the same names in the same order every call; the probe shows each one's growth over the last tick (see Measurement).
- Save stores every module's snapshot by name in a `Modules` section; Resume hands each back to its `Restore`, and fails if the save lacks a registered module or holds one that is no longer registered.
- A `Configured` module's `Configuration` is taken once when Load or Resume builds it (an error is returned there), saved with its snapshot, and Resume fails, naming the module, if the save's differs, so a changed layout or physics never silently changes a replay. hexspace and gridspace implement it.
- Entities carry the identity of the world that issued them, so every world call refuses another engine's entity (`Alive` false, `Get` nil, queued commands skipped). The identity is never saved or hashed: a save holds ID and generation, and Resume gives every entity it decodes the new world's identity. An entity a module decodes from its own snapshot belongs to no world until `World.Adopt` takes it, which a module does in `Bind`; `Adopt` returns another engine's entity as the zero Entity. A game carries an entity handle over Save and Resume the same way: through its JSON encoding, then `Adopt`.
- Placement is the space module's job. `Templates.Spawn(template)` takes no position and the command log holds none; the game spawns, then places through the module (`hexspace.From(sim.Modules).Place(e, point)`). The engine never places a template's children; a module may place them itself, as hexspace does for body parts.
- A space module's queries write into caller-provided buffers and return them: one call per query, no allocation. Its point type is its own; the standard library's modules use `physics/geometry`'s `Point`.

### The hex-and-depth module (std/hexspace)

- Axial hexes in depth layers, in chunks generated on demand by a registered generator. The game configures the orientation, cell size, layer spacing, chunk size and the tick rate its speeds are measured against (`hexspace.Config`, see std/API.md). `Z` is the layer.
- Owns `Position`, `Body` (a radius), the `Solid` and `BodyPart` markers, `Heading` (the direction a body moves in), `Speed` (metres per second) and `Facing` (which way a body faces), all written in place by policies and effects, plus its spatial hash. `Facing` is also the aim: a caller writes it before starting an action, and the action's rules read it; `Heading` is only movement.
- Its motion system turns `Heading` and `Speed` into movement through the `physics` module (move-and-slide against its solid cells, fed as a static source, and against solid bodies), then moves each `BodyPart` onto its owner, writing `Position` in place, and gives a body part without a position its owner's. Near and Visible are answered by `physics` (a point index, and an exact sight line against the cells' hexagons). A position changes only through that system or hexspace's `Place` command.
- Terrain types come from data: `[terrain.<name>]` with solid and connects-layers flags. Tunnels on different layers never touch, even where they overlap on screen.
- A game that doesn't need continuous movement on a grid doesn't import it.

## Actions

An action is a timed transition an agent performs: a check, a claim on resources, and a list of timed phases with effects. The core knows nothing else about it.

### The concurrency rule

An action may start only if its check passes and every resource its claim picks exists and is free. A claim is all-or-nothing: it names the parts the action needs, so it needs no separate check that they are ready. Resources stay held until the action ends or is interrupted, so two actions run at once exactly when their claims don't overlap. One exception is intended: a world claim on another agent's own resource that its owner is using still starts, and pre-empts the owner's action, interrupting it (see Claims on another agent's parts). A claim returns two kinds of resource:

| Kind | What | Held as | Limit |
| --- | --- | --- | --- |
| Own | The agent's parts, linked to it by `ResourceOf`: limbs, jaws, grafts, an attention entity | One 64-bit mask per agent | `Limits.OwnResources` per entity (default and most 64) |
| World | Any other entity agents compete for: a thrukk, a door, a ladder, an item, a grappled agent | A core-owned `HeldBy` component on that entity | `Limits.WorldClaims` per action (default 4) |

- Gathering claims one free hand (own) while the legs keep walking. Drinking from a thrukk claims the mouth (own) and the thrukk (world), so a second agent can't drink until the first finishes or is interrupted.
- Attaching a graft relates it with `ResourceOf`; losing a limb unrelates it, which interrupts any action holding it. Despawning a world resource interrupts its holder the same way.
- An agent runs at most `Limits.RunningActions` actions at once (default 16).
- The limits are one value, `engine.Limits{RunningActions, WorldClaims, OwnResources}`, set per engine with `Load(..., engine.WithLimits(l))` and validated there: running actions from 1 to 255, world claims from 0 to 255, own resources from 0 to 64. `engine.DefaultLimits()` is the one default. Resume refuses a save whose agents or actions exceed them.
- A claim that needs a part the agent lacks appends the zero Entity in its place, and a despawned entity counts the same: the action doesn't start, as when a check fails, with no error. Whether a part is otherwise usable, such as broken by a game rule, is the game's check.
- A claim that picks nothing, or an action with no claim, still starts the action, holding nothing; that is the explicit way to start without holding.
- A claim that breaks the rules is an error, distinct from an action that simply doesn't start: more than `Limits.WorldClaims` world resources, an Own entity that isn't one of the agent's resources, or a World entity that is one of the agent's own. Begin skips the intent and the error is returned from `Step`.
- Relating an own resource past `Limits.OwnResources` skips the link at the commit, and the error is returned from `Step`.

### Claims on another agent's parts

An own resource can also be claimed as a world resource by a different agent: a grapple holds the victim's arm, a disarm holds their hand. While another agent holds it, its owner can't use it, and the claim interrupts whatever the owner was doing with it: the owner's use doesn't block the world claim, which starts and pre-empts the owner's action. A world claim already holding it (`HeldBy`) blocks both the owner and other agents. `Free` reports such a resource as not free whenever any action holds it, its owner's included, so a claim that only takes free resources never pre-empts.

### When an object or holder disappears

When an entity is despawned, the core interrupts every action whose intent has it as its object, holds it as a resource, or is run by it. Despawning an owner also despawns, in the same commit, every entity it owns through `ResourceOf`, down chains of owned owners; world resources it holds are only released. Each owner's resources go first, oldest spawned first, each after its own resources, then the owner; every one is despawned exactly as if despawned alone, so its `Interrupted` events come in that order, including for an action of another agent that holds one of the parts. Effects never see a dead object by default. Ark entity IDs carry a generation counter, so a stale reference is detected with one comparison.

### Phases and effects

- Each phase has a tick count and three ordered lists of effects: `start` when it begins, `every` on each tick of it, and `end` when it finishes. Each list runs in order, so one phase can heal and then apply a status without a one-off Go function. A phase of 0 ticks starts and ends within the same tick.
- An area effect is an `every` effect on a phase that asks the space module what lies within reach. The core doesn't know what an area is.
- `Context.Mark(e)` returns true the first time an entity is marked during one action, so an area effect touches each entity once.
- Interrupting is a command: it skips the remaining phases, releases the claim, and emits an `Interrupted` event that reactions can respond to, for example by dropping what was carried. `Interrupted` is a built-in event type: its handle is `engine.Core.Interrupted`, and data names it `interrupted`.
- Starting is a command too: `Engine.Actions.Start(intent)` from an effect, a reaction or setup code begins the intent's action at that commit, in log order, after the commands queued before it. Its check and claim run as for a policy's intent: a failing check or a missing or held part means it doesn't start, with no error, and a world claim pre-empts as usual. It is a no-op if the agent or the intent's non-zero object is gone by then. Like a policy's intent, it can start a second instance of an action the agent already runs when the claim finds free parts (a second hand); held parts stop it. An effect can so make another agent react in the same tick.

## Agents

An agent is an entity with a policy. A policy is registered Go that reads what the agent can see and appends intents.

```go
type Intent struct {
    Agent  core.Entity
    Action core.Reference[actions.ActionDefinition]
    Object core.Entity // the other entity the action is about, if any; its despawn ends the action
}
```

- An intent carries no aim or position. Aim is a component on the agent, owned by the space module (hexspace's `Facing`): the caller writes it in place before starting the action, and the action's rules read it.

- A policy is asked when the schedule says its agent is due. The default schedule makes an agent due when it is spawned, when one of its actions ends or is interrupted, every tick if its template sets `every_tick = true` (the player's input policy), and on every tick while it runs no actions. A game can register its own with `rules.Schedule`, for example to run a player phase and then an enemy phase, or to decide only when something changed; it can call or wrap `actions.DefaultSchedule(a, buf)`, and read each agent's flag with `Agent.Due()`.
- A policy registered with modes (`rules.Policy(r.Rules(), name, fn, modes...)`) is asked only in those modes; with none it is asked in every mode. In any other mode its agents are skipped whatever the schedule says: they stay due, and actions they already started keep running and end as usual, since Begin and Advance run in every mode.
- Begin runs each intent's check and claim; legal intents start, and the rest are dropped. A policy that wants to retry simply asks again next time. A claim that breaks the rules (see The concurrency rule) is also dropped, and its error is returned from `Step`.
- Until the observation pattern lands in E2, policies read state directly. After E2 they read only what their agent has seen or heard.

## Reactions and triggers

There are two ways to respond to an event. A reaction is registered Go that runs for every event of a type. A trigger is data attached to one entity: when an event of a type happens within its scope, it runs a list of effects. Most content-specific rules (a charm that glows when its bearer is healed, an item with an on-use effect, a status that ticks each turn) are triggers, so they live in data rather than in one-off Go.

### Events

Event types are registered with a name and a function that says which entity each event is about: `events.Register(r.Events(), name, subject)`, or `events.RegisterInput` for an input event (see Input, reactions and the client). The name lets data refer to the event type. The subject lets the core deliver each event only to the triggers that care. The core registers one event type of its own, `Interrupted` (data name `interrupted`, subject the agent), so data can trigger on interrupts like any other event.

### Triggers

```toml
[template.glowing_charm]
[[template.glowing_charm.trigger]]
name     = "glow_when_bearer_healed"
on       = "was_healed"
scope    = "resource_of"       # the entity this one is a resource of
priority = 10
run      = [ { use = "glow", strength = 6 } ]
```

- **Scope** says whose events count: `self`, the entity at the other end of a registered relation (such as `resource_of`), or `any`.
- Triggers come from templates and definitions and are stored in a core-owned `Triggers` component. A trigger's effects run with the entity carrying it as the agent and the event's subject as the intent's object.
- A trigger written inline in a template must have an explicit `name`, which makes it a trigger definition. Other templates may reuse the name: identical raw TOML contents share one definition, and different contents are a load error. Listing the same name twice in one template is an error, and so is an inline name that collides with a top-level `[trigger.<name>]`.
- Adding or removing a trigger at run time is a command, so a charm gains its trigger when it's attached and loses it when it's removed.

### Order

When an event is delivered, every matching reaction and trigger runs in one defined order:

1. Higher priority first. Reactions and triggers share one priority scale; the default is 0.
2. Ties break by registration order for reactions, then by the order entities were created for triggers.

Events are delivered first in, first out. `Event.EmitFirst` puts an event at the front of the queue instead, for rules like "before anything else happens." The order is part of the deterministic state, so it never depends on map iteration or timing.

## Logic, data and registration

Logic is Go and data is files. Data files hold values and references by name; Go holds behavior. If something needs an `if`, a loop or arithmetic on runtime state, it is Go. The game hands its Go logic to the engine through one registry, and data files refer to it by name.

| Files | Go |
| --- | --- |
| Tuning numbers: phase lengths, costs, rates | Effects, checks, claims and policies |
| Definitions and templates: actions, entity templates, game definition tables | Component, relation, definition, parameter and event types |
| References by name: which effect a phase runs, which template spawns | Formulas and conditions |
| Config: keybinds, window, debug flags | Systems, procgen generators |
| Dialogue and other text | Which text plays and when |

### Registering Go logic

Each game module exposes one function, `Register(r *engine.Registry) error`, and `main` calls them in order. Every registration is one line, and type parameters are inferred from the function you pass wherever Go allows. Registering a component, relation or event type returns a handle, which game code keeps and uses to reach that type. Registration never panics: a call that can fail, such as one with a duplicate or reserved name (a component or relation can't be named after a reserved template key: `policy`, `every_tick`, `scope`, `child` or `trigger`), a name a system and a registered function would share, or a component, relation or event type whose values can't be saved (for example one with a map, interface or function field, or a `CheckReference`, `ClaimReference`, `EffectReference`, `EventReference` or `ScopeReference` field), returns an error. Registration also closes with the first successful `Load` or `Resume`: that seals the registry, and every later registration on it (component, relation, mode, reserved key, definition kind, event, feed, module, check, claim, effect, policy, schedule, reaction or system) returns the error "registry is sealed: it was already used to build an engine". A sealed registry still builds any number of further engines, and nothing about a save or a hash changes.

| Call | Registers | Data refers to it as |
| --- | --- | --- |
| `world.Component[T](r.World(), name)` → `(world.Table[T], error)` | A component type templates can set; the handle has Get, Has, Add and Remove | A table in a template |
| `world.Relation[R](r.World(), name)` → `(world.Links[R], error)` | A relation type, which embeds `core.RelationMarker`; the handle has Relate, Unrelate and Target | `relate = name` on a child; a trigger scope |
| `content.Register[D](r.Content(), kind)` → `(kind uint16, error)` | A table of definitions of type D | `[kind.id]` sections; `core.Reference[D]` fields |
| `events.Register(r.Events(), name, subject)` → `(events.Event[E], error)` | An event type; `subject func(E) core.Entity` says which entity each event is about; the handle has Emit and EmitFirst | `on = name` in a trigger |
| `events.RegisterInput(r.Events(), name, subject)` → `(events.Event[E], error)` | An input event type, injected with `engine.Inject` and recorded; its values may hold no pointer, slice or map | `on = name` in a trigger |
| `events.RegisterFeed[E](r.Events())` → `(events.Feed[E], error)` | A presentation event type; the handle has Present and Drain | Not referenced |
| `r.World().RegisterMode(name)` → `(core.ModeID, error)` | A mode; the first one registered is the starting mode | `scope = name` in a template |
| `rules.Check(r.Rules(), name, fn)` → `error` | `fn func(*rules.Context, P) (bool, error)` | `check = { use = name, ... }` |
| `rules.Claim(r.Rules(), name, fn)` → `error` | `fn func(*rules.Context, P, *actions.Claims) error` | `claim = { use = name, ... }` |
| `rules.Effect(r.Rules(), name, fn)` → `error` | `fn func(*rules.Context, P) error` | An entry in a phase's start, every or end list, or a trigger's run list |
| `rules.Policy(r.Rules(), name, fn, modes...)` → `error` | `fn func(*rules.Context, buf []actions.Intent) ([]actions.Intent, error)`, asked only in the listed modes (none means all) | `policy = name` in a template |
| `rules.Schedule(r.Rules(), fn)` | `fn func(*rules.Environment, buf []core.Entity) ([]core.Entity, error)`, choosing which agents are due each tick; replaces the default | Not referenced |
| `rules.On(r.Rules(), event, fn, priority)` | `fn func(*rules.Context, E) error`, a reaction to every event of the handle's type | Not referenced |
| `rules.System(r.Rules(), name, after, modes, fn)` → `error` | `fn func(*rules.Environment, *rand.Rand) error`, run every tick after the built-in system `after` (`actions.Decide`, `actions.Begin` or `actions.Advance`), in the listed modes (nil means all); the names `commit`, `decide`, `begin` and `advance` are reserved, and a system can't share a name with a registered function | Not referenced |
| `module.Register(r.Modules(), name, factory)` → `error` | An attached module, such as a space; the factory builds each engine's instance | Not referenced |

A game-side package, as an illustration:

```go
package garden

type Vitality struct{ Value, Max float32 }
type Heal struct {
    Reach, Arc float32
    Kind       core.Reference[RemedyKind] // "herbal" in data, checked and resolved at load
    Amount     float32
}
type Restored struct{ Who core.Entity }
type Wounded struct{}

var (
    vitality world.Table[Vitality]
    wounded  world.Table[Wounded]
    restored events.Event[Restored]
    hex      hexspace.Handles // from hexspace.Register
)

func Register(r *engine.Registry) (err error) {
    if vitality, err = world.Component[Vitality](r.World(), "vitality"); err != nil {
        return err
    }
    if wounded, err = world.Component[Wounded](r.World(), "wounded"); err != nil {
        return err
    }
    if restored, err = events.Register(r.Events(), "restored", func(e Restored) core.Entity { return e.Who }); err != nil {
        return err
    }
    rules.On(r.Rules(), restored, onRestored, 0)
    return errors.Join(
        content.Register[RemedyKind](r.Content(), "remedy_kind"),
        rules.Claim(r.Rules(), "free_hand", freeHand),
        rules.Effect(r.Rules(), "heal", heal),
    )
}

var near []core.Entity

func heal(c *rules.Context, p Heal) error {
    sp, _ := hexspace.From(c.Modules)
    aim := hex.Facing.Get(c.World, c.Agent) // written by the caller before the action started
    near = shapes.Arc(sp, c.Agent, *aim, p.Reach, p.Arc, near[:0])
    for _, e := range near {
        v := vitality.Get(c.World, e)
        if v == nil || !c.Mark(e) {
            continue
        }
        v.Value = min(v.Value+p.Amount, v.Max) // values change in place
        if v.Value == v.Max {
            restored.Emit(c.Events, Restored{Who: e})
        }
    }
    return nil
}

func onRestored(c *rules.Context, e Restored) error {
    return wounded.Remove(c.World, e.Who) // structure changes through the log
}
```

And the data that uses it:

```toml
[action.tend]
check = { use = "in_reach", reach = 1.2 }
claim = { use = "free_hand" }

[[action.tend.phase]]   # reach out
ticks = 18

[[action.tend.phase]]   # tend
ticks = 4
every = [ { use = "heal", reach = 1.2, arc = 90, kind = "herbal", amount = 12 } ]

[[action.tend.phase]]   # draw back
ticks = 22
```

### The context

`rules.Context` carries what registered Go needs and nothing else: the `Environment` (the subsystems: `World`, `Content`, `Events`, `Actions`, `Modules`, `Templates`, `Modes`, `Probe`), the `Agent`, the `Intent` being run (with its object), the current phase, and the RNG stream for the running function. It carries no input: input arrives as events.

- Reactions get an empty `Agent` and `Intent`. Triggers get the entity carrying them as `Agent` and the event's subject as the intent's `Object`.
- `Event.Emit(bus, e)` queues a typed event for its reactions and triggers at the next commit.
- `Templates.Spawn(template)` returns the new entity at once, so the caller can set components on it, relate it or place it through a space module in the same call: `seed, err := c.Templates.Spawn(p.Seed)`, then `velocity.Add(c.World, seed, Velocity{X: 3})`. The entity comes from a reserve of empty Ark entities the core creates at each commit, because Ark can't create entities while a query is running; if the reserve runs out while a query is running, Spawn returns an error. The template's components and any Adds land at the next commit, Adds last so they override the template's values; until then Get on the new entity returns nil.
- `World.Despawn`, `table.Add`, `table.Remove`, `links.Relate`, `links.Unrelate` and `Interrupt` queue structural changes, applied at the next commit in log order. `table.Add` and `table.Remove` return an error instead of queueing on a table the core owns.
- Values mutate in place through the pointer Get returns, as in the example; structure changes through the log. Components owned by the core (handles such as `Engine.Actions.Running`) or the standard library are read through their read methods and changed only through their owner's commands or input components.
- The handles and the Query functions are the only way to reach state. They are methods on the subsystems the `Engine` exposes (and the `Environment` that registered functions receive), so effects, systems and the client use the same calls.
- `c.Mark(e)` returns true the first time e is marked during the current action.

### Loading data

Data files are TOML 1.1, decoded with BurntSushi/toml into the registered Go types. TOML is explicit about types, allows comments, and has no significant indentation. A list of structured things, such as an action's phases or a template's children, is written as repeated array-of-tables sections (`[[action.tend.phase]]`) rather than one long inline value.

1. **Parse** every file in the data folder.
2. **Decode** each section into its registered Go type. Parameters decode into the registered function's parameter struct.
3. **Resolve** every name (`core.Reference` fields and effect, check, claim, policy, template and relation names) to an ID.
4. **Validate:** unknown fields, unknown names, type mismatches and an action with no phases stop the load with the file and line. A template with more children related by `resource_of` than `Limits.OwnResources` stops it with the file and line.
5. **Freeze** definitions into slices indexed by ID.

After loading, nothing in a tick uses a string key. The only map in a tick is a query's integer-keyed lookup of its cached filter.

### Hot reload

In development, a changed file is reloaded and its definitions swapped at a tick boundary. Definitions are looked up by ID when used, so phase lengths and effect parameters change on the next use. Reload keeps each definition's ID stable by name, so stored references stay valid; a definition removed from the data becomes nil in every reference that still names it. Template values are copied onto entities at spawn, so existing entities keep theirs until respawned. An action already running keeps the definition it started with, so reloading a three-phase action down to two can't strand anything in phase 3; the new definition applies from the next start. Changing Go still means a rebuild; a dev flag saves a snapshot on exit and resumes from it on launch, so the loop is edit, rerun, back in the same state.

### What the game never does

- Put conditions, formulas or control flow in data files.
- Reach into core internals. If the patterns can't express something, that's a core change, made deliberately.

## Core types

This is the exported surface of the engine for E0 and E1, by package. Each subsystem owns its state and its user-facing calls; packages import only downward (`core` < `world` < `events`, `content` < `actions`, `module` < `templates` < `rules` < `engine`). It contains patterns only. Task specs draw their API lists from it, and anything not listed needs a deliberate core change.

```go
// package core: the types every subsystem shares
type Entity struct{ /* wraps Ark's entity and its world's identity; IsZero(), String(), MarshalJSON, UnmarshalJSON (ID and generation only) */ }
type RelationMarker = ecs.RelationMarker // alias, because Ark checks for this exact type
type ModeID uint8
type Clock struct{ Ticks uint64 }
type Reference[T any] struct{ /* definition kind and ID; UnmarshalTOML resolves a name */ }
type CheckReference, ClaimReference, EffectReference struct{ /* function ID, parameter index */ }

// package world: entities, tables, the command log, modes
type Schema struct{ /* registration: Component, Relation, RegisterMode */ }
func Component[T any](s *Schema, name string) (Table[T], error)
func Relation[R any](s *Schema, name string) (Links[R], error)
type Table[T any] struct{ /* Get(w, e), Has(w, e), Add(w, e, v) error, Remove(w, e) error */ }
type Links[R any] struct{ /* Relate(w, from, to), Unrelate(w, from), Target(w, from) */ }
type World struct{ /* Alive, Adopt, Despawn, Resources, OwnerOf, ResourceOf (the core relation) */ }
func New(schema *Schema, log *Log, codec snapshot.Codec) (*World, *Controller, error) // the Controller is the engine's alone
type Modes struct{ /* Current, Set, Scope, Name, ByName */ }
func Query1[A any](w *World, a Table[A]) iter.Seq2[core.Entity, *A] // … Query4, with Row2, Row3 and Row4 for the extra rows
func Inspect(w *World, e core.Entity, buf []Entry) []Entry          // for debug tools only
type Entry struct {
    Name   string      // registered component or relation name
    Target core.Entity // a relation's target; zero for a component
    Value  any         // a copy of the value
}

// package events
func Register[E any](s *Schema, name string, subject func(E) core.Entity) (Event[E], error)
func RegisterInput[E any](s *Schema, name string, subject func(E) core.Entity) (Event[E], error) // values copied whole: no pointer, slice or map
func RegisterFeed[E any](s *Schema) (Feed[E], error)
type Source uint32 // who injected an input event; a tick's input is ordered by it
var ErrInputFull error
type Event[E any] struct{ /* Emit(bus, e), EmitFirst(bus, e) */ }
// (*Bus): Source() (Source, bool), the source of the input event being delivered
type Feed[E any]  struct{ /* Present(bus, e), Drain(bus, buf) */ }

// package content: definitions by kind
func Register[D any](s *Schema, kind string) (uint16, error)
func Lookup[D any](d *Definitions, name string) (core.Reference[D], bool) // setup code only, never in a tick
func Get[D any](d *Definitions, ref core.Reference[D]) *D
func Name[D any](d *Definitions, ref core.Reference[D]) string

// package actions: agents, actions, claims, intents, triggers
type Handles struct{ Held, Agents, Running, Triggers world.Table[...]; Interrupted events.Event[Interrupted] } // core-owned tables, reached as Engine.Actions.Held and so on; Add and Remove on them return an error. Spawned is templates.Handles.Spawned and Scoped is Engine.Modes' own table
type Intent struct {
    Agent  core.Entity
    Action core.Reference[ActionDefinition]
    Object core.Entity // the other entity it is about, if any
}
type Limits struct{ RunningActions, WorldClaims, OwnResources int } // engine.Limits; Validate() error
func DefaultLimits() Limits // 16, 4, 64
type Claims struct {
    Own   []core.Entity // the agent's resources; reused buffer
    World []core.Entity // up to Limits.WorldClaims shared entities
}
type ActionDefinition struct {
    Check  core.CheckReference `toml:"check"`
    Claim  core.ClaimReference `toml:"claim"`
    Phases []PhaseDefinition   `toml:"phase"`
}
type PhaseDefinition struct {
    Name  string                 `toml:"name"`  // optional, read through Running.State
    Ticks uint16                 `toml:"ticks"` // 0 = starts and ends this tick
    Start []core.EffectReference `toml:"start"` // each list runs in order
    Every []core.EffectReference `toml:"every"`
    End   []core.EffectReference `toml:"end"`
}
type TriggerDefinition struct {
    On       EventReference         `toml:"on"`
    Scope    ScopeReference         `toml:"scope"` // self, any, or a registered relation
    Priority int16                  `toml:"priority"`
    Run      []core.EffectReference `toml:"run"`
}
type Interrupted struct { Agent core.Entity; Action core.Reference[ActionDefinition] } // emitted when an action ends before its last phase
type Running struct{ /* up to Limits.RunningActions running actions; Actions(a, buf), State(a, i, held) */ }
type State struct{ Action; Phase uint8; PhaseName string; Elapsed, Remaining uint64; Intent Intent }
func DefaultSchedule(a *Actions, buf []core.Entity) []core.Entity // the default due rule, for a custom schedule to call or wrap
// (*Actions): Start(intent), Interrupt(agent, action), Free(resource), HolderOf(resource), Progress(agent, action)
// (*TriggerIndex): Add(e, trigger), Remove(e, trigger)

// package module: attached modules
type Module interface{ Snapshot() ([]byte, error); Restore(data []byte) error }
type Binding struct{ Content *content.Definitions; World *world.World }
type Binder, Hasher, Despawner, Counter interface{ /* optional, see Modules */ }
type Count struct{ Name string; Total uint64 }
func Register[T Module](s *Schema, name string, factory func() T) error
func Find[T Module](h *Host) (T, bool) // a module package's own From is this call

// package templates
type TemplateDefinition struct{ /* policy, every_tick flag, components, children with their relations, triggers, mode scope */ }
// (*Templates): Spawn(template) (core.Entity, error)

// package rules: the game's own logic
func Check[P any](s *Schema, name string, fn func(*Context, P) (bool, error)) error
func Claim[P any](s *Schema, name string, fn func(*Context, P, *actions.Claims) error) error
func Effect[P any](s *Schema, name string, fn func(*Context, P) error) error
func Policy(s *Schema, name string, fn func(*Context, []actions.Intent) ([]actions.Intent, error), modes ...core.ModeID) error
func Schedule(s *Schema, fn func(*Environment, []core.Entity) ([]core.Entity, error)) error
func On[E any](s *Schema, ev events.Event[E], fn func(*Context, E) error, priority int16) error
func System(s *Schema, name string, after actions.Builtin, modes []core.ModeID, fn func(*Environment, *rand.Rand) error) error
type RuleError struct{ Tick uint64; System, Rule string; Err error } // engine.RuleError; what Step returns when a function fails
type Environment struct{ World; Content; Events; Modes; Modules; Actions; Triggers; Templates; Probe; Clock }
type Context struct {
    *Environment
    Agent  core.Entity
    Intent actions.Intent
    Phase  uint8
    Rand   *rand.Rand
}
func (c *Context) Mark(e core.Entity) bool
type EffectParameters struct { Name string; When EffectWhen; Parameters any } // from (*Calls).Effects

// package engine: running the simulation
type Registry struct{ /* the zero value is ready to use; register everything before the first Load or Resume, which seals it; a sealed registry builds any number of engines; World(), Content(), Events(), Modules(), Rules(), Actions(), Templates() */ }
type Engine struct{ rules.Environment; /* unexported rest: the calls, the command log, the section book */ }
func Load(r *Registry, data fs.FS, seed uint64, opts ...LoadOption) (*Engine, error)
func Resume(r *Registry, data fs.FS, save io.Reader, opts ...LoadOption) (*Engine, error)
func InputHistory(ticks int) LoadOption // how many recent ticks of input are kept for Save; default 3600
func InputLimit(events int) LoadOption  // most input events one tick holds; default 16
func WithLimits(l Limits) LoadOption    // default DefaultLimits()
func Clock(now func() int64) LoadOption // monotonic nanoseconds for Probe.Timings; default Go's monotonic clock
func Inject[E any](e *Engine, source Source, ev events.Event[E], value E) error // queue input for the next Step; ErrInputFull past InputLimit
func (e *Engine) InputLimit() int
func (e *Engine) Step() error // delivers the injected input, finishes the tick and returns every commit error, joined; a function's error stops the tick and fails the engine
func (e *Engine) Tick() uint64
func (e *Engine) Hash() uint64
func (e *Engine) Save(w io.Writer) error
func (e *Engine) Reload(data fs.FS) error
type Timing = probe.Timing     // {Name string; Time time.Duration}: Probe.Timings lists systems in run order, then registered functions, then a final "commit" entry; function entries overlap system and commit entries, so don't sum them
type Counters = probe.Counters // {ActionsStarted, ActionsEnded, WheelSize int}: Probe.Counters returns the last completed tick's
type ModuleCount = probe.ModuleCount // {Module, Name string; Count int}: Probe.ModuleCounters(buf) appends the last completed tick's
```

Typed operations are methods on the handles and on the subsystems the `Engine` exposes as fields:

| Call | Does |
| --- | --- |
| `table.Get(w, e) *T`, `table.Has(w, e) bool` | Reach a component, written in place through the pointer; nil or false if absent |
| `table.Add(w, e, v) error`, `table.Remove(w, e) error` | Queue adding or removing a component; an error on a core-owned table or a handle from another registry |
| `links.Relate(w, from, to)`, `links.Unrelate(w, from)` | Queue a relation change; unrelating a resource interrupts what holds it |
| `event.Emit(bus, e)`, `event.EmitFirst(bus, e)` | Queue an event at the back, or the front, of the queue |
| `world.Query1(w, a)` … `world.Query4(w, a, b, c, d)` | Iterate entities with those components, with range-over-function loops |
| `content.Get(defs, ref) *D` | Look up a definition |
| `Templates.Spawn(template) (Entity, error)`, `World.Despawn(e)` | Spawn returns the entity now and queues its components; Despawn queues its removal |
| `Triggers.Add(e, trigger)`, `Triggers.Remove(e, trigger)` | Queue attaching or detaching a trigger, named by a `core.Reference[actions.TriggerDefinition]` |
| `Actions.Interrupt(agent, action)` | Queue ending the agent's running instances of an action and releasing their claims |
| `Actions.Start(intent)` | Queue starting an action at the next commit, exactly as a policy's intent; a no-op if the agent or object is gone |
| `Engine.Effects(action, phase, buf)` | Append a phase's effects with their registered names and data parameters, so a tool can preview what an action will do from the data its effects use; for tools, never a tick |
| `Modes.Set(mode)` | Queue a mode change; entities scoped to the old mode are despawned |
| `World.Resources(agent)`, `Actions.Free(resource)` | Iterate an entity's own resources (agent or not), without allocating, from a list the world keeps per owner, updated at commits by relate, unrelate and despawn |
| `links.Target(w, from) Entity` | Read the entity a relation points to, or the zero entity |
| `Actions.Running.Get(w, agent)` and the other core handles | Read core-owned state through its read methods: who holds a resource, which actions an agent is running, which template made an entity |
| `Modes.Scope(e, mode)` | Queue tying an entity to a mode, so it is despawned when that mode ends |
| `content.Lookup[D](defs, name) (Reference[D], bool)` | Find a definition by its name in data, for setup code such as spawning a scene; never in a tick |

### What game code cannot reach

Game code holds the subsystems the `Engine` exposes (a `*world.World`, a `*events.Bus`, `*actions.Actions` and so on) and nothing that builds or commits the simulation. Two mechanisms keep the wiring out of reach:

- `world.New` and `events.NewBus` return a second value, a `Controller`, next to the `World` and the `Bus`. It holds what only the engine's wiring uses: creating and destroying entities, running a commit, writing core tables (`world.Put`, `world.Delete`), registering despawn and release hooks, and the event bus's sources, reactions and delivery. The engine keeps the controllers unexported.
- Calls that are wiring but live on a type game code holds (`Actions.Decide`, `Begin`, `Advance`, `Enroll`, `SetHost`, `TriggerIndex.AddNow`, the `Probe` mutators, `Content.Namespace`, `world.Controller.LimitOwn`, `core.MakeReference`, `world.CoreComponent`) take an `internal/privilege.Token` as their first argument. Only packages inside the engine module can name that type, so no code outside it can make the call.

References decode through the one deliberate global of the engine, in `internal/loading`: `toml.Unmarshaler` gives `UnmarshalTOML` no context to carry a resolver, so a mutex lets one load run at a time and the loader sets the resolver for its duration. A save's `Shapes` record each type's layout with `entity` and `reference` standing for entities and definition references, and `Format` is 5; a save of another format is refused without migration.

### Built-in systems

Three core systems run every tick, in every mode, each followed by a commit. Standard-library and game systems attach after whichever one they depend on, in registration order. In timings they are named `decide`, `begin` and `advance`.

1. **Decide.** The registered schedule (or the default) picks the agents that are due; they run their policies and emit intents.
2. **Begin.** Each intent's check and claim run. Legal intents whose claimed resources are all free start (a world claim on another agent's in-use resource pre-empts it, see The concurrency rule), including those whose claim picks nothing (one naming a missing part doesn't start); phase 0's `start` effect runs. An invalid claim is skipped and its error returned from `Step`.
3. **Advance.** The timing wheel yields every action whose phase ends this tick. Its `end` effect runs, then the next phase's `start`, or the claim is released if it was the last phase. `every` effects run for actions currently in a phase that has one.

For example, a game using std/hexspace runs Decide, Begin, hexspace motion, hexspace index, Advance, then its own systems; Advance comes after the index so area effects see this tick's positions.

### Presentation feed

The simulation tells the client what happened through a one-way feed of presentation events: an item was gathered, a phase started, a sound should play. Nothing in the simulation reads the feed, so presentation can never change the outcome.

| Function | Does |
| --- | --- |
| `feed.Present(bus, e)` | Append a typed presentation event for this tick |
| `feed.Drain(bus, buf) []E` | Client side: append this tick's events of the handle's type to buf and return it |
| `Actions.Progress(agent, action)` | How far through its current phase an action is, from 0 to 1, for animating each phase |
| `running.State(a, i, held)`, `Actions.HolderOf(resource)` | A running action's definition, phase index and name, ticks into and left in the phase, and the entities it holds; which agent's action, by its index in `Running`, holds a resource, own or world |

### Saves

A save is a snapshot of the world, every module (the bytes its `Snapshot` returns, by module name, handed back to its `Restore` on Resume) and the RNG states, plus the recorded input (the last `InputHistory` ticks); Save writes it without clearing it. Saves carry a format version, currently 4; Resume rejects a save in any other format, such as an older one, with an error naming the version found and the version wanted. Definition IDs are assigned at load and can shift between launches when data files change, so saves store definition **names** and remap them to IDs when loading. Component types are saved under their registration names. A save from an older build whose components have changed shape needs a registered migration function; until one exists, loading it fails with a clear message rather than guessing.

### Core resources

| Resource | Holds |
| --- | --- |
| Definitions | Every definition table, frozen at load and swapped on hot reload |
| Modules | One instance of every registered module |
| Timing wheel | Running actions bucketed by the tick their phase ends |
| Buffers and queues | One reusable ordered command log for all commands and one queue per event type |
| RNG streams | One PCG source per registered system, function and reaction, plus a `core` stream, seeded from the world seed and a prefixed name (`system:<name>`, `fn:<name>`, `on:<i>`) |

### Core data kinds

| Section | Decodes into |
| --- | --- |
| `[action.<name>]` | `actions.ActionDefinition` |
| `[template.<name>]` | `templates.TemplateDefinition` |
| `[trigger.<name>]` | `actions.TriggerDefinition` |

A template names its policy, its components (from any registered package) and its children, each spawned with a relation to the parent. `every_tick = true` makes the spawned agent due every tick. A template has no position: a space module places what the game places. `policy`, `every_tick`, `scope`, `child` and `trigger` are reserved, so no component may be registered under those names:

```toml
[template.walker]
policy    = "wander"
body      = { radius = 0.3 }           # hexspace component
heading   = {}                         # hexspace component
speed     = 1.4                        # hexspace component
vitality  = { value = 10, max = 10 }   # game component

[[template.walker.child]]
template = "walker_arm"
relate   = "resource_of"

[[template.walker.child]]
template = "walker_arm"
relate   = "resource_of"

[template.walker_arm]
limb = { kind = "hand" }               # game component
```

### Standard library

| Package | Provides | Built from |
| --- | --- | --- |
| `physics` (own module) | `World` and `Config` at the root (moves and overlap/sector/ray/sight queries); `geometry` (vectors, facings, shapes, contact maths, sectors), `broadphase` (the grid and the point index), `movement` (swept circles and the plane solver); no engine dependency | Nothing |
| `std/hexspace` | The hex-and-depth space module; `Position`, `Body`, `Solid`, `BodyPart`, `Heading`, `Speed`, `Facing`, `Hitbox`; motion through `physics`; chunk generation through a registered generator; `[terrain.<name>]` data | The module contract, systems, components, commands |
| `std/shapes` | Arc, circle and part-hit queries over any space with `Near` and `At` on `physics/geometry`'s `Point` (`shapes.Space`), aimed by an explicit direction, testing parts with `physics` geometry | `physics` |
| `std/modifiers` (E1) | Derived values: a named quantity such as `healing_received` is computed by passing a base value through every modifier attached to the relevant entities, in stage order (add, then multiply, then clamp) and then by priority. Modifiers attach in data like triggers (`[[template.x.modifier]] quantity = "healing_received", op = "mul", value = 1.5`). The calculation is pure, so the client can preview a number without applying it | Components, relations, data |
| `std/planner` (E3) | Goal-oriented planning, offered as a policy | Policies, checks |
| `std/genetics` (E4) | Genomes, crossover, mutation, hooks for expressing genes into components | Components, actions, systems |

## Performance and optimization

Patterns cost nothing at run time when they are resolved at load and executed as flat loops over dense data. The budget is a 16.6 ms tick with headroom for rendering, so the simulation targets about 8 ms. Every pattern is defined so it can be made faster without changing its API.

### Where cost lands

| Rate | What runs | How it stays cheap |
| --- | --- | --- |
| Every tick, every moving body | Motion, collision, index upkeep | Concrete loops over Ark queries inside std/hexspace calling `physics` directly; no registered functions; one interface call per move for the terrain source |
| When a phase ends | `end` and `start` effects | Timing wheel: only actions changing phase this tick are touched |
| Every tick, per action in an `every` phase | Area effects and other per-tick effects | A short list of actions currently in such a phase |
| When an agent is due | Policies | Only on spawn, after an action ends or is interrupted, while the agent runs no actions, or for every-tick policies |
| Budgeted | Planning, warm and cold tiers (E3) | Sliced across ticks with a per-tick cap in work units (node expansions, entities visited), never wall-clock time, so the same seed still gives the same hash on any machine |

### Mechanisms

- **Timing wheel for phases.** Running actions sit in buckets keyed by the tick their phase ends. A hashed timing wheel (Varghese and Lauck, 1987) makes starting, cancelling and expiring a timer constant-time on average, so per-tick action cost scales with the actions changing phase, not the actions that exist.
- **Claims as bitmasks.** Each agent's own resources get bit positions, up to 64, and its held own resources are one `uint64`. Checking a claim is one AND; releasing it is one AND-NOT. World resources carry a core-owned HeldBy component instead, so checking one is a single lookup, and an action holds at most `Limits.WorldClaims` (default 4).
- **Batched boundaries.** Space module queries and policies are crossed once per query or decision, writing into caller-provided buffers. Nothing crosses a pattern boundary per entity per tick.
- **Registered functions stored typed.** Each effect, check and claim is a closure over its decoded parameter table, so calling one costs an index into the function table, one type assertion to reach its parameter slice, and an indirect call, with no boxing.
- **Typed handles.** Registering a component, relation or event type returns a handle holding its index and the identity of the registry it came from, so Get and Emit cost one integer compare and a slice lookup, with no string keys, and a query costs one integer-keyed map lookup of its cached filter. A handle used with an engine of another registry does nothing safely: Get and Target return nil or the zero entity, Has returns false, Relate, Unrelate, Emit, Present and Drain do nothing, a query yields nothing, and Add and Remove return an error. The identity is never saved or hashed. A bare generic function such as `Get[T]` would have to look the type up on every call, inside per-entity loops.
- **Generics at the edges, concrete code in loops.** Go compiles generic code by sharing one implementation per memory layout and passing a dictionary for type-specific operations, so calling a method through a type parameter can be an indirect call. Hot loops use concrete types; type parameters are for registration, storage and queries.
- **Data-oriented storage.** Ark keeps components by archetype in contiguous arrays, so loops over a few components stream through memory.
- **One ordered log.** All commands share one reusable log that a commit applies in order, because order across kinds is observable (`Remove` then `Add` leaves the component present; the order of `Interrupted` events decides the order reactions see them). Events get one reusable slice per event type.
- **Room for parallelism.** Systems can later declare the components they read and write, which lets non-conflicting systems run in parallel without changing game code. Per-system RNG streams and a fixed merge order keep that deterministic.
- **Abstraction is the biggest lever.** E3's warm and cold tiers keep most of the world out of the per-tick path entirely.

### Rules for hot paths

- No allocation per tick: buffers, queues and query scratch space are reused.
- No interface calls or boxing inside per-entity loops.
- No string keys in a tick. Integer-keyed lookups, such as finding a chunk, are fine where profiling says so.

### Measurement

- A headless **stress scene** is part of E0 and grows with E1: many toy agents moving and running concurrent actions over several resources each. It is the regression check for every change. It lives in the test-only package `engine/bench/` and uses only the engine's exported API: `go test ./bench`, run in `engine/`, checks that a steady-state tick allocates nothing and that runs are deterministic, and `go test -run xxx -bench Stress -benchmem ./bench` reports the tick-time distribution and per-system and per-function timings.
- Per-system and per-registered-function timings show in the client overlay, alongside counters: actions started and ended per tick, timing-wheel size, and every module counter. `Engine.Probe.Counters()` returns them for the last completed tick as an `engine.Counters` value, counted with plain integer increments. Ended counts every action that stopped running, after its last phase or interrupted. Timing-wheel size is the entries the wheel holds at the end of the tick, including stale entries of interrupted actions not yet swept. Module counters are reported by the modules themselves: a module that implements `module.Counter` returns running totals, such as the queries a space has answered, and the probe takes each one's difference at the end of every tick, so a query made between ticks counts toward the next one. `Engine.Probe.ModuleCounters(buf)` appends them as `engine.ModuleCount{Module, Name, Count}`, modules in registration order. `pprof` covers the rest.
- If tick time climbs as content is added, a registered function has leaked into a per-tick loop or a query has stopped batching.

## Constraints for coding agents

Every task spec states its exported API up front, and agents may not add exported identifiers beyond it. Most of the verbosity problem comes from agents inventing surface area, so the spec fixes the surface and the agent fills in the inside. These rules go in the repo's agent instructions file and in every task template.

### API surface

- **The task lists every exported type, function and method it adds,** with signatures. Anything else stays unexported. An agent that needs more files a follow-up task instead of adding it.
- **No method without a caller in the same change.** No speculative helpers, "for later" accessors or convenience overloads.
- **Plain structs with exported fields,** except components a package owns, whose fields are unexported with read methods so other packages can't write them. No setters, and no constructors that only assign fields.
- **Functions over methods** unless the function mutates its receiver's own state.
- **No interface until two implementations exist.** The designed exception is `module.Module` and its optional extras.
- **No wrappers** around Ark, Ebitengine or the TOML decoder. The exceptions are the handles and the `Query` functions, which are the ownership boundary.
- **No instances in the core.** If a task needs a body, item, limb or need, it belongs in the standard library or the game.
- **No managers, factories, builders, registries of registries, or option-struct pyramids.**

### Code shape

- Doc comments only on exported identifiers, one sentence, saying what it's for rather than restating the code.
- No comments that narrate code. No logging in tick paths.
- Errors at load time, registration and I/O boundaries, and from `Step`. Registered tick code returns an error, which stops the tick and fails the engine (see Simulation loop). The core never panics: misuse returns an error, either to the caller (`Spawn`, `table.Add`) or, when it is found while applying commands or starting actions, from `Step` after the tick finishes.
- **Result buffers.** A hot-path call that produces a list takes a `buf` slice from the caller, appends its results to it, and returns the slice. Returning it is necessary because appending past the buffer's capacity moves it to new memory, which the caller's variable wouldn't see. So the call site always reassigns, and passes `buf[:0]` to reuse the memory while dropping the old contents: `nearby = sp.Near(p, 12, nearby[:0])`. Results are only valid until the next call that reuses the same buffer; copy them out to keep them. Once each buffer reaches its peak size, these calls allocate nothing. `Near`, `Neighbors`, `Policy`, `Schedule`, `Drain`, `SystemTimings`, `Running.Actions`, `Running.State`, `Triggers.All`, `Inspect` and `Effects` follow this rule.
- Tests only for non-trivial logic: hex math, collision, data decoding, determinism. No tests of tooling, of trivial code, or of tests.

### Review checks

- The exported-identifier diff matches the task's API list. `go doc` output before and after is the quick way to compare.
- The stress scene's tick time hasn't regressed.

## Engine milestones

The core is two milestones, E0 and E1, built in a fresh repo before any game code exists. Later core patterns and standard-library packages are added just before the game milestone that needs them. Each gate is checked with toy instances in the top-level `examples/` modules, never with game content.

| Milestone | Scope | Gate |
| --- | --- | --- |
| E0 State, systems, modules | `Engine`, built-in system order, commits, typed commands, events and reactions, RNG streams, the state hash; the module contract; std/hexspace with chunks, motion and collision; a bare Ebitengine viewer with timings | 500 toy bodies wander within the 8 ms tick budget in the viewer and headless; the same seed gives the same state hash after 10,000 ticks |
| E1 Actions, agents, data | Actions with checks, claims and phases, resources, the timing wheel, interrupts; agents, policies and intents; the registry, data loading, templates, hot reload; std/shapes; snapshot resume | Toy agents with several toy resources run concurrent actions defined in data; an action needing a held resource doesn't start; editing a data file changes timings live; stress-scene tick time holds |
| E2 Observation | The observe pattern: what an agent can see, what it remembers, what it hears from others | Before the game's populated-world milestone; agents provably can't act on entities they haven't observed |
| E3 Abstraction | Hot, warm and cold tiers, project and lift, cheap time skips; std/planner | Before the game's populated-world milestone; warm and hot outcome distributions match on tracked statistics |
| E4 Genetics (std) | std/genetics: genomes, crossover, mutation, expression hooks | Before the game's evolution milestone; a headless toy population shifts a trait under steady selection |

E1 also covers injected, recorded input, interrupts on despawn, claims on another agent's parts, hot reload that leaves running actions alone, the presentation feed, name-based saves, multi-effect phases, triggers with a defined order, modes, and std/modifiers, which the game's first slice needs for derived values.

### Tooling

Tooling is built alongside the milestones, because authoring at Ultima-level density depends on it:

| Tool | Milestone | What it shows or does |
| --- | --- | --- |
| Timings overlay | E0 | Per-system and per-function tick time, counters |
| Entity inspector | E0 | Components, relations and owners of any entity under the cursor |
| Action timeline | E1 | Each agent's running actions and phases over time, the old tick timeline as a debug view |
| Live tuning with write-back | E1 | Nudge a value while watching, then write it back to its TOML file |
| Time travel | E1 | Step backward by replaying the recorded input from an earlier snapshot, which the game keeps for this |
| Scripted headless scenarios | E1 | Run a set-up situation for N ticks and check the outcome, for balance and regressions |

The entity inspector reads the core through a small read-only introspection API that knows no game types. `world.Inspect(w, e, buf)` appends one `Entry` per component and relation on a live entity, in registration order: its registered name, a relation's target, and a copy of the value as `any`, which the viewer formats with `fmt` (core components such as `Spawned` or `Running` can be type-switched and read through their read methods). `Alive` says whether an entity exists, `Entity.String` prints it as ID and generation, and `DefName` and `ModeName` turn definition references and mode IDs into their names, so the inspector can show the spawning template, running actions, triggers and mode scope. It is built on the type each table recorded at registration and runs only when a tool calls it, so it costs a tick nothing; it allocates for the value copies and is never for tick code.

After E1, the game's first slice is the first real test. If it needs something the patterns can't express, that's a deliberate core change, not a game-side workaround.

## Open questions

- [ ] **Dialogue format:** plain data files, or an existing narrative format such as Ink or Yarn? Decide before the story work.
- [x] **Cross-machine determinism:** decided: not required. Float32 positions are deterministic on one machine and build, which is all replays and saves need. Fixed-point positions would be revisited only if they measured faster.
- [ ] **Chunk size and generation radius** around the player, to be set from the stress scene in E0.
- [ ] **Debug and optimized build modes:** which checks go in a debug build (event contents, extra assertions) and how it is selected (build tag vs runtime option)?
