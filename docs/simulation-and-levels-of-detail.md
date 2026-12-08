# Simulation and Levels of Detail

Split out of The Dreaming Heptarchy — Real-Time Redesign, which now lives in the achlydesa-oneirocracy repo at docs/The Dreaming Heptarchy — Real-Time Redesign.md.

## Engine and simulation

The simulation stays discrete. It moves from a priority-ordered event queue to a fixed step at 60 Hz, where every system in the current mode runs over every hot entity, in a fixed order, every tick. That removes the "who acts next" logic, which is where the old engine got convoluted.

The engine is game-agnostic and specified in its own document, engine-core-design.md, including the rules and content data model. This section covers how the game (The Dreaming Heptarchy, designed in the achlydesa-oneirocracy repo) uses it.

### Stack

- **Language:** Go. The convolution was architectural, not a language problem. The expensive work (planning, pathfinding, breeding) is solved by level of detail and per-tick budgets. Revisit only if profiling shows the hot tier can't hold 60 Hz with a realistic population, and even then port only the hot kernel.
- **Rendering:** Ebitengine. The renderer reads simulation state and interpolates between ticks. It never writes to the simulation.
- **ECS:** Ark, with our own JSON saves built on Ark's entity dump and load. Each system is a plain function over Ark queries.
- **GC discipline:** no allocation per tick on hot paths. Pool events and reuse slices.

### Time and space

- One tick is 1/60 s. Action timings in content data are tick counts, so they read like frame data.
- Terrain uses 1.5 m hex cells and 1.5 m depth steps, the same world model as before, rebuilt in the new engine.
- Bodies hold sub-cell positions and collide with hex terrain. They update in discrete steps but aren't snapped to cell centers, which is what makes spacing and dodging work.

### Tick order

Three built-in core systems run every tick: Decide, Begin and Advance. The standard library's hex grid adds motion and its spatial index, and game systems attach after whichever system they depend on. The Core types section of engine-core-design.md defines each one.

Queued commands and events apply at a commit after every system, so no system calls into another. Interrupts such as stagger are commands that end an action early and release what it held, with no callback into a scheduler.

### Level of detail

Every agent is an individual in every tier. Only the update rate and fidelity change.

| Tier | Where | Update rate | What runs |
| --- | --- | --- | --- |
| Hot | Around the player | Every tick (60 Hz) | Full combat, collision, interaction |
| Warm | The surrounding region | About once a second | GOAP plans as abstract moves on a nav graph; fights auto-resolve from the same limb and weakness stats |
| Cold | The rest of the world | About once per in-game hour | Travel, needs, births, deaths, breeding |

When an agent is promoted to a hotter tier, it's snapped onto the nav graph and handed its current plan. Warm auto-resolve uses the same stats as hot combat, so an outcome you didn't see is consistent with one you would have.

## Moved from the game design

### Retained from the turn-based design

- **Engine philosophy:** logic in Go registered with a game-agnostic engine, data in files, a controller on every agent, needs and wants with goal-oriented action planning (GOAP), and knowledge built from sight and hearsay.

### What changes

| Area | Turn-based design | Real-time design |
| --- | --- | --- |
| Scheduling | Priority-ordered event queue across limb clocks | Fixed-step 60 Hz pipeline; every system in the current mode runs every tick |
| Bodies in space | Snapped to hex cells | Sub-cell positions over hex terrain |
| Rendering | Bubble Tea (ASCII) | Ebitengine sprites |

### Actions as frame data

An action claims the limbs it needs; to the engine they are just resources the action holds.

### Verbs

Verbs are registered Go behaviors, and data decides which apply to which things.

A registered check decides whether a verb is legal for this actor, target and tool, the same way combat intents are checked.

### Expression

A registered Go function per species family maps the genome onto body parts, resistances and appearance; the loci and their bounds are data.

### Development plan

The rewrite starts in a fresh repo with a game-agnostic engine core (E0 and E1), specified in Heron's Engine Core design (achlydesa-heron/docs/engine-core-design.md). Game milestones (G) follow, and each later engine module is built just before the game milestone that needs it.

### Working rules

- Every task lists its exported API, and agents add nothing exported beyond it. The full rules are in Heron's Engine Core design.
- Profile from E0 onward. No allocation per tick on hot paths.

### Risks

| Risk | Where it bites | Mitigation |
| --- | --- | --- |
| Behaviors leak into per-tick loops | E1 onward | Behaviors run at event and decision rate only; the stress scene catches regressions |
| Moving agents between tiers breaks consistency | E3 | Warm tier uses hot-tier stats; promote by snapping onto the nav graph |
| Garbage-collection hitches at 60 Hz | E0 onward | Pooling and buffer reuse; profile at every milestone |
