package hamt

import (
	"fmt"
	"math"
	"math/bits"
	"sync"
	"testing"
)

func TestZeroValueMapIsUsable(t *testing.T) {
	var m Map[string, int]
	if m.Len() != 0 {
		t.Fatalf("zero-value Len() = %d, want 0", m.Len())
	}
	if _, ok := m.Get("a"); ok {
		t.Fatal("zero-value Get returned true")
	}
	if d := m.Delete("a"); d.Len() != 0 {
		t.Fatal("zero-value Delete mutated empty map")
	}
	m.Range(func(string, int) bool {
		t.Fatal("zero-value Range visited entry")
		return true
	})

	m1 := m.Set("jane", 100)
	assertLen(t, m, 0)
	assertLen(t, m1, 1)
	assertGet(t, m1, "jane", 100)
	validateMap(t, m1)

	b := m.Builder()
	b.Set("susy", 200)
	m2 := b.Map()
	assertLen(t, m, 0)
	assertGet(t, m2, "susy", 200)
	validateMap(t, m2)
}

func TestNewWithNilHasherPanicsImmediately(t *testing.T) {
	assertPanics(t, func() {
		_ = NewWithHasher[int, int](nil)
	})
}

func TestMapSetGetLen(t *testing.T) {
	m := NewWithHasher[int, string](testIntHasher{})

	if m.Len() != 0 {
		t.Fatalf("empty len = %d, want 0", m.Len())
	}
	if _, ok := m.Get(1); ok {
		t.Fatal("empty map returned key")
	}

	m = m.Set(1, "one")
	m = m.Set(2, "two")

	assertLen(t, m, 2)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	assertMissing(t, m, 3)
	validateMap(t, m)
}

func TestMapOverwriteDoesNotGrow(t *testing.T) {
	m := NewWithHasher[int, string](testIntHasher{}).Set(1, "one")
	n := m.Set(1, "uno")

	assertLen(t, n, 1)
	assertGet(t, n, 1, "uno")
	assertGet(t, m, 1, "one")
	validateMap(t, n)
}

func TestMapSetInsertDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[uint64, string](identityUint64Hasher{})
	m = m.Set(1, "one")

	n := m.Set(2, "two")

	assertLen(t, m, 1)
	assertGet(t, m, 1, "one")
	assertMissing(t, m, 2)
	assertLen(t, n, 2)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 2, "two")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapSetEntryToBranchDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[uint64, string](identityUint64Hasher{})
	m = m.Set(0, "zero")

	n := m.Set(32, "thirty-two")

	assertLen(t, m, 1)
	assertGet(t, m, 0, "zero")
	assertMissing(t, m, 32)
	assertLen(t, n, 2)
	assertGet(t, n, 0, "zero")
	assertGet(t, n, 32, "thirty-two")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapHighBitShift60DivergenceAndMultiLevelCollapse(t *testing.T) {
	// Keys 0 and 1<<63 agree on all 12 low 5-bit fragments (bits 0..59) and
	// diverge only in the top 4-bit fragment at shift == 60.
	m := NewWithHasher[uint64, string](identityUint64Hasher{})
	k0 := uint64(0)
	k1 := uint64(1) << 63

	m = m.Set(k0, "low")
	m = m.Set(k1, "high")
	assertLen(t, m, 2)
	assertGet(t, m, k0, "low")
	assertGet(t, m, k1, "high")
	validateMap(t, m)

	// Deleting k1 must collapse the entire 12-level singleton chain back to a
	// single direct entry at root.
	collapsed := m.Delete(k1)
	assertLen(t, collapsed, 1)
	assertGet(t, collapsed, k0, "low")
	assertMissing(t, collapsed, k1)
	if _, ok := collapsed.root.singleton(); !ok {
		t.Fatal("multi-level delete did not collapse to singleton root")
	}
	validateMap(t, collapsed)
	validateMap(t, m)
}

func TestMapAllBranchAritiesAndOversizedEntries(t *testing.T) {
	// Exercise every entry slab size 1..32 at root and every child slab size
	// 1..32 at root, plus oversized (> 64 B) value structs.
	m := NewWithHasher[uint64, int](identityUint64Hasher{})
	for slot := uint64(0); slot < 32; slot++ {
		m = m.Set(slot, int(slot))
		assertLen(t, m, int(slot+1))
		validateMap(t, m)
	}
	// Trigger splits across all 32 root slots so children grows 1..32 while
	// entries shrinks 31..0.
	for slot := uint64(0); slot < 32; slot++ {
		m = m.Set(slot|(1<<5), int(slot+100))
		validateMap(t, m)
	}
	// Update through a full 32-child root (len(root.children) == 32).
	m = m.Set(2|(2<<5), 999)
	assertGet(t, m, 2|(2<<5), 999)
	validateMap(t, m)
	m = m.Delete(2 | (2 << 5))
	validateMap(t, m)
	// Collapse all 32 children back to entries 1..32.
	for slot := uint64(0); slot < 32; slot++ {
		m = m.Delete(slot | (1 << 5))
		validateMap(t, m)
	}
	for slot := uint64(0); slot < 32; slot++ {
		m = m.Delete(slot)
		validateMap(t, m)
	}
	assertLen(t, m, 0)

	// Oversized value (> 64 B) exercises non-coallocated fallback.
	type bigValue [128]byte
	bm := NewWithHasher[uint64, bigValue](identityUint64Hasher{})
	for i := uint64(0); i < 10; i++ {
		var v bigValue
		v[0] = byte(i)
		bm = bm.Set(i, v)
		validateMap(t, bm)
	}
	for i := uint64(0); i < 10; i++ {
		got, ok := bm.Get(i)
		if !ok || got[0] != byte(i) {
			t.Fatalf("bigValue Get(%d) = %v, %v", i, got[0], ok)
		}
	}
}

func TestMapDelete(t *testing.T) {
	m := NewWithHasher[int, string](testIntHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")
	m = m.Set(3, "three")

	n := m.Delete(2)

	assertLen(t, n, 2)
	assertGet(t, n, 1, "one")
	assertMissing(t, n, 2)
	assertGet(t, n, 3, "three")
	assertGet(t, m, 2, "two")
	validateMap(t, n)
}

func TestMapDeleteMissingReturnsEquivalentMap(t *testing.T) {
	m := NewWithHasher[int, string](testIntHasher{}).Set(1, "one")
	n := m.Delete(2)

	assertLen(t, n, 1)
	assertGet(t, n, 1, "one")
	validateMap(t, n)
}

func TestMapDeleteMissingSameFragmentReturnsEquivalentMap(t *testing.T) {
	m := NewWithHasher[uint64, string](identityUint64Hasher{}).Set(0, "zero")
	n := m.Delete(32)

	assertLen(t, n, 1)
	assertGet(t, n, 0, "zero")
	validateMap(t, n)
}

func TestMapSnapshotsAreImmutable(t *testing.T) {
	m0 := NewWithHasher[int, string](testIntHasher{})
	m1 := m0.Set(1, "one")
	m2 := m1.Set(1, "uno")
	m3 := m2.Delete(1)

	assertMissing(t, m0, 1)
	assertGet(t, m1, 1, "one")
	assertGet(t, m2, 1, "uno")
	assertMissing(t, m3, 1)

	validateMap(t, m1)
	validateMap(t, m2)
	validateMap(t, m3)
}

func TestMapDeleteFromBranchDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[uint64, string](identityUint64Hasher{})
	m = m.Set(0, "zero")
	m = m.Set(32, "thirty-two")
	m = m.Set(64, "sixty-four")

	n := m.Delete(64)

	assertGet(t, m, 0, "zero")
	assertGet(t, m, 32, "thirty-two")
	assertGet(t, m, 64, "sixty-four")
	assertGet(t, n, 0, "zero")
	assertGet(t, n, 32, "thirty-two")
	assertMissing(t, n, 64)
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapSetInBranchDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[uint64, string](identityUint64Hasher{})
	m = m.Set(0, "zero")
	m = m.Set(32, "thirty-two")
	m = m.Set(64, "sixty-four")

	n := m.Set(64, "updated")

	assertGet(t, m, 0, "zero")
	assertGet(t, m, 32, "thirty-two")
	assertGet(t, m, 64, "sixty-four")
	assertGet(t, n, 0, "zero")
	assertGet(t, n, 32, "thirty-two")
	assertGet(t, n, 64, "updated")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapForcedHashCollisions(t *testing.T) {
	// Use 40 colliding keys (> 32) so collision slices exceed max branch arity.
	m := NewWithHasher[int, string](constantIntHasher{})
	for i := 0; i < 40; i++ {
		m = m.Set(i, fmt.Sprintf("value-%d", i))
	}

	assertLen(t, m, 40)
	for i := 0; i < 40; i++ {
		assertGet(t, m, i, fmt.Sprintf("value-%d", i))
	}

	m = m.Set(7, "updated")
	m = m.Delete(3)

	assertLen(t, m, 39)
	assertGet(t, m, 7, "updated")
	assertMissing(t, m, 3)
	validateMap(t, m)
}

func TestMapCollisionGetHashMismatch(t *testing.T) {
	m := NewWithHasher[int, string](splitCollisionHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")

	assertMissing(t, m, 3)
	validateMap(t, m)
}

func TestMapCollisionDeleteMissingReturnsEquivalentMap(t *testing.T) {
	m := NewWithHasher[int, string](constantIntHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")
	n := m.Delete(3)

	assertLen(t, n, 2)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 2, "two")
	validateMap(t, n)
}

func TestMapCollisionDeleteHashMismatchReturnsEquivalentMap(t *testing.T) {
	m := NewWithHasher[int, string](splitCollisionHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")
	n := m.Delete(3)

	assertLen(t, n, 2)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 2, "two")
	validateMap(t, n)
}

func TestMapCollisionInsertDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[int, string](constantIntHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")

	n := m.Set(3, "three")

	assertLen(t, m, 2)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	assertMissing(t, m, 3)
	assertLen(t, n, 3)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 2, "two")
	assertGet(t, n, 3, "three")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapCollisionInsertFromBuilderDoesNotAliasSiblings(t *testing.T) {
	b := NewBuilderWithHasher[int, string](constantIntHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Set(3, "three")
	m := b.Map()

	n := m.Set(4, "four")
	p := m.Set(5, "five")

	assertLen(t, m, 3)
	assertMissing(t, m, 4)
	assertMissing(t, m, 5)
	assertLen(t, n, 4)
	assertGet(t, n, 4, "four")
	assertMissing(t, n, 5)
	assertLen(t, p, 4)
	assertMissing(t, p, 4)
	assertGet(t, p, 5, "five")
	validateMap(t, m)
	validateMap(t, n)
	validateMap(t, p)
}

func TestMapCollisionOverwriteDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[int, string](constantIntHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")
	m = m.Set(3, "three")

	n := m.Set(2, "updated")

	assertLen(t, m, 3)
	assertGet(t, m, 2, "two")
	assertLen(t, n, 3)
	assertGet(t, n, 2, "updated")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapCollisionDeleteDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[int, string](constantIntHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")
	m = m.Set(3, "three")

	n := m.Delete(2)

	assertLen(t, m, 3)
	assertGet(t, m, 2, "two")
	assertLen(t, n, 2)
	assertMissing(t, n, 2)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 3, "three")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapCollisionExpansionPreservesExistingHashes(t *testing.T) {
	m := NewWithHasher[int, string](splitCollisionHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")
	m = m.Set(3, "three")

	assertLen(t, m, 3)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	assertGet(t, m, 3, "three")
	validateMap(t, m)
}

func TestMapCollisionExpansionDoesNotMutateSnapshot(t *testing.T) {
	m := NewWithHasher[int, string](splitCollisionHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")

	n := m.Set(3, "three")

	assertLen(t, m, 2)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	assertMissing(t, m, 3)
	assertLen(t, n, 3)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 2, "two")
	assertGet(t, n, 3, "three")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapCollisionExpansionDeepDivergence(t *testing.T) {
	m := NewWithHasher[int, string](splitCollisionHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")

	n := m.Set(4, "four")

	assertLen(t, m, 2)
	assertMissing(t, m, 4)
	assertLen(t, n, 3)
	assertGet(t, n, 1, "one")
	assertGet(t, n, 2, "two")
	assertGet(t, n, 4, "four")
	validateMap(t, m)
	validateMap(t, n)
}

func TestMapDeleteCanonicalizesSingletonCollision(t *testing.T) {
	m := NewWithHasher[int, string](constantIntHasher{})
	m = m.Set(1, "one")
	m = m.Set(2, "two")

	m = m.Delete(2)

	assertLen(t, m, 1)
	assertGet(t, m, 1, "one")
	if m.root == nil || m.root.isCollision() {
		t.Fatal("delete should collapse a two-entry collision node to a direct entry")
	}
	if _, ok := m.root.singleton(); !ok {
		t.Fatal("delete should leave a singleton root")
	}
	validateMap(t, m)
}

// corruptSingletonCollisionRoot builds a tree whose collision child holds a
// single entry — an unreachable state in valid trees, used to verify defensive
// empty-child panics.
func corruptSingletonCollisionRoot() *node[int, string] {
	corrupt := &node[int, string]{
		entries: []entry[int, string]{{key: 1, value: "one"}},
	}
	return &node[int, string]{nodeMap: bitpos(fragment(1, 0)), children: []*node[int, string]{corrupt}}
}

func TestDeleteUndersizedCollisionChildPanics(t *testing.T) {
	root := corruptSingletonCollisionRoot()
	assertPanics(t, func() { _, _, _ = root.delete(1, 1, 0, constantIntHasher{}) })
}

func TestMapRange(t *testing.T) {
	m := NewWithHasher[int, string](testIntHasher{})
	want := map[int]string{}
	for i := 0; i < 64; i++ {
		m = m.Set(i, fmt.Sprintf("value-%d", i))
		want[i] = fmt.Sprintf("value-%d", i)
	}

	got := map[int]string{}
	m.Range(func(k int, v string) bool {
		got[k] = v
		return true
	})

	if len(got) != len(want) {
		t.Fatalf("range count = %d, want %d", len(got), len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("range[%d] = %q, want %q", k, got[k], v)
		}
	}
}

func TestMapRangeStops(t *testing.T) {
	m := NewWithHasher[int, int](testIntHasher{})
	for i := 0; i < 10; i++ {
		m = m.Set(i, i)
	}

	count := 0
	m.Range(func(int, int) bool {
		count++
		return false
	})
	if count != 1 {
		t.Fatalf("range count = %d, want 1", count)
	}
}

func TestMapRangeForcedHashCollisions(t *testing.T) {
	m := NewWithHasher[int, string](constantIntHasher{})
	want := map[int]string{}
	for i := 0; i < 8; i++ {
		value := fmt.Sprintf("value-%d", i)
		m = m.Set(i, value)
		want[i] = value
	}

	got := map[int]string{}
	visits := 0
	m.Range(func(k int, v string) bool {
		visits++
		if _, ok := got[k]; ok {
			t.Fatalf("Range visited key %d more than once", k)
		}
		got[k] = v
		return true
	})

	if visits != len(want) {
		t.Fatalf("range visits = %d, want %d", visits, len(want))
	}
	if len(got) != len(want) {
		t.Fatalf("range count = %d, want %d", len(got), len(want))
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("range[%d] = %q, want %q", k, got[k], v)
		}
	}
	validateMap(t, m)
}

func TestMapRangeStopsInCollision(t *testing.T) {
	m := NewWithHasher[int, int](constantIntHasher{})
	for i := 0; i < 4; i++ {
		m = m.Set(i, i)
	}

	count := 0
	m.Range(func(int, int) bool {
		count++
		return false
	})
	if count != 1 {
		t.Fatalf("range count = %d, want 1", count)
	}
	validateMap(t, m)
}

func TestMapConcurrentReaders(t *testing.T) {
	m := NewWithHasher[int, int](collisionProneHasher{})
	for i := 0; i < 200; i++ {
		m = m.Set(i, i)
	}

	start := make(chan struct{})
	var wg sync.WaitGroup
	// Concurrent readers over shared snapshot m.
	for g := 0; g < 6; g++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < 200; i++ {
				if v, ok := m.Get(i); !ok || v != i {
					t.Errorf("Get(%d) = %d, %v; want %d, true", i, v, ok, i)
					return
				}
			}
			count := 0
			m.Range(func(int, int) bool {
				count++
				return true
			})
			if count != 200 {
				t.Errorf("range count = %d, want 200", count)
			}
		}()
	}
	// Concurrent persistent writers and Builder forks off shared snapshot m.
	for g := 0; g < 4; g++ {
		wg.Add(1)
		go func(id int) {
			defer wg.Done()
			<-start
			derived := m.Set(id*10, -1).Delete(id*10+1).Set(500+id, id)
			if derived.Len() != 200 {
				t.Errorf("derived Len = %d, want 200", derived.Len())
				return
			}
			b := m.Builder()
			for i := id; i < 200; i += 4 {
				b.Set(i, i+1000)
			}
			b.Delete(id)
			b.Set(1000+id, id)
			bm := b.Map()
			if err := checkMap(bm); err != nil {
				t.Errorf("forked builder checkMap: %v", err)
			}
		}(g)
	}
	close(start)
	wg.Wait()
	validateMap(t, m)
}

func TestMapDeleteMissingZeroAllocs(t *testing.T) {
	var empty Map[int, int]
	mSlot := NewWithHasher[uint64, int](identityUint64Hasher{}).Set(0, 1).Set(32, 2).Set(1, 3)
	mColl := NewWithHasher[int, int](splitCollisionHasher{}).Set(1, 10).Set(2, 20)
	mConstColl := NewWithHasher[int, int](constantIntHasher{}).Set(1, 10).Set(2, 20)

	cases := []struct {
		name string
		fn   func()
	}{
		{"empty", func() { _ = empty.Delete(1) }},
		{"vacantRootSlot", func() { _ = mSlot.Delete(2) }},
		{"inlineKeyMismatch", func() { _ = mSlot.Delete(1 | (1 << 5)) }},
		{"deepBranchMiss", func() { _ = mSlot.Delete(64) }},
		{"collisionHashMismatch", func() { _ = mColl.Delete(3) }},
		{"collisionSameHashMissing", func() { _ = mConstColl.Delete(3) }},
	}

	for _, tc := range cases {
		if allocs := testing.AllocsPerRun(100, tc.fn); allocs != 0 {
			t.Fatalf("%s: Delete(missing) allocated %.1f objects, want 0", tc.name, allocs)
		}
	}
}

func TestMapIterationDeterministicForSameHistory(t *testing.T) {
	buildMap := func() Map[int, int] {
		m := NewWithHasher[int, int](collisionProneHasher{})
		m = m.Set(0, 0)
		m = m.Set(7, 7)
		for i := 0; i < 60; i++ {
			m = m.Set(i, i)
		}
		for i := 0; i < 60; i += 3 {
			m = m.Delete(i)
		}
		return m
	}
	buildBuilder := func() Map[int, int] {
		b := NewBuilderWithHasher[int, int](collisionProneHasher{})
		b.Set(0, 0)
		b.Set(7, 7)
		for i := 0; i < 60; i++ {
			b.Set(i, i)
		}
		for i := 0; i < 60; i += 3 {
			b.Delete(i)
		}
		return b.Map()
	}

	assertSameOrder(t, rangeKeys(buildMap()), rangeKeys(buildMap()))
	assertSameOrder(t, rangeKeys(buildBuilder()), rangeKeys(buildBuilder()))
}

func rangeKeys[K comparable, V any](m Map[K, V]) []K {
	var keys []K
	m.Range(func(k K, _ V) bool {
		keys = append(keys, k)
		return true
	})
	return keys
}

func assertSameOrder[K comparable](t *testing.T, a, b []K) {
	t.Helper()
	if len(a) != len(b) {
		t.Fatalf("iteration lengths differ: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i] != b[i] {
			t.Fatalf("iteration order differs at %d: %v vs %v", i, a[i], b[i])
		}
	}
}

func TestNewUsesLanguageEquality(t *testing.T) {
	type point struct{ x, y int }
	m := New[point, string]()
	m = m.Set(point{1, 2}, "a")
	m = m.Set(point{1, 2}, "b")
	m = m.Set(point{2, 1}, "c")

	assertLen(t, m, 2)
	assertGet(t, m, point{1, 2}, "b")
	assertGet(t, m, point{2, 1}, "c")
	n := m.Delete(point{1, 2})
	assertLen(t, n, 1)
	assertMissing(t, n, point{1, 2})
	validateMap(t, m)
	validateMap(t, n)

	md := New[int, int]()
	for i := 0; i < 24; i++ {
		md = md.Set(i, i)
	}
	for i := 1000; i < 1256; i++ {
		assertMissing(t, md, i)
	}
}

func TestDefaultKeyCollisionPath(t *testing.T) {
	// Exercise default-hasher (m.hasher == nil) collision lookup directly on a
	// synthetic collision root so getDefault's collision branch is verified
	// deterministically without needing a 2^-64 maphash collision.
	root := newPairNode(0, entry[string, int]{key: "a", value: 1}, entry[string, int]{key: "b", value: 2})
	m := Map[string, int]{root: root, size: 2}
	assertGet(t, m, "a", 1)
	assertGet(t, m, "b", 2)
	assertMissing(t, m, "c")

	b := m.Builder()
	assertBuilderGet(t, b, "a", 1)
	assertBuilderGet(t, b, "b", 2)
	assertBuilderMissing(t, b, "c")
}

func TestNewNaNKeysAreInsertOnly(t *testing.T) {
	nan := math.NaN()
	m := New[float64, string]()
	m = m.Set(nan, "a")
	m = m.Set(nan, "b")

	assertLen(t, m, 2)
	assertMissing(t, m, nan)
	n := m.Delete(nan)
	assertLen(t, n, 2)
	assertRangeVisits(t, m, 2)
}

// unstableIntHasher deterministically reproduces the default hasher's NaN
// anomaly: keys 0 and -2 are never equal to anything, themselves included, and
// hash differently across calls — both in low bits below shift and in upper
// fragments >= shift (when a collision leaf already contains a self-equal key).
type unstableIntHasher struct{ calls uint64 }

func (h *unstableIntHasher) Hash(v int) uint64 {
	switch v {
	case 0, -2:
		h.calls++
		switch h.calls {
		case 1:
			return 0
		case 2:
			return 1 // differs only below shift == 5 -> spliced to 0, forming collision leaf
		default:
			return (h.calls - 2) << 5 // differs at fragment >= 5 on subsequent calls!
		}
	case -1:
		return 0
	default:
		return uint64(v) << 15
	}
}

func (h *unstableIntHasher) Equal(a, b int) bool {
	if a == 0 || b == 0 || a == -2 || b == -2 {
		return false
	}
	return a == b
}

// shift60UnstableHasher places key 2 (1<<60) and irreflexive unstable key 0
// (0 on first call) into a two-entry branch at shift == 60, so inserting key 1
// (hash 0) splits key 0's inline slot at shift == 60 and invokes rehashForSplit
// at shift == 65.
type shift60UnstableHasher struct{ calls uint64 }

func (h *shift60UnstableHasher) Hash(v int) uint64 {
	if v == 2 {
		return uint64(1) << 60
	}
	if v == 0 {
		h.calls++
		if h.calls == 1 {
			return 0
		}
		return 0xdeadbeefcafebabe
	}
	return 0
}

func (h *shift60UnstableHasher) Equal(a, b int) bool { return a != 0 && b != 0 && a == b }

func TestMapSetSplitOfUnstableHashKeyTerminates(t *testing.T) {
	// Failure mode A & B: collision leaf [{0 (unstable)}, {-1 (stable)}] must
	// neither orphan -1 when diverging key 1 arrives nor duplicate -1 when -1 is
	// overwritten, even though key 0 rehashes to a different fragment >= shift.
	m := NewWithHasher[int, string](&unstableIntHasher{})
	m = m.Set(0, "unstable")
	m = m.Set(-1, "colliding-initially")
	mOver := m.Set(-1, "updated")
	assertLen(t, mOver, 2)
	assertGet(t, mOver, -1, "updated")
	assertRangeVisits(t, mOver, 2)

	mDiv := m.Set(1, "diverging")
	assertLen(t, mDiv, 3)
	assertGet(t, mDiv, -1, "colliding-initially")
	assertGet(t, mDiv, 1, "diverging")
	assertRangeVisits(t, mDiv, 3)

	// All-irreflexive collision leaf fallback (both 0 and -2 are irreflexive).
	irrH := &unstableIntHasher{}
	mAllIrr := NewWithHasher[int, string](irrH).Set(0, "u1")
	irrH.calls = 0
	mAllIrr = mAllIrr.Set(-2, "u2") // collision leaf [{0, "u1"}, {-2, "u2"}] at shift 5
	mAllIrr = mAllIrr.Set(1, "diverging")
	assertLen(t, mAllIrr, 3)
	assertGet(t, mAllIrr, 1, "diverging")
	assertRangeVisits(t, mAllIrr, 3)

	// Unstable split at shift == 60 (rehashForSplit at shift == 65).
	s60 := NewWithHasher[int, string](&shift60UnstableHasher{})
	s60 = s60.Set(2, "high").Set(0, "unstable").Set(1, "stable")
	assertLen(t, s60, 3)
	assertGet(t, s60, 1, "stable")
	assertGet(t, s60, 2, "high")
	validateMap(t, s60)
}

func TestBuilderSetSplitOfUnstableHashKeyTerminates(t *testing.T) {
	b := NewBuilderWithHasher[int, string](&unstableIntHasher{})
	b.Set(0, "unstable")
	b.Set(-1, "colliding-initially")
	b.Set(-1, "updated")
	b.Set(1, "diverging")
	m := b.Map()

	assertLen(t, m, 3)
	assertGet(t, m, -1, "updated")
	assertGet(t, m, 1, "diverging")
	assertRangeVisits(t, m, 3)

	b60 := NewBuilderWithHasher[int, string](&shift60UnstableHasher{})
	b60.Set(2, "high")
	b60.Set(0, "unstable")
	b60.Set(1, "stable")
	m60 := b60.Map()
	assertLen(t, m60, 3)
	assertGet(t, m60, 1, "stable")
	assertGet(t, m60, 2, "high")
	validateMap(t, m60)
}

func TestNewNonComparableDynamicKeyPanics(t *testing.T) {
	m := New[any, int]()
	assertPanics(t, func() { m.Set([]int{1}, 1) })
}

func assertRangeVisits[K comparable, V any](t *testing.T, m Map[K, V], want int) {
	t.Helper()
	visits := 0
	m.Range(func(K, V) bool {
		visits++
		return true
	})
	if visits != want {
		t.Fatalf("range visits = %d, want %d", visits, want)
	}
}

func assertLen[K comparable, V any](t *testing.T, m Map[K, V], want int) {
	t.Helper()
	if m.Len() != want {
		t.Fatalf("Len() = %d, want %d", m.Len(), want)
	}
}

func assertGet[K comparable, V comparable](t *testing.T, m Map[K, V], key K, want V) {
	t.Helper()
	got, ok := m.Get(key)
	if !ok || got != want {
		t.Fatalf("Get(%v) = %v, %v; want %v, true", key, got, ok, want)
	}
}

func assertMissing[K comparable, V any](t *testing.T, m Map[K, V], key K) {
	t.Helper()
	if got, ok := m.Get(key); ok {
		t.Fatalf("Get(%v) = %v, true; want missing", key, got)
	}
}

func assertPanics(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if recover() == nil {
			t.Fatal("expected panic")
		}
	}()
	fn()
}

func validateMap[K comparable, V comparable](t *testing.T, m Map[K, V]) {
	t.Helper()
	if err := checkMap(m); err != nil {
		t.Fatal(err)
	}
}

func mapsEqual[K comparable, V comparable](m Map[K, V], want map[K]V) bool {
	if m.Len() != len(want) {
		return false
	}
	seen := make(map[K]V, len(want))
	dup := false
	m.Range(func(k K, v V) bool {
		if _, exists := seen[k]; exists {
			dup = true
			return false
		}
		seen[k] = v
		return true
	})
	if dup || len(seen) != len(want) {
		return false
	}
	for k, wantValue := range want {
		got, ok := seen[k]
		if !ok || got != wantValue {
			return false
		}
	}
	return true
}

func checkMap[K comparable, V comparable](m Map[K, V]) error {
	if m.root == nil {
		if m.Len() != 0 {
			return fmt.Errorf("nil root len = %d", m.Len())
		}
		return nil
	}
	count, err := checkNode(m, m.root, 0, 0)
	if err != nil {
		return err
	}
	if count != m.Len() {
		return fmt.Errorf("reachable count = %d, len = %d", count, m.Len())
	}
	return nil
}

// checkNode validates the CHAMP subtree invariants rooted at n and verifies
// every reachable self-equal entry is retrievable from m.Get.
func checkNode[K comparable, V comparable](m Map[K, V], n *node[K, V], shift uint, prefix uint64) (int, error) {
	h := m.hasher
	if n == nil {
		return 0, fmt.Errorf("nil child")
	}
	prefixMask := uint64(1)<<shift - 1
	if n.isCollision() {
		if n.children != nil {
			return 0, fmt.Errorf("collision node carries non-nil children slice")
		}
		if len(n.entries) < 2 {
			return 0, fmt.Errorf("collision len = %d, want >= 2", len(n.entries))
		}
		cHash := hashKey(collisionRepresentative(n.entries, h).key, h)
		if cHash&prefixMask != prefix {
			return 0, fmt.Errorf("collision node stored under wrong path")
		}
		for i, e := range n.entries {
			if equalKeys(e.key, e.key, h) {
				if hashKey(e.key, h) != cHash {
					return 0, fmt.Errorf("collision entry %d hash mismatch", i)
				}
				if got, ok := m.Get(e.key); !ok || got != e.value {
					return 0, fmt.Errorf("collision entry %d unreachable from Map.Get", i)
				}
			}
			for j := 0; j < i; j++ {
				if equalKeys(n.entries[j].key, e.key, h) {
					return 0, fmt.Errorf("duplicate collision key")
				}
			}
		}
		return len(n.entries), nil
	}

	if n.dataMap&n.nodeMap != 0 {
		return 0, fmt.Errorf("data and node bitmaps overlap")
	}
	if bits.OnesCount32(n.dataMap) != len(n.entries) {
		return 0, fmt.Errorf("data bitmap count = %d, entries = %d", bits.OnesCount32(n.dataMap), len(n.entries))
	}
	if n.dataMap == 0 && n.entries != nil {
		return 0, fmt.Errorf("dataMap == 0 carries non-nil entries slice")
	}
	if bits.OnesCount32(n.nodeMap) != len(n.children) {
		return 0, fmt.Errorf("node bitmap count = %d, children = %d", bits.OnesCount32(n.nodeMap), len(n.children))
	}
	if n.nodeMap == 0 && n.children != nil {
		return 0, fmt.Errorf("nodeMap == 0 carries non-nil children slice")
	}
	if shift == 60 && (n.dataMap|n.nodeMap) >= 1<<16 {
		return 0, fmt.Errorf("fragment beyond 64-bit hash range at shift 60")
	}

	count := 0
	entryIdx := 0
	for frag := uint(0); frag < 32; frag++ {
		bit := uint32(1) << frag
		if n.dataMap&bit == 0 {
			continue
		}
		e := n.entries[entryIdx]
		entryIdx++
		if equalKeys(e.key, e.key, h) {
			hash := hashKey(e.key, h)
			if bitpos(fragment(hash, shift)) != bit {
				return 0, fmt.Errorf("entry stored under wrong fragment")
			}
			if hash&prefixMask != prefix {
				return 0, fmt.Errorf("entry stored under wrong path")
			}
			if got, ok := m.Get(e.key); !ok || got != e.value {
				return 0, fmt.Errorf("entry unreachable from Map.Get")
			}
		}
		count++
	}

	childIdx := 0
	for frag := uint(0); frag < 32; frag++ {
		bit := uint32(1) << frag
		if n.nodeMap&bit == 0 {
			continue
		}
		child := n.children[childIdx]
		childIdx++
		childCount, err := checkNode(m, child, shift+fragmentBits, prefix|uint64(frag)<<shift)
		if err != nil {
			return 0, err
		}
		if childCount == 1 {
			return 0, fmt.Errorf("uncanonical singleton child")
		}
		count += childCount
	}

	return count, nil
}

func (n *node[K, V]) singleton() (entry[K, V], bool) {
	if len(n.children) == 0 && len(n.entries) == 1 {
		return n.entries[0], true
	}
	return entry[K, V]{}, false
}
