// Package render is the client's bare Ebitengine viewer: it injects the game's input events, steps a simulation, runs the game's Painters (its world drawing), draws the sprites they and the game's Scene yield through a Camera, and overlays timings and an entity inspector. It knows no space or map layout: a game draws its hex, square or continuous world in its own Painter (see examples/wander at the repository root).
//
// The viewer is in this package; its parts are in nested packages: options (every tunable choice, starting from options.DefaultOptions), scene (Scene, Painter, Sprite and Camera, the game's side), atlas (sprite sheets) and clock (a fine monotonic clock for engine.Clock).
package render
