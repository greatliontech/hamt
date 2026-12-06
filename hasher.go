package hamt

import "hash/maphash"

// Hasher hashes keys and checks them for equality.
type Hasher[K comparable] interface {
	Hash(K) uint64
	Equal(K, K) bool
}

// defaultSeed is initialized once per process so every default-keyed map hashes
// self-equal keys identically for the process lifetime. Keys containing NaN
// hash unpredictably on each call, matching Go's builtin map insert-only
// behavior for NaN keys.
var defaultSeed = maphash.MakeSeed()

// hashKey computes a key's hash on cold split/validation paths. Hot public
// entrypoints (Map.Get/Set/Delete, Builder.Get/Set/Delete) branch on
// hasher == nil directly because maphash.Comparable's inline cost (~75) pushes
// a combined wrapper above Go's inlining budget (80).
func hashKey[K comparable](key K, h Hasher[K]) uint64 {
	if h == nil {
		return maphash.Comparable(defaultSeed, key)
	}
	return h.Hash(key)
}

func equalKeys[K comparable](a, b K, h Hasher[K]) bool {
	if h == nil {
		return a == b
	}
	return h.Equal(a, b)
}
