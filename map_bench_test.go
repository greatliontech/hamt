package hamt

import (
	"fmt"
	"runtime"
	"testing"
)

// Sinks prevent dead-code elimination across benchmark loops without boxing.
var (
	benchIntSink    int
	benchBoolSink   bool
	benchPtrSink    *benchEntryVal
	benchUintMap    Map[benchKey, int]
	benchDefaultMap Map[uint64, int]
	benchStringMap  Map[string, *benchEntryVal]
)

// benchEntryVal models a 160-byte immutable metadata record stored by pointer
// in Map[string, *benchEntryVal].
type benchEntryVal struct {
	root uint64
	meta [19]uint64
}

const (
	// benchMissingCount must be a power of two so hotloops index via bitmask
	// (i & benchMissingMask) rather than integer division.
	benchMissingCount = 64
	benchMissingMask  = benchMissingCount - 1
)

// uintBenchSizes and stringBenchSizes are powers of two so every hotloop
// indexes prebuilt key slices with a single bitmask (i & mask) instead of IDIV.
var (
	uintBenchSizes      = []int{1, 8, 32, 1024, 32768}
	stringBenchSizes    = []int{32, 1024, 32768}
	collisionBenchSizes = []int{8, 32, 256}
)

func BenchmarkGetHit(b *testing.B) {
	for _, size := range uintBenchSizes {
		var (
			ready bool
			keys  []uint64
			m     Map[uint64, int]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeUintKeys(size)
				m = buildDefaultMap(keys)
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var v int
			var ok bool
			for i := 0; i < b.N; i++ {
				v, ok = m.Get(keys[i&mask])
			}
			benchIntSink = v
			benchBoolSink = ok
		})
	}
}

func BenchmarkGetMiss(b *testing.B) {
	for _, size := range uintBenchSizes {
		var (
			ready   bool
			missing []uint64
			m       Map[uint64, int]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				all := makeUintKeys(size + benchMissingCount)
				m = buildDefaultMap(all[:size])
				missing = all[size:]
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var v int
			var ok bool
			for i := 0; i < b.N; i++ {
				v, ok = m.Get(missing[i&benchMissingMask])
			}
			benchIntSink = v
			benchBoolSink = ok
		})
	}
}

func BenchmarkSetInsert(b *testing.B) {
	for _, size := range uintBenchSizes {
		var (
			ready   bool
			missing []uint64
			m       Map[uint64, int]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				all := makeUintKeys(size + benchMissingCount)
				m = buildDefaultMap(all[:size])
				missing = all[size:]
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[uint64, int]
			for i := 0; i < b.N; i++ {
				out = m.Set(missing[i&benchMissingMask], i)
			}
			benchDefaultMap = out
		})
	}
}

func BenchmarkSetOverwrite(b *testing.B) {
	for _, size := range uintBenchSizes {
		var (
			ready bool
			keys  []uint64
			m     Map[uint64, int]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeUintKeys(size)
				m = buildDefaultMap(keys)
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[uint64, int]
			for i := 0; i < b.N; i++ {
				out = m.Set(keys[i&mask], i)
			}
			benchDefaultMap = out
		})
	}
}

func BenchmarkDeleteHit(b *testing.B) {
	for _, size := range uintBenchSizes {
		var (
			ready bool
			keys  []uint64
			m     Map[uint64, int]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeUintKeys(size)
				m = buildDefaultMap(keys)
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[uint64, int]
			for i := 0; i < b.N; i++ {
				out = m.Delete(keys[i&mask])
			}
			benchDefaultMap = out
		})
	}
}

func BenchmarkRange(b *testing.B) {
	for _, size := range uintBenchSizes {
		var (
			ready bool
			m     Map[uint64, int]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				m = buildDefaultMap(makeUintKeys(size))
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var sum int
			for i := 0; i < b.N; i++ {
				sum = 0
				m.Range(func(_ uint64, v int) bool {
					sum += v
					return true
				})
			}
			benchIntSink = sum
		})
	}
}

func BenchmarkBuildPersistent(b *testing.B) {
	for _, size := range uintBenchSizes[:4] { // 1..1024
		var keys []uint64
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if keys == nil {
				keys = makeUintKeys(size)
				runtime.GC()
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[uint64, int]
			for i := 0; i < b.N; i++ {
				m := New[uint64, int]()
				for j, k := range keys {
					m = m.Set(k, j)
				}
				out = m
			}
			benchDefaultMap = out
		})
	}
}

func BenchmarkBuildBuilder(b *testing.B) {
	for _, size := range uintBenchSizes {
		var keys []uint64
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if keys == nil {
				keys = makeUintKeys(size)
				runtime.GC()
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[uint64, int]
			for i := 0; i < b.N; i++ {
				bld := NewBuilder[uint64, int]()
				for j, k := range keys {
					bld.Set(k, j)
				}
				out = bld.Map()
			}
			benchDefaultMap = out
		})
	}
}

// String-keyed pointer-value benchmarks model hierarchical string keys sharing
// long common prefixes ("r/0000000000000001/i/0000000000000001/...").

func BenchmarkStringGetHit(b *testing.B) {
	for _, size := range stringBenchSizes {
		var (
			ready bool
			keys  []string
			m     Map[string, *benchEntryVal]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeStringKeys(size)
				vals := makeBenchVals(size)
				m = buildStringPtrMap(keys, vals)
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var v *benchEntryVal
			var ok bool
			for i := 0; i < b.N; i++ {
				v, ok = m.Get(keys[i&mask])
			}
			benchPtrSink = v
			benchBoolSink = ok
		})
	}
}

func BenchmarkStringGetMiss(b *testing.B) {
	for _, size := range stringBenchSizes {
		var (
			ready   bool
			missing []string
			m       Map[string, *benchEntryVal]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				all := makeStringKeys(size + benchMissingCount)
				vals := makeBenchVals(size)
				m = buildStringPtrMap(all[:size], vals)
				missing = all[size:]
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var v *benchEntryVal
			var ok bool
			for i := 0; i < b.N; i++ {
				v, ok = m.Get(missing[i&benchMissingMask])
			}
			benchPtrSink = v
			benchBoolSink = ok
		})
	}
}

func BenchmarkStringSetInsert(b *testing.B) {
	for _, size := range stringBenchSizes {
		var (
			ready   bool
			missing []string
			val     *benchEntryVal
			m       Map[string, *benchEntryVal]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				all := makeStringKeys(size + benchMissingCount)
				vals := makeBenchVals(size + 1)
				m = buildStringPtrMap(all[:size], vals[:size])
				missing = all[size:]
				val = vals[size]
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[string, *benchEntryVal]
			for i := 0; i < b.N; i++ {
				out = m.Set(missing[i&benchMissingMask], val)
			}
			benchStringMap = out
		})
	}
}

func BenchmarkStringSetOverwrite(b *testing.B) {
	for _, size := range stringBenchSizes {
		var (
			ready bool
			keys  []string
			val   *benchEntryVal
			m     Map[string, *benchEntryVal]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeStringKeys(size)
				vals := makeBenchVals(size + 1)
				m = buildStringPtrMap(keys, vals[:size])
				val = vals[size]
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[string, *benchEntryVal]
			for i := 0; i < b.N; i++ {
				out = m.Set(keys[i&mask], val)
			}
			benchStringMap = out
		})
	}
}

func BenchmarkStringDeleteHit(b *testing.B) {
	for _, size := range stringBenchSizes {
		var (
			ready bool
			keys  []string
			m     Map[string, *benchEntryVal]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeStringKeys(size)
				vals := makeBenchVals(size)
				m = buildStringPtrMap(keys, vals)
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[string, *benchEntryVal]
			for i := 0; i < b.N; i++ {
				out = m.Delete(keys[i&mask])
			}
			benchStringMap = out
		})
	}
}

func BenchmarkStringBuildBuilder(b *testing.B) {
	for _, size := range stringBenchSizes {
		var (
			keys []string
			vals []*benchEntryVal
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if keys == nil {
				keys = makeStringKeys(size)
				vals = makeBenchVals(size)
				runtime.GC()
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[string, *benchEntryVal]
			for i := 0; i < b.N; i++ {
				bld := NewBuilder[string, *benchEntryVal]()
				for j, k := range keys {
					bld.Set(k, vals[j])
				}
				out = bld.Map()
			}
			benchStringMap = out
		})
	}
}

func BenchmarkStringBatchPersistent(b *testing.B) {
	for _, size := range []int{1024, 32768} {
		for _, batch := range []int{1, 4, 16} {
			var (
				ready bool
				keys  []string
				val   *benchEntryVal
				m     Map[string, *benchEntryVal]
			)
			mask := size - 1
			b.Run(fmt.Sprintf("%d/batch=%d", size, batch), func(b *testing.B) {
				if !ready {
					keys = makeStringKeys(size)
					vals := makeBenchVals(size + 1)
					m = buildStringPtrMap(keys, vals[:size])
					val = vals[size]
					runtime.GC()
					ready = true
				}
				b.ReportAllocs()
				b.ResetTimer()
				var out Map[string, *benchEntryVal]
				for i := 0; i < b.N; i++ {
					cur := m
					base := (i * batch) & mask
					for j := 0; j < batch; j++ {
						cur = cur.Set(keys[(base+j)&mask], val)
					}
					out = cur
				}
				benchStringMap = out
			})
		}
	}
}

func BenchmarkStringBatchBuilder(b *testing.B) {
	for _, size := range []int{1024, 32768} {
		for _, batch := range []int{1, 4, 16} {
			var (
				ready bool
				keys  []string
				val   *benchEntryVal
				m     Map[string, *benchEntryVal]
			)
			mask := size - 1
			b.Run(fmt.Sprintf("%d/batch=%d", size, batch), func(b *testing.B) {
				if !ready {
					keys = makeStringKeys(size)
					vals := makeBenchVals(size + 1)
					m = buildStringPtrMap(keys, vals[:size])
					val = vals[size]
					runtime.GC()
					ready = true
				}
				b.ReportAllocs()
				b.ResetTimer()
				var out Map[string, *benchEntryVal]
				for i := 0; i < b.N; i++ {
					bld := m.Builder()
					base := (i * batch) & mask
					for j := 0; j < batch; j++ {
						bld.Set(keys[(base+j)&mask], val)
					}
					out = bld.Map()
				}
				benchStringMap = out
			})
		}
	}
}

// Custom-hasher & adversarial collision/prefix benchmarks.

func BenchmarkCustomHasherGetHit(b *testing.B) {
	benchmarkCustomGetHit(b, uintBenchSizes[:4], benchHasher{})
}

func BenchmarkFullCollisionGetHit(b *testing.B) {
	benchmarkCustomGetHit(b, collisionBenchSizes, collisionHasher{})
}

func BenchmarkFullCollisionSetInsert(b *testing.B) {
	for _, size := range collisionBenchSizes {
		var (
			ready   bool
			missing benchKey
			m       Map[benchKey, int]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys := makeBenchKeys(size + 1)
				m = buildCustomMap(keys[:size], collisionHasher{})
				missing = keys[size]
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[benchKey, int]
			for i := 0; i < b.N; i++ {
				out = m.Set(missing, i)
			}
			benchUintMap = out
		})
	}
}

func BenchmarkCollisionSplitSetInsert(b *testing.B) {
	for _, size := range collisionBenchSizes {
		var (
			ready   bool
			missing benchKey
			m       Map[benchKey, int]
		)
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys := makeBenchKeys(size + 1)
				missing = keys[size]
				m = buildCustomMap(keys[:size], markedCollisionHasher{marked: missing})
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var out Map[benchKey, int]
			for i := 0; i < b.N; i++ {
				out = m.Set(missing, i)
			}
			benchUintMap = out
		})
	}
}

func BenchmarkSharedPrefixGetHit(b *testing.B) {
	benchmarkCustomGetHit(b, uintBenchSizes[:4], sharedPrefixHasher{})
}

func benchmarkCustomGetHit(b *testing.B, sizes []int, hasher Hasher[benchKey]) {
	b.Helper()
	for _, size := range sizes {
		var (
			ready bool
			keys  []benchKey
			m     Map[benchKey, int]
		)
		mask := size - 1
		b.Run(fmt.Sprintf("%d", size), func(b *testing.B) {
			if !ready {
				keys = makeBenchKeys(size)
				m = buildCustomMap(keys, hasher)
				runtime.GC()
				ready = true
			}
			b.ReportAllocs()
			b.ResetTimer()
			var v int
			var ok bool
			for i := 0; i < b.N; i++ {
				v, ok = m.Get(keys[i&mask])
			}
			benchIntSink = v
			benchBoolSink = ok
		})
	}
}

func makeUintKeys(n int) []uint64 {
	keys := make([]uint64, n)
	for i := range keys {
		keys[i] = mix64(uint64(i + 1))
	}
	return keys
}

func makeBenchKeys(n int) []benchKey {
	keys := make([]benchKey, n)
	for i := range keys {
		keys[i] = benchKey(i + 1)
	}
	return keys
}

func makeStringKeys(n int) []string {
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("r/0000000000000001/i/0000000000000001/%016x", uint64(i+1))
	}
	return keys
}

func makeBenchVals(n int) []*benchEntryVal {
	slab := make([]benchEntryVal, n)
	ptrs := make([]*benchEntryVal, n)
	for i := range slab {
		slab[i].root = uint64(i + 1)
		ptrs[i] = &slab[i]
	}
	return ptrs
}

func buildDefaultMap(keys []uint64) Map[uint64, int] {
	b := NewBuilder[uint64, int]()
	for i, k := range keys {
		b.Set(k, i)
	}
	return b.Map()
}

func buildStringPtrMap(keys []string, vals []*benchEntryVal) Map[string, *benchEntryVal] {
	b := NewBuilder[string, *benchEntryVal]()
	for i, k := range keys {
		b.Set(k, vals[i])
	}
	return b.Map()
}

func buildCustomMap(keys []benchKey, hasher Hasher[benchKey]) Map[benchKey, int] {
	b := NewBuilderWithHasher[benchKey, int](hasher)
	for _, k := range keys {
		b.Set(k, int(k))
	}
	return b.Map()
}

type benchKey uint64

type benchHasher struct{}

func (benchHasher) Hash(k benchKey) uint64   { return mix64(uint64(k)) }
func (benchHasher) Equal(a, b benchKey) bool { return a == b }

type collisionHasher struct{}

func (collisionHasher) Hash(benchKey) uint64     { return 1 }
func (collisionHasher) Equal(a, b benchKey) bool { return a == b }

type markedCollisionHasher struct{ marked benchKey }

func (h markedCollisionHasher) Hash(k benchKey) uint64 {
	if k == h.marked {
		return 1 << (3 * fragmentBits)
	}
	return 0
}

func (h markedCollisionHasher) Equal(a, b benchKey) bool { return a == b }

type sharedPrefixHasher struct{}

func (sharedPrefixHasher) Hash(k benchKey) uint64   { return uint64(k) << fragmentBits }
func (sharedPrefixHasher) Equal(a, b benchKey) bool { return a == b }
