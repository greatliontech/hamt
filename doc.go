// Package hamt provides a generic persistent hash map implemented as a 32-way
// Compressed Hash-Array Mapped Prefix-tree (CHAMP).
//
// Maps are immutable: Set and Delete return new maps while leaving prior maps
// intact as lock-free snapshots that share unmodified subtrees. The zero value
// of Map is an empty map keyed by language equality (==), equivalent to New.
// Use NewWithHasher to supply a custom Hasher (for example, case-insensitive
// string keys or seedless deterministic hashes).
//
// For bulk construction or multi-operation batches on an existing map, use
// NewBuilder, NewBuilderWithHasher, or Map.Builder. A Builder mutates owned
// nodes in place (cloning shared Map nodes copy-on-write on first touch) until
// Builder.Map freezes and returns the resulting immutable Map in O(1).
package hamt
