package hamt

import (
	"fmt"
	"testing"
)

func TestNewBuilderWithNilHasherPanicsImmediately(t *testing.T) {
	assertPanics(t, func() {
		_ = NewBuilderWithHasher[int, int](nil)
	})
}

func TestNilOrZeroBuilderPanics(t *testing.T) {
	var nilPtr *Builder[int, int]
	var zeroVal Builder[int, int]
	assertPanics(t, func() { nilPtr.Len() })
	assertPanics(t, func() { zeroVal.Set(1, 1) })
}

func TestBuilderSetGetLenMap(t *testing.T) {
	b := NewBuilderWithHasher[int, string](testIntHasher{})
	if b.Len() != 0 {
		t.Fatalf("empty builder len = %d, want 0", b.Len())
	}
	assertBuilderMissing(t, b, 1)
	b.Delete(1) // no-op on empty builder

	b.Set(1, "one")
	b.Set(2, "two")
	b.Set(1, "uno")

	if b.Len() != 2 {
		t.Fatalf("builder len = %d, want 2", b.Len())
	}
	assertBuilderGet(t, b, 1, "uno")
	assertBuilderGet(t, b, 2, "two")
	assertBuilderMissing(t, b, 3)

	m := b.Map()
	assertLen(t, m, 2)
	assertGet(t, m, 1, "uno")
	assertGet(t, m, 2, "two")
	validateMap(t, m)
}

func TestBuilderDelete(t *testing.T) {
	b := NewBuilderWithHasher[int, string](testIntHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Set(3, "three")
	b.Delete(2)
	b.Delete(4)

	if b.Len() != 2 {
		t.Fatalf("builder len = %d, want 2", b.Len())
	}
	assertBuilderGet(t, b, 1, "one")
	assertBuilderMissing(t, b, 2)
	assertBuilderGet(t, b, 3, "three")

	m := b.Map()
	assertLen(t, m, 2)
	assertMissing(t, m, 2)
	validateMap(t, m)
}

func TestBuilderDeleteMissingSameFragment(t *testing.T) {
	b := NewBuilderWithHasher[uint64, string](identityUint64Hasher{})
	b.Set(0, "zero")
	b.Delete(32)
	m := b.Map()

	assertLen(t, m, 1)
	assertGet(t, m, 0, "zero")
	validateMap(t, m)
}

func TestBuilderForcedHashCollisions(t *testing.T) {
	b := NewBuilderWithHasher[int, string](constantIntHasher{})
	for i := 0; i < 40; i++ {
		b.Set(i, fmt.Sprintf("value-%d", i))
	}
	b.Set(7, "updated")
	b.Delete(3)

	m := b.Map()
	assertLen(t, m, 39)
	for i := 0; i < 40; i++ {
		if i == 3 {
			assertMissing(t, m, i)
			continue
		}
		want := fmt.Sprintf("value-%d", i)
		if i == 7 {
			want = "updated"
		}
		assertGet(t, m, i, want)
	}
	validateMap(t, m)
}

func TestBuilderDeleteMissingCollision(t *testing.T) {
	b := NewBuilderWithHasher[int, string](constantIntHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Delete(3)
	m := b.Map()

	assertLen(t, m, 2)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	validateMap(t, m)
}

func TestBuilderDeleteHashMismatchCollision(t *testing.T) {
	b := NewBuilderWithHasher[int, string](splitCollisionHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Delete(3)
	m := b.Map()

	assertLen(t, m, 2)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	validateMap(t, m)
}

func TestBuilderCollisionExpansionPreservesExistingHashes(t *testing.T) {
	b := NewBuilderWithHasher[int, string](splitCollisionHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Set(3, "three")
	m := b.Map()

	assertLen(t, m, 3)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	assertGet(t, m, 3, "three")
	validateMap(t, m)
}

func TestBuilderCollisionExpansionDeepDivergence(t *testing.T) {
	b := NewBuilderWithHasher[int, string](splitCollisionHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Set(4, "four")
	m := b.Map()

	assertLen(t, m, 3)
	assertGet(t, m, 1, "one")
	assertGet(t, m, 2, "two")
	assertGet(t, m, 4, "four")
	validateMap(t, m)
}

func TestBuilderDeleteCanonicalizesSingletonCollision(t *testing.T) {
	b := NewBuilderWithHasher[int, string](constantIntHasher{})
	b.Set(1, "one")
	b.Set(2, "two")
	b.Delete(2)

	m := b.Map()
	assertLen(t, m, 1)
	assertGet(t, m, 1, "one")
	if m.root == nil || m.root.isCollision() {
		t.Fatal("builder delete should collapse a two-entry collision node to a direct entry")
	}
	if _, ok := m.root.singleton(); !ok {
		t.Fatal("builder delete should leave a singleton root")
	}
	validateMap(t, m)
}

func TestDeleteMutableUndersizedCollisionChildPanics(t *testing.T) {
	root := corruptSingletonCollisionRoot()
	state := &builderState[int, string]{hasher: constantIntHasher{}, valid: true}
	assertPanics(t, func() { _, _, _ = state.deleteMutable(root, 1, 1, 0) })
}

func TestBuilderMapInvalidatesBuilder(t *testing.T) {
	b := NewBuilderWithHasher[int, string](testIntHasher{})
	b.Set(1, "one")
	m := b.Map()
	assertGet(t, m, 1, "one")

	assertPanics(t, func() { b.Len() })
	assertPanics(t, func() { b.Get(1) })
	assertPanics(t, func() { b.Set(2, "two") })
	assertPanics(t, func() { b.Delete(1) })
	assertPanics(t, func() { b.Map() })
}

func TestBuilderMapResultIsImmutable(t *testing.T) {
	b := NewBuilderWithHasher[int, string](testIntHasher{})
	b.Set(1, "one")
	m := b.Map()
	n := m.Set(1, "uno")

	assertGet(t, m, 1, "one")
	assertGet(t, n, 1, "uno")
	validateMap(t, m)
	validateMap(t, n)
}

func TestBuilderCopyInvalidatedByMap(t *testing.T) {
	b := NewBuilderWithHasher[int, string](testIntHasher{})
	b.Set(1, "one")
	copied := *b

	m := b.Map()

	assertPanics(t, func() { copied.Delete(1) })
	assertGet(t, m, 1, "one")
	validateMap(t, m)
}

func TestNewBuilderUsesLanguageEquality(t *testing.T) {
	b := NewBuilder[string, int]()
	b.Set("jane", 1)
	b.Set("jane", 2)
	b.Set("susy", 3)
	b.Delete("susy")
	m := b.Map()

	assertLen(t, m, 1)
	assertGet(t, m, "jane", 2)
	validateMap(t, m)
}

func TestMapBuilderForkIsolatesSourceAndSiblings(t *testing.T) {
	// Seed a multi-level map via Builder (so internal slices carry spare
	// capacity cap > len), then fork multiple generations of Builders to prove
	// spare capacity never aliases across generations.
	seedB := NewBuilderWithHasher[int, int](collisionProneHasher{})
	want0 := map[int]int{}
	for i := 0; i < 120; i++ {
		seedB.Set(i, i*10)
		want0[i] = i * 10
	}
	m0 := seedB.Map()

	b1 := m0.Builder()
	b2 := m0.Builder()

	// Spill b1 past builderInlineOwned (8 owned nodes) into ownedTracker.nodes.
	want1 := map[int]int{}
	for k, v := range want0 {
		want1[k] = v
	}
	for i := 0; i < 80; i++ {
		b1.Set(i, i*100)
		want1[i] = i * 100
		b1.Set(1000+i, i)
		want1[1000+i] = i
	}
	for i := 80; i < 110; i++ {
		b1.Delete(i)
		delete(want1, i)
	}

	// Mutate overlapping keys differently in sibling builder b2.
	want2 := map[int]int{}
	for k, v := range want0 {
		want2[k] = v
	}
	for i := 0; i < 40; i++ {
		b2.Delete(i)
		delete(want2, i)
	}
	b2.Set(50, -999)
	want2[50] = -999

	m1 := b1.Map()
	m2 := b2.Map()

	if !mapsEqual(m0, want0) {
		t.Fatal("m0 mutated by forked builders")
	}
	if !mapsEqual(m1, want1) {
		t.Fatal("m1 contents mismatch")
	}
	if !mapsEqual(m2, want2) {
		t.Fatal("m2 contents mismatch")
	}
	validateMap(t, m0)
	validateMap(t, m1)
	validateMap(t, m2)

	// Chained generation from m1, including full drain to empty and rebuild.
	b3 := m1.Builder()
	for k := range want1 {
		b3.Delete(k)
	}
	if b3.Len() != 0 {
		t.Fatalf("drained builder Len() = %d, want 0", b3.Len())
	}
	b3.Set(777, 888)
	m3 := b3.Map()

	if !mapsEqual(m1, want1) {
		t.Fatal("m1 mutated by drained child builder b3")
	}
	assertLen(t, m3, 1)
	assertGet(t, m3, 777, 888)
	validateMap(t, m1)
	validateMap(t, m3)

	// Wide well-distributed tree (2000 keys -> >100 leaf branches) spills
	// inlineNodes (8) -> ownedTracker.nodes (64) -> ownedTracker.m map and
	// re-touches owned nodes at every tier.
	wideB := NewBuilderWithHasher[int, int](testIntHasher{})
	wideWant := map[int]int{}
	for i := 0; i < 2000; i++ {
		wideB.Set(i, i)
		wideWant[i] = i
	}
	wideMap := wideB.Map()

	wideFork := wideMap.Builder()
	forkWant := map[int]int{}
	for k, v := range wideWant {
		forkWant[k] = v
	}
	var rootAfterFirstSet *node[int, int]
	for i := 0; i < 2000; i += 3 {
		wideFork.Set(i, i+10000)
		if i == 0 {
			rootAfterFirstSet = wideFork.state.root
		}
		forkWant[i] = i + 10000
	}
	if wideFork.state.root != rootAfterFirstSet {
		t.Fatal("root cloned on first Set was re-cloned across ownedTracker tier spills")
	}
	lvl1AfterPass1 := append([]*node[int, int](nil), wideFork.state.root.children...)
	for i := 0; i < 2000; i += 3 {
		wideFork.Set(i, i+20000)
		forkWant[i] = i + 20000
	}
	if wideFork.state.root != rootAfterFirstSet {
		t.Fatal("second pass re-cloned owned Builder root")
	}
	for idx, wantChild := range lvl1AfterPass1 {
		if wideFork.state.root.children[idx] != wantChild {
			t.Fatalf("second pass re-cloned owned level-1 child %d", idx)
		}
	}
	for i := 2000; i < 2080; i++ {
		wideFork.Set(i, i)
		forkWant[i] = i
	}
	wideNext := wideFork.Map()
	if !mapsEqual(wideMap, wideWant) {
		t.Fatal("wideMap mutated across ownedTracker tier spills")
	}
	if !mapsEqual(wideNext, forkWant) {
		t.Fatal("wideNext mismatch after ownedTracker tier spills")
	}
	validateMap(t, wideMap)
	validateMap(t, wideNext)
}

func TestMapBuilderCollisionCOW(t *testing.T) {
	m0 := NewWithHasher[int, string](splitCollisionHasher{})
	m0 = m0.Set(1, "one").Set(2, "two")

	// Fork 1: overwrite existing collision entry & append 3rd colliding key (if constantIntHasher) or split (key 3).
	bSplit := m0.Builder()
	bSplit.Set(1, "uno")
	bSplit.Set(3, "three") // diverges from {1,2} at fragment 1 -> pushCollisionMutable
	mSplit := bSplit.Map()

	assertLen(t, m0, 2)
	assertGet(t, m0, 1, "one")
	assertGet(t, m0, 2, "two")
	assertLen(t, mSplit, 3)
	assertGet(t, mSplit, 1, "uno")
	assertGet(t, mSplit, 2, "two")
	assertGet(t, mSplit, 3, "three")
	validateMap(t, m0)
	validateMap(t, mSplit)

	// Fork 2 on constantIntHasher: grow collision slice and shrink back to singleton.
	mc := NewWithHasher[int, int](constantIntHasher{}).Set(1, 10).Set(2, 20).Set(3, 30)
	bc := mc.Builder()
	bc.Set(4, 40)
	bc.Delete(2)
	bc.Delete(3)
	bc.Delete(4)
	mc1 := bc.Map()

	assertLen(t, mc, 3)
	assertLen(t, mc1, 1)
	assertGet(t, mc1, 1, 10)
	validateMap(t, mc)
	validateMap(t, mc1)
}

func TestRootLevelCollisionDefensivePaths(t *testing.T) {
	// While normal construction always places collision nodes at shift >= 5,
	// synthetic root-level collision nodes exercise the shift == 0 defensive
	// arms in deleteCollision and deleteCollisionMutable.
	root := newPairNode(0, entry[int, int]{key: 1, value: 10}, entry[int, int]{key: 2, value: 20})
	m := Map[int, int]{root: root, size: 2, hasher: constantIntHasher{}}

	mAfter := m.Delete(2)
	assertLen(t, mAfter, 1)
	assertGet(t, mAfter, 1, 10)
	validateMap(t, mAfter)

	b := m.Builder()
	b.Delete(1)
	mBuilderAfter := b.Map()
	assertLen(t, mBuilderAfter, 1)
	assertGet(t, mBuilderAfter, 2, 20)
	validateMap(t, mBuilderAfter)
}

func TestMapBuilderPartialSliceOwnershipTransitions(t *testing.T) {
	// Root with children only (dataMap == 0, nodeMap != 0): keys 0 and 32 share
	// root slot 0 and diverge at shift 5.
	mChildOnly := NewWithHasher[uint64, int](identityUint64Hasher{}).Set(0, 10).Set(32, 20)
	b1 := mChildOnly.Builder()
	// Insert direct entry at root (dataMap == 0 -> 1 entry) while children is shared.
	b1.Set(1, 30)
	// Next mutate child under slot 0 so root transitions ownedEntries -> ownedBoth.
	b1.Set(64, 40)
	// Also split root entry 1 into a child (ensureBothMutable on already ownedBoth).
	b1.Set(33, 50)
	m1 := b1.Map()
	validateMap(t, mChildOnly)
	validateMap(t, m1)
	assertLen(t, mChildOnly, 2)
	assertLen(t, m1, 5)

	// Reverse order on a mixed root (entries + children): touch child first
	// (ownedChildren), then overwrite/insert/delete entries on root so root
	// transitions ownedChildren -> ownedBoth via ensureEntriesOnly, insertEntryCOW,
	// removeEntryCOW, and ensureBothMutable.
	mMixed := mChildOnly.Set(1, 30).Set(2, 40)
	b2 := mMixed.Builder()
	b2.Set(64, 50) // root gets ownedChildren only; entries remains shared
	b2.Set(1, 300) // ensureEntriesOnly upgrades ownedChildren -> ownedBoth
	m2 := b2.Map()
	validateMap(t, mMixed)
	validateMap(t, m2)
	assertGet(t, mMixed, 1, 30)
	assertGet(t, m2, 1, 300)

	b3 := mMixed.Builder()
	b3.Set(64, 50) // root gets ownedChildren only
	b3.Set(3, 60)  // insertEntryCOW upgrades ownedChildren -> ownedBoth
	m3 := b3.Map()
	validateMap(t, mMixed)
	validateMap(t, m3)
	assertMissing(t, mMixed, 3)
	assertGet(t, m3, 3, 60)

	b4 := mMixed.Builder()
	b4.Set(64, 50) // root gets ownedChildren only
	b4.Delete(2)   // removeEntryCOW upgrades ownedChildren -> ownedBoth
	m4 := b4.Map()
	validateMap(t, mMixed)
	validateMap(t, m4)
	assertGet(t, mMixed, 2, 40)
	assertMissing(t, m4, 2)

	b5 := mMixed.Builder()
	b5.Set(1, 300) // root gets ownedEntries only; children remains shared
	b5.Set(64, 50) // ensureChildrenOnly upgrades ownedEntries -> ownedBoth
	m5 := b5.Map()
	validateMap(t, mMixed)
	validateMap(t, m5)
	assertMissing(t, mMixed, 64)
	assertGet(t, m5, 64, 50)

	b6 := mMixed.Builder()
	b6.Set(64, 50) // root gets ownedChildren only
	b6.Set(33, 70) // split entry 1 -> ensureBothMutable upgrades ownedChildren -> ownedBoth
	m6 := b6.Map()
	validateMap(t, mMixed)
	validateMap(t, m6)
	assertGet(t, m6, 33, 70)

	b7 := mMixed.Builder()
	b7.Set(1, 300) // root gets ownedEntries only
	b7.Delete(32)  // collapse child 0 -> ensureBothMutable upgrades ownedEntries -> ownedBoth
	m7 := b7.Map()
	validateMap(t, mMixed)
	validateMap(t, m7)
	assertMissing(t, m7, 32)
	assertGet(t, m7, 0, 10)

	// Direct allocNodeWithChildren / allocNodeWithEntries zero-length safety.
	nZeroC := allocNodeWithChildren[int, int](1, 0, []entry[int, int]{{key: 1, value: 1}}, 0)
	if nZeroC.children != nil {
		t.Fatal("allocNodeWithChildren(..., 0) returned non-nil children")
	}
	nZeroE := allocNodeWithEntries[int, int](0, 1, []*node[int, int]{nZeroC}, 0)
	if nZeroE.entries != nil {
		t.Fatal("allocNodeWithEntries(..., 0) returned non-nil entries")
	}

	// Exercise branch entry slice growth up to builderMaxBranch (32) in both
	// fresh NewBuilder (insertEntryMutable cap clamping) and forked Map.Builder
	// (insertEntryCOW cap clamping).
	bFull := NewBuilderWithHasher[uint64, int](identityUint64Hasher{})
	for slot := uint64(0); slot < 32; slot++ {
		bFull.Set(slot, int(slot))
	}
	mFull := bFull.Map()
	validateMap(t, mFull)
	assertLen(t, mFull, 32)

	mTwenty := NewWithHasher[uint64, int](identityUint64Hasher{})
	for slot := uint64(0); slot < 20; slot++ {
		mTwenty = mTwenty.Set(slot, int(slot))
	}
	bTwenty := mTwenty.Builder()
	for slot := uint64(20); slot < 32; slot++ {
		bTwenty.Set(slot, int(slot))
	}
	mThirtyTwo := bTwenty.Map()
	validateMap(t, mTwenty)
	validateMap(t, mThirtyTwo)
	assertLen(t, mTwenty, 20)
	assertLen(t, mThirtyTwo, 32)

	// Overwriting first gives cap == 20 via ensureEntriesOnly, then inserting
	// clamps 20*2 -> 32 in insertEntryMutable.
	bTwentyMut := mTwenty.Builder()
	bTwentyMut.Set(0, -1)
	bTwentyMut.Set(20, 20)
	validateMap(t, bTwentyMut.Map())
}

func assertBuilderGet[K comparable, V comparable](t *testing.T, b *Builder[K, V], key K, want V) {
	t.Helper()
	got, ok := b.Get(key)
	if !ok || got != want {
		t.Fatalf("Builder.Get(%v) = %v, %v; want %v, true", key, got, ok, want)
	}
}

func assertBuilderMissing[K comparable, V any](t *testing.T, b *Builder[K, V], key K) {
	t.Helper()
	if got, ok := b.Get(key); ok {
		t.Fatalf("Builder.Get(%v) = %v, true; want missing", key, got)
	}
}
