package hamt

import (
	"hash/maphash"
	"math/bits"
)

const (
	fragmentBits = 5
	fragmentMask = 1<<fragmentBits - 1
)

// Map is an immutable hash map implemented as a 32-way CHAMP trie.
// The zero value of Map is an empty map keyed by language equality (==).
//
// A published Map is safe for concurrent readers without external
// synchronization as long as callers do not mutate data reachable through its
// keys or values.
type Map[K comparable, V any] struct {
	root   *node[K, V]
	size   int
	hasher Hasher[K]
}

// New returns an empty immutable map keyed by language equality: keys are
// compared with == and hashed by a function seeded once per process.
// The zero value of Map[K, V] behaves identically.
func New[K comparable, V any]() Map[K, V] {
	return Map[K, V]{}
}

// NewWithHasher returns an empty immutable map whose key identity is defined
// by hasher. It panics if hasher is nil.
func NewWithHasher[K comparable, V any](hasher Hasher[K]) Map[K, V] {
	if hasher == nil {
		panic("hamt: nil Hasher")
	}
	return Map[K, V]{hasher: hasher}
}

// Len returns the number of key/value pairs in the map.
func (m Map[K, V]) Len() int {
	return m.size
}

// Get returns the value for key and whether key exists.
func (m Map[K, V]) Get(key K) (V, bool) {
	var zero V
	if m.root == nil {
		return zero, false
	}
	if m.hasher == nil {
		return m.root.getDefault(key, maphash.Comparable(defaultSeed, key))
	}
	return m.root.getCustom(key, m.hasher.Hash(key), m.hasher)
}

// Set returns a map with key associated with value.
func (m Map[K, V]) Set(key K, value V) Map[K, V] {
	var hash uint64
	if m.hasher == nil {
		hash = maphash.Comparable(defaultSeed, key)
	} else {
		hash = m.hasher.Hash(key)
	}
	e := entry[K, V]{key: key, value: value}
	if m.root == nil {
		return Map[K, V]{root: newSingleNode(e, hash, 0), size: 1, hasher: m.hasher}
	}

	root, added := m.root.set(e, hash, 0, m.hasher)
	if added {
		return Map[K, V]{root: root, size: m.size + 1, hasher: m.hasher}
	}
	return Map[K, V]{root: root, size: m.size, hasher: m.hasher}
}

// Delete returns a map with key removed.
func (m Map[K, V]) Delete(key K) Map[K, V] {
	if m.root == nil {
		return m
	}
	var hash uint64
	if m.hasher == nil {
		hash = maphash.Comparable(defaultSeed, key)
	} else {
		hash = m.hasher.Hash(key)
	}
	root, _, state := m.root.delete(key, hash, 0, m.hasher)
	switch state {
	case delUnchanged:
		return m
	case delEmpty:
		return Map[K, V]{hasher: m.hasher}
	default:
		return Map[K, V]{root: root, size: m.size - 1, hasher: m.hasher}
	}
}

// Range calls fn for each key/value pair until fn returns false or iteration
// completes. Iteration order is unspecified and may differ across processes for
// default-keyed maps.
func (m Map[K, V]) Range(fn func(K, V) bool) {
	if m.root == nil {
		return
	}
	m.root.each(fn)
}

// Builder returns a mutable Builder initialized with m's entries and key
// identity. Mutations on the returned Builder clone shared nodes from m
// copy-on-write on first touch and never modify m.
func (m Map[K, V]) Builder() *Builder[K, V] {
	return &Builder[K, V]{
		state: &builderState[K, V]{
			root:   m.root,
			size:   m.size,
			hasher: m.hasher,
			shared: m.root != nil,
			valid:  true,
		},
	}
}

type entry[K comparable, V any] struct {
	key   K
	value V
}

// node is a 32-way CHAMP branch node when (dataMap | nodeMap) != 0 and a
// full-64-bit hash-collision leaf when dataMap == 0 && nodeMap == 0
// (with len(entries) >= 2 and children == nil). Because empty nodes never
// exist in a map, (dataMap | nodeMap) == 0 uniquely identifies collision nodes
// with zero extra struct fields, keeping sizeof(node) == 56 B.
type node[K comparable, V any] struct {
	dataMap  uint32
	nodeMap  uint32
	entries  []entry[K, V]
	children []*node[K, V]
}

type deleteState uint8

const (
	delUnchanged deleteState = iota
	delUpdated
	delCollapsed
	delEmpty
)

func (n *node[K, V]) isCollision() bool {
	return (n.dataMap | n.nodeMap) == 0
}

func (n *node[K, V]) getDefault(key K, hash uint64) (V, bool) {
	var zero V
	var shift uint
	for {
		bit := bitpos(fragment(hash, shift))
		if n.dataMap&bit != 0 {
			e := n.entries[index(n.dataMap, bit)]
			if e.key == key {
				return e.value, true
			}
			return zero, false
		}
		if n.nodeMap&bit != 0 {
			n = n.children[index(n.nodeMap, bit)]
			shift += fragmentBits
			continue
		}
		if (n.dataMap | n.nodeMap) == 0 {
			for _, e := range n.entries {
				if e.key == key {
					return e.value, true
				}
			}
		}
		return zero, false
	}
}

func (n *node[K, V]) getCustom(key K, hash uint64, h Hasher[K]) (V, bool) {
	var zero V
	var shift uint
	for {
		bit := bitpos(fragment(hash, shift))
		if n.dataMap&bit != 0 {
			e := n.entries[index(n.dataMap, bit)]
			if h.Equal(e.key, key) {
				return e.value, true
			}
			return zero, false
		}
		if n.nodeMap&bit != 0 {
			n = n.children[index(n.nodeMap, bit)]
			shift += fragmentBits
			continue
		}
		if (n.dataMap | n.nodeMap) == 0 {
			for _, e := range n.entries {
				if h.Equal(e.key, key) {
					return e.value, true
				}
			}
		}
		return zero, false
	}
}

func (n *node[K, V]) set(e entry[K, V], hash uint64, shift uint, h Hasher[K]) (*node[K, V], bool) {
	bit := bitpos(fragment(hash, shift))
	if n.dataMap&bit != 0 {
		idx := index(n.dataMap, bit)
		old := n.entries[idx]
		if equalKeys(old.key, e.key, h) {
			return n.cloneWithEntry(idx, e), false
		}

		child := mergeEntries(old, rehashForSplit(old, hash, shift+fragmentBits, h), e, hash, shift+fragmentBits)
		return n.cloneWithEntryReplacedByChild(bit, idx, child), true
	}

	if n.nodeMap&bit != 0 {
		idx := index(n.nodeMap, bit)
		child, added := n.children[idx].set(e, hash, shift+fragmentBits, h)
		return n.cloneWithChild(idx, child), added
	}

	if (n.dataMap | n.nodeMap) == 0 {
		return n.setCollision(e, hash, shift, h)
	}

	return n.cloneWithInsertedEntry(bit, e), true
}

func (n *node[K, V]) setCollision(e entry[K, V], hash uint64, shift uint, h Hasher[K]) (*node[K, V], bool) {
	cHash := rehashForSplit(collisionRepresentative(n.entries, h), hash, shift, h)
	if cHash != hash {
		return pushCollision(n, cHash, e, hash, shift), true
	}

	for i, old := range n.entries {
		if equalKeys(old.key, e.key, h) {
			return n.cloneWithEntry(i, e), false
		}
	}

	return n.cloneCollisionWithInsertedEntry(e), true
}

// collisionRepresentative returns the first self-equal entry in a collision
// leaf so rehashing recovers the leaf's stable 64-bit hash even if an earlier
// slot holds an irreflexive key (such as NaN). Only when every entry in the
// leaf is irreflexive does it fall back to entries[0].
func collisionRepresentative[K comparable, V any](entries []entry[K, V], h Hasher[K]) entry[K, V] {
	for _, e := range entries {
		if equalKeys(e.key, e.key, h) {
			return e
		}
	}
	return entries[0]
}

// pushCollision resolves an insert whose hash differs from a collision node's
// hash. The collision node moves down unchanged — shared, since nothing in it
// changes — along the fragments the two hashes still agree on, and e lands
// where they diverge. Because cHash != hash and both agree below shift, a
// diverging fragment exists at shift <= 60 and recursion terminates.
func pushCollision[K comparable, V any](collision *node[K, V], cHash uint64, e entry[K, V], hash uint64, shift uint) *node[K, V] {
	collisionBit := bitpos(fragment(cHash, shift))
	entryBit := bitpos(fragment(hash, shift))
	if collisionBit != entryBit {
		return newEntryAndChildNode(entryBit, e, collisionBit, collision)
	}
	child := pushCollision(collision, cHash, e, hash, shift+fragmentBits)
	return newSingleChildNode(collisionBit, child)
}

func (n *node[K, V]) delete(key K, hash uint64, shift uint, h Hasher[K]) (*node[K, V], entry[K, V], deleteState) {
	var zeroEntry entry[K, V]
	bit := bitpos(fragment(hash, shift))
	if n.dataMap&bit != 0 {
		idx := index(n.dataMap, bit)
		e := n.entries[idx]
		if !equalKeys(e.key, key, h) {
			return n, zeroEntry, delUnchanged
		}
		if len(n.children) == 0 {
			if len(n.entries) == 1 {
				return nil, zeroEntry, delEmpty
			}
			if shift > 0 && len(n.entries) == 2 {
				return nil, n.entries[1-idx], delCollapsed
			}
		}
		return n.cloneWithoutEntrySharedChildren(bit, idx), zeroEntry, delUpdated
	}

	if n.nodeMap&bit != 0 {
		idx := index(n.nodeMap, bit)
		child, lifted, state := n.children[idx].delete(key, hash, shift+fragmentBits, h)
		switch state {
		case delUnchanged:
			return n, zeroEntry, delUnchanged
		case delUpdated:
			return n.cloneWithChild(idx, child), zeroEntry, delUpdated
		case delCollapsed:
			if shift > 0 && len(n.entries) == 0 && len(n.children) == 1 {
				return nil, lifted, delCollapsed
			}
			return n.cloneWithChildReplacedByEntry(bit, idx, lifted), zeroEntry, delUpdated
		default:
			panic("hamt: delete produced empty child")
		}
	}

	if (n.dataMap | n.nodeMap) == 0 {
		return n.deleteCollision(key, hash, shift, h)
	}

	return n, zeroEntry, delUnchanged
}

func (n *node[K, V]) deleteCollision(key K, hash uint64, shift uint, h Hasher[K]) (*node[K, V], entry[K, V], deleteState) {
	var zeroEntry entry[K, V]
	for i, e := range n.entries {
		if !equalKeys(e.key, key, h) {
			continue
		}
		switch len(n.entries) {
		case 1:
			return nil, zeroEntry, delEmpty
		case 2:
			survivor := n.entries[1-i]
			if shift > 0 {
				return nil, survivor, delCollapsed
			}
			return newSingleNode(survivor, hash, 0), zeroEntry, delUpdated
		default:
			return n.cloneWithoutEntry(0, i), zeroEntry, delUpdated
		}
	}
	return n, zeroEntry, delUnchanged
}

func (n *node[K, V]) each(fn func(K, V) bool) bool {
	bitmap := n.dataMap | n.nodeMap
	if bitmap == 0 {
		for _, e := range n.entries {
			if !fn(e.key, e.value) {
				return false
			}
		}
		return true
	}

	// dataMap and nodeMap are disjoint, so each set bit of the union is
	// exactly one entry or one child, and ascending bit order visits both
	// compact slices sequentially.
	entryIdx := 0
	childIdx := 0
	for ; bitmap != 0; bitmap &= bitmap - 1 {
		bit := bitmap & -bitmap
		if n.dataMap&bit != 0 {
			e := n.entries[entryIdx]
			entryIdx++
			if !fn(e.key, e.value) {
				return false
			}
		} else {
			child := n.children[childIdx]
			childIdx++
			if !child.each(fn) {
				return false
			}
		}
	}
	return true
}

func (n *node[K, V]) cloneWithEntry(idx int, e entry[K, V]) *node[K, V] {
	if len(n.entries) == 1 && len(n.children) == 0 {
		s := new(struct {
			n node[K, V]
			e [1]entry[K, V]
		})
		s.e[0] = e
		s.n.dataMap = n.dataMap
		s.n.entries = s.e[:1:1]
		return &s.n
	}
	clone := allocNodeWithEntries(n.dataMap, n.nodeMap, n.children, len(n.entries))
	copy(clone.entries, n.entries)
	clone.entries[idx] = e
	return clone
}

func (n *node[K, V]) cloneWithInsertedEntry(bit uint32, e entry[K, V]) *node[K, V] {
	if len(n.entries) == 1 && len(n.children) == 0 {
		if bit < n.dataMap {
			return newPairNode(n.dataMap|bit, e, n.entries[0])
		}
		return newPairNode(n.dataMap|bit, n.entries[0], e)
	}
	idx := index(n.dataMap, bit)
	clone := allocNodeWithEntries(n.dataMap|bit, n.nodeMap, n.children, len(n.entries)+1)
	if idx > 0 {
		copy(clone.entries, n.entries[:idx])
	}
	clone.entries[idx] = e
	if idx < len(n.entries) {
		copy(clone.entries[idx+1:], n.entries[idx:])
	}
	return clone
}

func (n *node[K, V]) cloneCollisionWithInsertedEntry(e entry[K, V]) *node[K, V] {
	oldLen := len(n.entries)
	clone := allocNodeWithEntries[K, V](0, 0, nil, oldLen+1)
	copy(clone.entries, n.entries)
	clone.entries[oldLen] = e
	return clone
}

func (n *node[K, V]) cloneWithoutEntrySharedChildren(bit uint32, idx int) *node[K, V] {
	return n.cloneWithoutEntry(n.dataMap&^bit, idx)
}

func (n *node[K, V]) cloneWithoutEntry(newDataMap uint32, idx int) *node[K, V] {
	if len(n.entries) == 1 {
		return &node[K, V]{dataMap: newDataMap, nodeMap: n.nodeMap, children: n.children}
	}
	clone := allocNodeWithEntries(newDataMap, n.nodeMap, n.children, len(n.entries)-1)
	if idx > 0 {
		copy(clone.entries, n.entries[:idx])
	}
	if idx+1 < len(n.entries) {
		copy(clone.entries[idx:], n.entries[idx+1:])
	}
	return clone
}

func (n *node[K, V]) cloneWithChild(idx int, child *node[K, V]) *node[K, V] {
	if len(n.children) == 32 {
		s := new(struct {
			n node[K, V]
			c [32]*node[K, V]
		})
		s.c = *(*[32]*node[K, V])(n.children)
		s.c[idx] = child
		s.n.nodeMap = ^uint32(0)
		s.n.children = s.c[:32:32]
		return &s.n
	}
	if len(n.children) == 1 {
		s := new(struct {
			n node[K, V]
			c [1]*node[K, V]
		})
		s.c[0] = child
		s.n.dataMap = n.dataMap
		s.n.nodeMap = n.nodeMap
		s.n.entries = n.entries
		s.n.children = s.c[:1:1]
		return &s.n
	}
	clone := allocNodeWithChildren(n.dataMap, n.nodeMap, n.entries, len(n.children))
	copy(clone.children, n.children)
	clone.children[idx] = child
	return clone
}

func (n *node[K, V]) cloneWithEntryReplacedByChild(bit uint32, entryIdx int, child *node[K, V]) *node[K, V] {
	newDataMap := n.dataMap &^ bit
	newNodeMap := n.nodeMap | bit
	childIdx := index(n.nodeMap, bit)

	var remEntries []entry[K, V]
	if len(n.entries) > 1 {
		remEntries = make([]entry[K, V], len(n.entries)-1)
		if entryIdx > 0 {
			copy(remEntries, n.entries[:entryIdx])
		}
		if entryIdx+1 < len(n.entries) {
			copy(remEntries[entryIdx:], n.entries[entryIdx+1:])
		}
	}

	clone := allocNodeWithChildren(newDataMap, newNodeMap, remEntries, len(n.children)+1)
	if childIdx > 0 {
		copy(clone.children, n.children[:childIdx])
	}
	clone.children[childIdx] = child
	if childIdx < len(n.children) {
		copy(clone.children[childIdx+1:], n.children[childIdx:])
	}
	return clone
}

func (n *node[K, V]) cloneWithChildReplacedByEntry(bit uint32, childIdx int, e entry[K, V]) *node[K, V] {
	newNodeMap := n.nodeMap &^ bit
	newDataMap := n.dataMap | bit
	entryIdx := index(n.dataMap, bit)

	var remChildren []*node[K, V]
	if len(n.children) > 1 {
		remChildren = make([]*node[K, V], len(n.children)-1)
		if childIdx > 0 {
			copy(remChildren, n.children[:childIdx])
		}
		if childIdx+1 < len(n.children) {
			copy(remChildren[childIdx:], n.children[childIdx+1:])
		}
	}

	clone := allocNodeWithEntries(newDataMap, newNodeMap, remChildren, len(n.entries)+1)
	if entryIdx > 0 {
		copy(clone.entries, n.entries[:entryIdx])
	}
	clone.entries[entryIdx] = e
	if entryIdx < len(n.entries) {
		copy(clone.entries[entryIdx+1:], n.entries[entryIdx:])
	}
	return clone
}

// rehashForSplit recomputes the hash of a stored entry whose slot or collision
// bucket a new entry landed on, forcing the bits below shift to match the
// incoming hash. Those bits are the path both entries provably share, so for a
// stable hasher the splice is a no-op. A key whose hash is unstable (a
// NaN-containing key under the default hasher) may rehash to a value whose
// only disagreement with the incoming hash lies below shift; pinning the
// shared low bits guarantees the hashes are either identical (collision node)
// or diverge at some fragment >= shift. When splitting an inline entry at the
// final 4-bit level (shift == 60, so this helper receives shift == 65), Go's
// unsigned shift yields uint64(1)<<65 == 0 and low == ^uint64(0), pinning all
// 64 bits so mergeEntries terminates immediately in a collision leaf.
func rehashForSplit[K comparable, V any](old entry[K, V], hash uint64, shift uint, h Hasher[K]) uint64 {
	low := uint64(1)<<shift - 1
	return hashKey(old.key, h)&^low | hash&low
}

// mergeEntries builds the immutable subtree holding two entries that share the
// path down to shift. Equal hashes form a collision node; unequal hashes
// diverge at some fragment at shift <= 60, terminating recursion.
func mergeEntries[K comparable, V any](a entry[K, V], aHash uint64, b entry[K, V], bHash uint64, shift uint) *node[K, V] {
	if aHash == bHash {
		return newPairNode(0, a, b)
	}

	aBit := bitpos(fragment(aHash, shift))
	bBit := bitpos(fragment(bHash, shift))
	if aBit != bBit {
		if aBit < bBit {
			return newPairNode(aBit|bBit, a, b)
		}
		return newPairNode(aBit|bBit, b, a)
	}

	child := mergeEntries(a, aHash, b, bHash, shift+fragmentBits)
	return newSingleChildNode(aBit, child)
}

func fragment(hash uint64, shift uint) uint32 {
	return uint32(hash>>shift) & fragmentMask
}

func bitpos(fragment uint32) uint32 {
	return 1 << fragment
}

func index(bitmap, bit uint32) int {
	return bits.OnesCount32(bitmap & (bit - 1))
}
