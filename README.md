# Heron

A deterministic 60 Hz simulation engine for Go, with an optional standard library and a bare Ebitengine viewer. It is named after Heron of Alexandria, who described the first steam engine.

The engine knows nothing about any particular game: no hex grids, limbs, worlds or levels. A game supplies its own space, components, actions and data, and the engine steps them the same way every time.

## What it is

- **Deterministic.** The same seed and the same input give the same state hash on every run. Saves are name-based JSON, and a save plus its recorded input resumes exactly.
- **No panics.** Misuse returns errors, either to the caller or from `Step`. Errors are surfaced at load time where possible.
- **No allocation per tick** on the hot paths. A test checks it.
- **Data-driven.** Actions, templates, triggers and definitions load from TOML, with file and line in every error. Hot reload is supported.
- **Built on [Ark](https://github.com/mlange-42/ark)**, a typed ECS, and [BurntSushi/toml](https://github.com/BurntSushi/toml).

## Modules

Four Go modules in one workspace:

| Module | What it is | Depends on |
|---|---|---|
| [`engine`](engine) | The core, composed of subsystems the `Engine` exposes as fields: `world` (entities, tables, command log), `events`, `actions` (agents, claims, resources, scheduling), `content` (TOML definitions), `templates`, `space`, `rules` (registered game logic), and the shared types in `core` | Ark, TOML |
| [`std`](std) | Optional parts that need no game: `hexspace` and `gridspace` (two reference spaces), `shapes`, `modifiers` | `engine` |
| [`render`](render) | A bare viewer: steps a simulation, draws sprites and textures through a camera, with an overlay, timing stats and an entity inspector. It knows no space or map layout; a game draws its own world in a `scene.Painter` (`render/scene`; `render/options`, `render/atlas` and `render/clock` hold its options, sprite sheets and clock) | `engine`, Ebitengine |
| [`examples/wander`](examples/wander) | A client built on all three: 500 bodies wandering on a hex arena. Its hex painter is example code, not a library | `engine`, `std`, `render` |

`render` has one more example, `render/examples/duel`, which needs only the engine and render.

## Building and checking

Requires Go 1.27 and [`just`](https://github.com/casey/just).

```sh
just          # build, vet and test every module
just fmt      # list files gofmt would change
just bench    # stress and worst-case benchmarks (report-only)
```

The modules require each other at `v0.0.0` and are resolved by [`go.work`](go.work), so build from inside this repository. Run an example with:

```sh
cd examples/wander && go run .
```

In the viewer, right-drag pans, the wheel zooms, a left click pins an entity in the inspector, and F1 and F2 toggle the overlay and inspector. Every key, colour and threshold is an option; see `options.Options` in `render/options`.

## Documentation

- [Engine Core: Design](docs/engine-core-design.md): the model, the rules, the exported API and the milestones.
- [Simulation and Levels of Detail](docs/simulation-and-levels-of-detail.md): how a game uses the engine, and the plan for detail levels.
- [std API](std/API.md): every exported identifier in `std`.

## Status

This is a hobby project, built for simulation experiments. It is early: the engine, `std` and `render` build and pass their tests, but nothing is tagged and the API will change. There is no support, no roadmap promise and no licence, so all rights are reserved and it is not offered for reuse.
