// Package physics is Heron's physics library: a World of colliders (circles, boxes, convex polygons) that moves circles with move-and-slide and answers overlap, sector, ray and sight queries, and its Config. Package geometry holds the shapes and maths they share, broadphase the grid and the point Index, movement the swept circle and plane solver. It knows no engine: a space composes it, feeding it its bodies each pass and its terrain through a StaticSource, and keeps its own state, save and hash.
//
// Terrain and bodies are one concept, a Collider; terrain cells come from a StaticSource on demand, so loading or dropping terrain costs nothing here. A World holds one pass's bodies, rebuilt with Reset, Add and Build; an Index holds points for Near.
//
// Determinism: the same inputs give bit-identical results on one machine (across machines is not promised). Everything is float64 inside; every sum of products converts each product to float64 first, which the Go spec says rounds it, so no platform may fuse it into an FMA. Where order could matter it is canonical: bodies in Key order, then index order; results in index order.
//
// Zero allocations: once a World is built from a Config whose Capacity covers the scene (or an Index sized for it), no tick (Reset, Add, Build, moves, queries, a changing StaticSource) allocates. A buffer that outgrows its hint grows once, which allocates, and counts one growth in Growths; a pre-sized scene shows zero allocations from the first tick and Growths stays zero. Result buffers passed in by the caller follow the result-buffer rule and are the caller's to size.
//
// No panics: bad configs and shapes are errors at construction; degenerate inputs (NaN, infinities, zero radii, coincident centres, unknown indices) give safe results such as no move, no hit or not visible.
package physics
