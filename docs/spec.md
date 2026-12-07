# Immutable Map Specification

This package provides a generic immutable hash map for Go implemented as a
32-way Compressed Hash-Array Mapped Prefix-tree (CHAMP).

## Public Contract

- `Map[K comparable, V any]` stores at most one value for each key.
- The zero value of `Map[K, V]` is an empty map keyed by language equality, ready to use without calling `New`.
- `New[K, V]()` returns an empty map keyed by language equality: keys are the same map key exactly when `==` reports them equal.
- `NewWithHasher[K, V](hasher)` returns an empty map whose key identity is defined by `hasher`. Passing a nil `hasher` panics immediately.
- `Len` returns the number of reachable key/value pairs.
- `Get` returns the value for a key and whether the key exists.
- `Set` returns a map where the key is associated with the supplied value.
- `Delete` returns a map where the key is absent. Deleting a missing key returns an equivalent map without allocating.
- `Range` visits each key/value pair until the callback returns false or all entries have been visited.
- `Map.Builder()` returns a mutable `*Builder[K, V]` initialized with the map's entries and key identity, sharing internal structure copy-on-write.
- `NewBuilder[K, V]()` and `NewBuilderWithHasher[K, V](hasher)` return empty builders with the same key-identity semantics as `New` and `NewWithHasher` (panicking immediately if `hasher` is nil).

## Immutability

Every `Map` update operation is persistent. A map returned by `Set`, `Delete`, or `Builder.Map` may share internal structure with its source map, and no subsequent `Map` or `Builder` mutation may modify any previously published `Map`. A published `Map` is safe for concurrent readers as long as callers do not mutate data reachable through keys or values.

## Builder

`Builder[K, V]` constructs or updates a map in place before freezing it into an immutable `Map`:

- A builder created by `NewBuilder` or `NewBuilderWithHasher` starts empty and mutates newly created nodes in place.
- A builder created by `m.Builder()` starts with `m`'s contents and key identity, cloning shared nodes from `m` on first write along each mutated path and mutating builder-owned nodes in place across subsequent operations.
- `Builder.Len` returns the current number of reachable key/value pairs in the builder, and `Builder.Get` returns the current value for a key and whether it exists.
- `Builder.Set` and `Builder.Delete` mutate the builder (`Builder` is not safe for concurrent access without external synchronization).
- `Builder.Map` returns the built immutable `Map` in $O(1)$ time and invalidates the builder. Any method call on a `nil` `*Builder`, an uninitialized zero-value `Builder`, or an invalidated builder (including shallow copies made before `Map`) panics.

The map returned by `Builder.Map` obeys the same immutability, hashing, equality, collision, iteration, and structural canonicalization invariants as a map built via `Map.Set` and `Map.Delete`.

## Hashing And Equality

`Hasher[K]` defines custom key identity:

- `Equal(a, b)` is true exactly when `a` and `b` represent the same map key.
- If `Equal(a, b)` is true, `Hash(a)` and `Hash(b)` must be equal.
- While a key is stored in a map, `Hash(k)` must be stable across calls.
- `Hash` and `Equal` must be safe for concurrent calls if maps sharing the `Hasher` are accessed concurrently.

Violating this contract makes lookups, updates, and deletes undefined for the affected keys.

### Default Key Identity

Zero-value maps, `New`, and `NewBuilder` use language equality: `Equal` is `==`, and hashes come from a hash function seeded once per process. For any key `k` with `k == k`, the hash is stable for the lifetime of the process. Keys not equal to themselves (values containing `NaN`) hash unpredictably on each call and are never `==` to any key; as with Go's builtin `map`, such keys are insert-only and unreachable by `Get` or `Delete` once stored, while splits and collision expansions still terminate cleanly. Because process seeds vary across runs, iteration order over default-keyed maps may differ between processes.

Interface keys (`any`) holding non-comparable dynamic values panic when hashed or compared, matching Go's `==` and builtin `map` behavior.

## Collision Semantics

Distinct keys may produce identical 64-bit hashes. Collision nodes preserve all distinct colliding keys and disambiguate them via equality (`==` or `Hasher.Equal`).

## Iteration

Iteration order is deterministic for a fixed map, hash function, and mutation history, but is unsorted and is not part of the compatibility contract.

## Structural Canonicalization

Empty nodes never appear in a map (`Len() == 0` has a nil root). Deletes remove empty branches and collapse any non-root branch or collision node reduced to a single entry into its parent so trees retain no avoidable singleton path chains.
