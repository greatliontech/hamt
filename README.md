# hamt

[![Go Reference](https://pkg.go.dev/badge/github.com/greatliontech/hamt.svg)](https://pkg.go.dev/github.com/greatliontech/hamt)
[![CI](https://github.com/greatliontech/hamt/actions/workflows/ci.yaml/badge.svg)](https://github.com/greatliontech/hamt/actions/workflows/ci.yaml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

`hamt` is a generic persistent hash map for Go implemented as a 32-way
Compressed Hash-Array Mapped Prefix-tree (CHAMP).

Every `Map` update (`Set`, `Delete`) returns a new map while leaving previous
maps intact as immutable snapshots that share unmodified subtrees. A published
`Map` is safe for concurrent readers without locks as long as callers do not
mutate data reachable through keys or values.

## Installation

```bash
go get github.com/greatliontech/hamt
```

## Usage

### Default Key Identity (`==`)

The zero value of `Map[K, V]` is an empty map ready to use without calling
`New`. Both the zero value and `New` key the map by Go language equality (`==`)
with a hash function seeded once per process:

```go
var m hamt.Map[string, int]
m = m.Set("jane", 100)

v, ok := m.Get("jane")
fmt.Println(v, ok) // 100 true

next := m.Delete("jane")
fmt.Println(next.Len(), m.Len()) // 0 1

m.Range(func(k string, v int) bool {
	fmt.Println(k, v)
	return true
})
```

### Custom Key Identity (`Hasher[K]`)

`NewWithHasher` defines key identity via a custom `Hasher[K]` (for example,
case-insensitive string keys or deterministic seedless hashing). Passing a nil
`Hasher` panics immediately:

```go
m := hamt.NewWithHasher[string, string](caseInsensitiveHasher{})
```

`Hasher[K]` requires `Equal` to be an equivalence relation, equal keys to
produce equal 64-bit hashes, hashes to remain stable while a key is stored, and
`Hash`/`Equal` to be safe for concurrent calls when maps sharing the `Hasher`
are accessed concurrently. Full 64-bit hash collisions between distinct keys
are resolved in compact collision leaves via `Equal`.

### Bulk Construction and Batch Updates (`Builder`)

`NewBuilder` and `NewBuilderWithHasher` build a map from scratch by mutating
owned nodes in place before `Builder.Map` freezes and returns the immutable
`Map` in O(1) time (invalidating the builder):

```go
b := hamt.NewBuilder[string, int]()
b.Set("jane", 100)
b.Set("susy", 200)
m := b.Map()
```

To apply a batch of updates to an existing `Map` without per-operation path
allocations, `m.Builder()` initializes a `Builder` that shares `m`'s nodes
copy-on-write on first touch along each mutated path and mutates builder-owned
nodes in place thereafter:

```go
b := m.Builder()
b.Set("susy", 250)
b.Set("alex", 300)
b.Delete("jane")
m2 := b.Map() // m remains unchanged
```

## Design Notes

- **32-way CHAMP layout:** Each branch node packs two 32-bit bitmaps (`dataMap`
  for inline key/value entries and `nodeMap` for child subtrees) alongside
  compact entry and child slices. Inline entries stay near the root until a
  5-bit hash fragment collides, keeping shallow trees compact and cache-local.
- **Canonical deletion:** Deleting entries collapses singleton non-root
  branches and two-entry collision leaves back into their parents, so maps
  retain canonical shape independent of insertion and deletion history.
- **Co-allocated slabs:** Persistent node clones co-allocate the 56-byte node
  header with small entry and child backing arrays in a single heap object,
  cutting per-write allocations in half.

## Benchmarks

Median latency and allocations (`go test -bench=. -benchmem`, 6 interleaved
runs) across map sizes (entries in map):

### Intel Core Ultra 7 258V (`linux/amd64`)

| Operation (`Map[uint64, int]`) | 1 | 8 | 32 | 1,024 | 32,768 |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `Get` (hit) | 9.8 ns | 10.2 ns | 11.8 ns | 22.5 ns | 37.4 ns |
| `Get` (miss) | 9.5 ns | 11.5 ns | 10.3 ns | 12.3 ns | 16.3 ns |
| `Set` (insert) | 82.6 ns (1 alloc) | 202 ns (1 alloc) | 270 ns (2 allocs) | 473 ns (2–3 allocs) | 800 ns (4 allocs) |
| `Set` (overwrite) | 67.2 ns (1 alloc) | 164 ns (1 alloc) | 235 ns (1 alloc) | 436 ns (2 allocs) | 829 ns (3 allocs) |
| `Delete` (hit) | 11.3 ns (0 allocs) | 158 ns (1 alloc) | 249 ns (1 alloc) | 507 ns (2 allocs) | 858 ns (3 allocs) |
| `NewBuilder` (full build) | 66.6 ns | 521 ns | 2.44 µs | 97.1 µs | 5.24 ms |

| Operation (`Map[string, *V]`, 36-byte keys) | 32 | 1,024 | 32,768 |
| :--- | ---: | ---: | ---: |
| `Get` (hit) | 18.1 ns | 33.6 ns | 56.4 ns |
| `Set` (insert) | 376 ns (2 allocs) | 628 ns (2–3 allocs) | 677 ns (4 allocs) |
| `Set` (overwrite) | 293 ns (1 alloc) | 542 ns (2 allocs) | 688 ns (3 allocs) |
| `Delete` (hit) | 351 ns (1 alloc) | 636 ns (2 allocs) | 735 ns (3 allocs) |
| Batch 16 updates (persistent `Set`) | — | 8.98 µs (42 allocs) | 10.85 µs (58 allocs) |
| Batch 16 updates (`Map.Builder`) | — | 6.65 µs (26 allocs) | 10.74 µs (41 allocs) |

### AMD Ryzen AI 9 HX 370 (`linux/amd64`)

| Operation (`Map[uint64, int]`) | 1 | 8 | 32 | 1,024 | 32,768 |
| :--- | ---: | ---: | ---: | ---: | ---: |
| `Get` (hit) | 15.6 ns | 15.8 ns | 18.0 ns | 29.9 ns | 45.4 ns |
| `Get` (miss) | 17.2 ns | 19.6 ns | 17.6 ns | 19.2 ns | 23.8 ns |
| `Set` (insert) | 78.8 ns (1 alloc) | 194 ns (1 alloc) | 239 ns (2 allocs) | 435 ns (2–3 allocs) | 623 ns (4 allocs) |
| `Set` (overwrite) | 62.7 ns (1 alloc) | 125 ns (1 alloc) | 175 ns (1 alloc) | 352 ns (2 allocs) | 567 ns (3 allocs) |
| `Delete` (hit) | 16.8 ns (0 allocs) | 131 ns (1 alloc) | 210 ns (1 alloc) | 443 ns (2 allocs) | 640 ns (3 allocs) |
| `NewBuilder` (full build) | 61.7 ns | 358 ns | 2.07 µs | 97.5 µs | 4.61 ms |

| Operation (`Map[string, *V]`, 36-byte keys) | 32 | 1,024 | 32,768 |
| :--- | ---: | ---: | ---: |
| `Get` (hit) | 24.6 ns | 36.0 ns | 57.4 ns |
| `Set` (insert) | 314 ns (2 allocs) | 494 ns (2–3 allocs) | 584 ns (4 allocs) |
| `Set` (overwrite) | 237 ns (1 alloc) | 417 ns (2 allocs) | 554 ns (3 allocs) |
| `Delete` (hit) | 251 ns (1 alloc) | 512 ns (2 allocs) | 616 ns (3 allocs) |
| Batch 16 updates (persistent `Set`) | — | 6.83 µs (42 allocs) | 9.07 µs (58 allocs) |
| Batch 16 updates (`Map.Builder`) | — | 5.60 µs (26 allocs) | 8.93 µs (41 allocs) |

## License

Apache License 2.0. See [LICENSE](LICENSE).
