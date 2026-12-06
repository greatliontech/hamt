package hamt

import (
	"maps"
	"testing"

	"pgregory.net/rapid"
)

// deepEdgeHasher concentrates keys into colliding, deep-prefix (shift == 60),
// and multi-level branch buckets so small key spaces exercise every CHAMP
// node state transition.
type deepEdgeHasher struct{}

func (deepEdgeHasher) Hash(k int) uint64 {
	switch k & 7 {
	case 0, 1:
		// Full 64-bit collision between k and k^1 when (k>>3) matches.
		return mix64(uint64(k >> 3))
	case 2, 3:
		// Diverge only in the top 4-bit fragment at shift == 60.
		base := mix64(uint64(k>>3)) & ((uint64(1) << 60) - 1)
		return base | (uint64(k&15) << 60)
	case 4, 5:
		// Diverge at shift == 25 (5 levels deep).
		base := mix64(uint64(k>>3)) & ((uint64(1) << 25) - 1)
		return base | (mix64(uint64(k)) &^ ((uint64(1) << 25) - 1))
	default:
		return mix64(uint64(k))
	}
}

func (deepEdgeHasher) Equal(a, b int) bool { return a == b }

func TestRapidStatefulSnapshotAndBuilderForest(t *testing.T) {
	t.Run("defaultHasher", func(t *testing.T) {
		rapid.Check(t, func(rt *rapid.T) {
			runForestProperty(rt, nil)
		})
	})
	t.Run("deepEdgeHasher", func(t *testing.T) {
		rapid.Check(t, func(rt *rapid.T) {
			runForestProperty(rt, deepEdgeHasher{})
		})
	})
	t.Run("constantCollisionHasher", func(t *testing.T) {
		rapid.Check(t, func(rt *rapid.T) {
			runForestProperty(rt, constantIntHasher{})
		})
	})
}

func runForestProperty(rt *rapid.T, hasher Hasher[int]) {
	type snapModel struct {
		m    Map[int, int]
		want map[int]int
	}
	type bldModel struct {
		b    *Builder[int, int]
		want map[int]int
	}

	var initMap Map[int, int]
	if hasher == nil {
		initMap = New[int, int]()
	} else {
		initMap = NewWithHasher[int, int](hasher)
	}

	snaps := []snapModel{{m: initMap, want: map[int]int{}}}
	var builders []bldModel

	steps := rapid.IntRange(1, 120).Draw(rt, "steps")
	keyMax := rapid.SampledFrom([]int{8, 48, 256}).Draw(rt, "keyMax")

	for step := 0; step < steps; step++ {
		op := rapid.IntRange(0, 8).Draw(rt, "op")
		key := rapid.IntRange(0, keyMax).Draw(rt, "key")
		val := rapid.IntRange(-1000, 1000).Draw(rt, "val")

		switch {
		case op <= 1:
			// Persistent Set on an arbitrary historical snapshot.
			idx := rapid.IntRange(0, len(snaps)-1).Draw(rt, "snapIdx")
			base := snaps[idx]
			nextWant := maps.Clone(base.want)
			nextWant[key] = val
			nextMap := base.m.Set(key, val)
			if err := checkMap(nextMap); err != nil {
				rt.Fatalf("Set checkMap: %v", err)
			}
			snaps = append(snaps, snapModel{m: nextMap, want: nextWant})

		case op == 2:
			// Persistent Delete on an arbitrary historical snapshot.
			idx := rapid.IntRange(0, len(snaps)-1).Draw(rt, "snapIdx")
			base := snaps[idx]
			nextWant := maps.Clone(base.want)
			delete(nextWant, key)
			nextMap := base.m.Delete(key)
			if err := checkMap(nextMap); err != nil {
				rt.Fatalf("Delete checkMap: %v", err)
			}
			snaps = append(snaps, snapModel{m: nextMap, want: nextWant})

		case op == 3:
			// Get & early-stopping Range on a snapshot.
			idx := rapid.IntRange(0, len(snaps)-1).Draw(rt, "snapIdx")
			s := snaps[idx]
			got, ok := s.m.Get(key)
			wantV, wantOK := s.want[key]
			if ok != wantOK || got != wantV {
				rt.Fatalf("Map.Get(%d) = (%d, %v), want (%d, %v)", key, got, ok, wantV, wantOK)
			}
			limit := rapid.IntRange(0, len(s.want)+1).Draw(rt, "rangeLimit")
			visited := 0
			s.m.Range(func(k, v int) bool {
				wv, wok := s.want[k]
				if !wok || wv != v {
					rt.Fatalf("Range yielded (%d, %d), want (%d, %v)", k, v, wv, wok)
				}
				visited++
				return visited < limit
			})
			wantVisited := min(limit, len(s.want))
			if limit == 0 && len(s.want) > 0 {
				wantVisited = 1
			}
			if visited != wantVisited {
				rt.Fatalf("Range visited %d entries, want %d", visited, wantVisited)
			}

		case op == 4:
			// Fork a Builder either from scratch or from an existing snapshot.
			if rapid.Bool().Draw(rt, "fromSnap") {
				idx := rapid.IntRange(0, len(snaps)-1).Draw(rt, "snapIdx")
				base := snaps[idx]
				builders = append(builders, bldModel{
					b:    base.m.Builder(),
					want: maps.Clone(base.want),
				})
			} else {
				var nb *Builder[int, int]
				if hasher == nil {
					nb = NewBuilder[int, int]()
				} else {
					nb = NewBuilderWithHasher[int, int](hasher)
				}
				builders = append(builders, bldModel{b: nb, want: map[int]int{}})
			}

		case op == 5 && len(builders) > 0:
			// Builder.Set.
			bIdx := rapid.IntRange(0, len(builders)-1).Draw(rt, "bldIdx")
			builders[bIdx].b.Set(key, val)
			builders[bIdx].want[key] = val

		case op == 6 && len(builders) > 0:
			// Builder.Delete.
			bIdx := rapid.IntRange(0, len(builders)-1).Draw(rt, "bldIdx")
			builders[bIdx].b.Delete(key)
			delete(builders[bIdx].want, key)

		case op == 7 && len(builders) > 0:
			// Builder.Get & Len.
			bIdx := rapid.IntRange(0, len(builders)-1).Draw(rt, "bldIdx")
			bm := builders[bIdx]
			if bm.b.Len() != len(bm.want) {
				rt.Fatalf("Builder.Len() = %d, want %d", bm.b.Len(), len(bm.want))
			}
			got, ok := bm.b.Get(key)
			wantV, wantOK := bm.want[key]
			if ok != wantOK || got != wantV {
				rt.Fatalf("Builder.Get(%d) = (%d, %v), want (%d, %v)", key, got, ok, wantV, wantOK)
			}

		case op == 8 && len(builders) > 0:
			// Freeze Builder.Map() into snapshot pool.
			bIdx := rapid.IntRange(0, len(builders)-1).Draw(rt, "bldIdx")
			bm := builders[bIdx]
			frozen := bm.b.Map()
			if err := checkMap(frozen); err != nil {
				rt.Fatalf("Builder.Map checkMap: %v", err)
			}
			snaps = append(snaps, snapModel{m: frozen, want: bm.want})
			builders = append(builders[:bIdx], builders[bIdx+1:]...)
		}
	}

	// Freeze any remaining builders and verify EVERY historical snapshot is
	// completely intact and structurally canonical.
	for _, bm := range builders {
		frozen := bm.b.Map()
		snaps = append(snaps, snapModel{m: frozen, want: bm.want})
	}
	for i, s := range snaps {
		if !mapsEqual(s.m, s.want) {
			rt.Fatalf("snapshot %d mutated or diverged from model", i)
		}
		if err := checkMap(s.m); err != nil {
			rt.Fatalf("snapshot %d invalid structure: %v", i, err)
		}
	}
}

// TestRapidCanonicalShapeIndependence proves that for any collision-free
// hasher, two maps containing the exact same key/value set produce identical
// CHAMP node bitmaps and entries regardless of insertion/deletion order or
// whether built via Map.Set/Delete, NewBuilder, or Map.Builder.
func TestRapidCanonicalShapeIndependence(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		target := rapid.MapOf(rapid.IntRange(0, 200), rapid.IntRange(-500, 500)).Draw(rt, "target")
		noise := rapid.SliceOf(rapid.IntRange(201, 400)).Draw(rt, "noise")

		keys := make([]int, 0, len(target))
		for k := range target {
			keys = append(keys, k)
		}
		perm := rapid.Permutation(keys).Draw(rt, "perm")

		// Path A: persistent Set in natural order, plus noise inserted then deleted.
		mA := NewWithHasher[int, int](testIntHasher{})
		for _, nk := range noise {
			mA = mA.Set(nk, -1)
		}
		for _, k := range keys {
			mA = mA.Set(k, target[k])
		}
		for _, nk := range noise {
			mA = mA.Delete(nk)
		}

		// Path B: NewBuilder in permuted order, forked via Builder() to delete noise.
		bB := NewBuilderWithHasher[int, int](testIntHasher{})
		for _, nk := range noise {
			bB.Set(nk, -2)
		}
		for _, k := range perm {
			bB.Set(k, target[k])
		}
		mMid := bB.Map()
		bFork := mMid.Builder()
		for _, nk := range noise {
			bFork.Delete(nk)
		}
		mB := bFork.Map()

		if err := checkMap(mA); err != nil {
			rt.Fatalf("mA checkMap: %v", err)
		}
		if err := checkMap(mB); err != nil {
			rt.Fatalf("mB checkMap: %v", err)
		}
		if !nodesCanonicalEqual(mA.root, mB.root) {
			rt.Fatalf("CHAMP trees for identical key/value sets are not structurally identical")
		}
	})
}

func nodesCanonicalEqual[K comparable, V comparable](a, b *node[K, V]) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	if a.dataMap != b.dataMap || a.nodeMap != b.nodeMap {
		return false
	}
	if len(a.entries) != len(b.entries) || len(a.children) != len(b.children) {
		return false
	}
	for i := range a.entries {
		if a.entries[i] != b.entries[i] {
			return false
		}
	}
	for i := range a.children {
		if !nodesCanonicalEqual(a.children[i], b.children[i]) {
			return false
		}
	}
	return true
}
