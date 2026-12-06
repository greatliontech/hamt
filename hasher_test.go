package hamt

import "testing"

func TestDefaultHasherLanguageEquality(t *testing.T) {
	first := hashKey("jane", nil)
	second := hashKey("jane", nil)
	if first != second {
		t.Fatal("default hashKey is not stable within the process")
	}
	if !equalKeys("jane", "jane", nil) {
		t.Fatal(`equalKeys("jane", "jane", nil) = false, want true`)
	}
	if equalKeys("jane", "susy", nil) {
		t.Fatal(`equalKeys("jane", "susy", nil) = true, want false`)
	}
}

func TestCustomHasherDispatch(t *testing.T) {
	h := testIntHasher{}
	if hashKey(42, h) != h.Hash(42) {
		t.Fatal("custom hashKey mismatch")
	}
	if !equalKeys(42, 42, h) || equalKeys(42, 43, h) {
		t.Fatal("custom equalKeys mismatch")
	}
}

// testIntHasher is a deterministic, well-distributed hasher so test failures
// reproduce across runs.
type testIntHasher struct{}

func (testIntHasher) Hash(v int) uint64   { return mix64(uint64(v)) }
func (testIntHasher) Equal(a, b int) bool { return a == b }

// mix64 is the splitmix64 finalizer.
func mix64(v uint64) uint64 {
	v += 0x9e3779b97f4a7c15
	v = (v ^ (v >> 30)) * 0xbf58476d1ce4e5b9
	v = (v ^ (v >> 27)) * 0x94d049bb133111eb
	return v ^ (v >> 31)
}

type constantIntHasher struct{}

func (constantIntHasher) Hash(int) uint64     { return 1 }
func (constantIntHasher) Equal(a, b int) bool { return a == b }

type splitCollisionHasher struct{}

func (splitCollisionHasher) Hash(v int) uint64 {
	switch v {
	case 1, 2:
		return 0
	case 3:
		return 1 << fragmentBits
	case 4:
		return 1 << (3 * fragmentBits)
	default:
		return uint64(v) << fragmentBits
	}
}

func (splitCollisionHasher) Equal(a, b int) bool { return a == b }

// collisionProneHasher maps keys into seven buckets whose hashes agree on the
// six lowest fragments, exercising full collisions, collision-node splits, and
// deep branch chains together.
type collisionProneHasher struct{}

func (collisionProneHasher) Hash(v int) uint64   { return uint64(v%7) << 32 }
func (collisionProneHasher) Equal(a, b int) bool { return a == b }

type identityUint64Hasher struct{}

func (identityUint64Hasher) Hash(v uint64) uint64   { return v }
func (identityUint64Hasher) Equal(a, b uint64) bool { return a == b }
