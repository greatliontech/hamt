package hamt

import "hash/maphash"

const (
	builderInlineOwned = 8
	builderSlabOwned   = 64
	builderInitCap     = 4
	builderMaxBranch   = 32

	ownedEntries  uint8 = 1 << 0
	ownedChildren uint8 = 1 << 1
	ownedBoth     uint8 = ownedEntries | ownedChildren
)

// Builder efficiently constructs or batch-updates an immutable Map.
//
// A Builder is not safe for concurrent use without external synchronization.
// Calling any method on a nil, zero-value, or invalidated Builder (including
// shallow copies made before calling Map) panics.
type Builder[K comparable, V any] struct {
	state *builderState[K, V]
}

type builderState[K comparable, V any] struct {
	root        *node[K, V]
	size        int
	hasher      Hasher[K]
	tracker     *ownedTracker[K, V]
	inlineNodes [builderInlineOwned]*node[K, V]
	inlineFlags [builderInlineOwned]uint8
	inlineLen   uint8
	shared      bool
	valid       bool
}

type ownedTracker[K comparable, V any] struct {
	m     map[*node[K, V]]uint8
	nodes [builderSlabOwned]*node[K, V]
	flags [builderSlabOwned]uint8
	len   uint8
}

// NewBuilder returns an empty builder keyed by language equality, matching New.
func NewBuilder[K comparable, V any]() *Builder[K, V] {
	return &Builder[K, V]{state: &builderState[K, V]{valid: true}}
}

// NewBuilderWithHasher returns an empty builder whose key identity is defined
// by hasher, matching NewWithHasher. It panics if hasher is nil.
func NewBuilderWithHasher[K comparable, V any](hasher Hasher[K]) *Builder[K, V] {
	if hasher == nil {
		panic("hamt: nil Hasher")
	}
	return &Builder[K, V]{state: &builderState[K, V]{hasher: hasher, valid: true}}
}

// Len returns the number of key/value pairs in the builder.
func (b *Builder[K, V]) Len() int {
	state := b.mustState()
	return state.size
}

// Get returns the value for key and whether key exists.
func (b *Builder[K, V]) Get(key K) (V, bool) {
	state := b.mustState()
	var zero V
	if state.root == nil {
		return zero, false
	}
	if state.hasher == nil {
		return state.root.getDefault(key, maphash.Comparable(defaultSeed, key))
	}
	return state.root.getCustom(key, state.hasher.Hash(key), state.hasher)
}

// Set associates key with value in the builder.
func (b *Builder[K, V]) Set(key K, value V) {
	state := b.mustState()
	var hash uint64
	if state.hasher == nil {
		hash = maphash.Comparable(defaultSeed, key)
	} else {
		hash = state.hasher.Hash(key)
	}
	e := entry[K, V]{key: key, value: value}
	if state.root == nil {
		state.root = newSingleNode(e, hash, 0)
		state.size = 1
		return
	}

	var added bool
	state.root, added = state.setMutable(state.root, e, hash, 0)
	if added {
		state.size++
	}
}

// Delete removes key from the builder.
func (b *Builder[K, V]) Delete(key K) {
	state := b.mustState()
	if state.root == nil {
		return
	}

	var hash uint64
	if state.hasher == nil {
		hash = maphash.Comparable(defaultSeed, key)
	} else {
		hash = state.hasher.Hash(key)
	}
	root, _, res := state.deleteMutable(state.root, key, hash, 0)
	switch res {
	case delUnchanged:
		return
	case delEmpty:
		state.root = nil
		state.size = 0
		clear(state.inlineNodes[:state.inlineLen])
		state.inlineLen = 0
		state.tracker = nil
		state.shared = false
	default:
		state.root = root
		state.size--
	}
}

// Map returns the built immutable Map in O(1) and invalidates the builder.
func (b *Builder[K, V]) Map() Map[K, V] {
	state := b.mustState()
	m := Map[K, V]{root: state.root, size: state.size, hasher: state.hasher}
	state.root = nil
	state.size = 0
	state.hasher = nil
	clear(state.inlineNodes[:state.inlineLen])
	state.inlineLen = 0
	state.tracker = nil
	state.shared = false
	state.valid = false
	b.state = nil
	return m
}

func (b *Builder[K, V]) mustState() *builderState[K, V] {
	if b == nil || b.state == nil || !b.state.valid {
		panic("hamt: uninitialized or invalidated Builder")
	}
	return b.state
}

func (s *builderState[K, V]) ownedFlags(n *node[K, V]) (uint8, bool) {
	if !s.shared {
		return ownedBoth, true
	}
	t := s.tracker
	if t == nil {
		for i := uint8(0); i < s.inlineLen; i++ {
			if s.inlineNodes[i] == n {
				return s.inlineFlags[i], true
			}
		}
		return 0, false
	}
	if t.m != nil {
		f, ok := t.m[n]
		return f, ok
	}
	for i := uint8(0); i < t.len; i++ {
		if t.nodes[i] == n {
			return t.flags[i], true
		}
	}
	return 0, false
}

func (s *builderState[K, V]) setOwnedFlags(n *node[K, V], flags uint8) {
	if !s.shared {
		return
	}
	t := s.tracker
	if t == nil {
		for i := uint8(0); i < s.inlineLen; i++ {
			if s.inlineNodes[i] == n {
				s.inlineFlags[i] = flags
				return
			}
		}
		if int(s.inlineLen) < len(s.inlineNodes) {
			s.inlineNodes[s.inlineLen] = n
			s.inlineFlags[s.inlineLen] = flags
			s.inlineLen++
			return
		}
		t = &ownedTracker[K, V]{len: builderInlineOwned + 1}
		copy(t.nodes[:builderInlineOwned], s.inlineNodes[:])
		copy(t.flags[:builderInlineOwned], s.inlineFlags[:])
		t.nodes[builderInlineOwned] = n
		t.flags[builderInlineOwned] = flags
		clear(s.inlineNodes[:])
		s.inlineLen = 0
		s.tracker = t
		return
	}
	if t.m != nil {
		t.m[n] = flags
		return
	}
	for i := uint8(0); i < t.len; i++ {
		if t.nodes[i] == n {
			t.flags[i] = flags
			return
		}
	}
	if int(t.len) < len(t.nodes) {
		t.nodes[t.len] = n
		t.flags[t.len] = flags
		t.len++
		return
	}
	t.m = make(map[*node[K, V]]uint8, builderSlabOwned*2)
	for i := range t.nodes {
		t.m[t.nodes[i]] = t.flags[i]
	}
	clear(t.nodes[:])
	t.len = 0
	t.m[n] = flags
}

// ensureChildrenOnly returns a builder-owned node whose children slice is
// owned and mutable (same length as n.children), leaving n.entries shared
// until an entry mutation actually touches it.
func (s *builderState[K, V]) ensureChildrenOnly(n *node[K, V]) *node[K, V] {
	flags, ok := s.ownedFlags(n)
	if ok && flags&ownedChildren != 0 {
		return n
	}
	if ok {
		// Node struct is already owned, but children slice is still shared.
		if len(n.children) > 0 {
			cp := make([]*node[K, V], len(n.children))
			copy(cp, n.children)
			n.children = cp
		}
		s.setOwnedFlags(n, flags|ownedChildren)
		return n
	}
	if len(n.children) == 32 {
		slab := new(struct {
			n node[K, V]
			c [32]*node[K, V]
		})
		slab.c = *(*[32]*node[K, V])(n.children)
		slab.n.nodeMap = ^uint32(0)
		slab.n.children = slab.c[:32:32]
		s.setOwnedFlags(&slab.n, ownedBoth)
		return &slab.n
	}
	clone := allocNodeWithChildren(n.dataMap, n.nodeMap, n.entries, len(n.children))
	copy(clone.children, n.children)
	s.setOwnedFlags(clone, ownedChildren)
	return clone
}

// ensureEntriesOnly returns a builder-owned node whose entries slice is owned
// and mutable, leaving n.children shared until a child mutation touches it.
func (s *builderState[K, V]) ensureEntriesOnly(n *node[K, V]) *node[K, V] {
	flags, ok := s.ownedFlags(n)
	if ok && flags&ownedEntries != 0 {
		return n
	}
	if ok {
		if len(n.entries) > 0 {
			cp := make([]entry[K, V], len(n.entries))
			copy(cp, n.entries)
			n.entries = cp
		}
		s.setOwnedFlags(n, flags|ownedEntries)
		return n
	}
	clone := allocNodeWithEntries(n.dataMap, n.nodeMap, n.children, len(n.entries))
	copy(clone.entries, n.entries)
	s.setOwnedFlags(clone, ownedEntries)
	return clone
}

// ensureBothMutable ensures the node and both of its slices are builder-owned
// (used when structural transitions mutate both entries and children), sizing
// any newly cloned slice to accommodate entriesExtra / childrenExtra growth.
func (s *builderState[K, V]) ensureBothMutable(n *node[K, V], entriesExtra, childrenExtra int) *node[K, V] {
	flags, ok := s.ownedFlags(n)
	if ok && flags == ownedBoth {
		return n
	}
	entriesCap := min(builderMaxBranch, max(len(n.entries), max(builderInitCap, len(n.entries)+entriesExtra)))
	childrenCap := min(builderMaxBranch, max(len(n.children), max(builderInitCap, len(n.children)+childrenExtra)))
	if !ok {
		clone := &node[K, V]{dataMap: n.dataMap, nodeMap: n.nodeMap}
		if len(n.entries) > 0 || entriesExtra > 0 {
			clone.entries = make([]entry[K, V], len(n.entries), entriesCap)
			copy(clone.entries, n.entries)
		}
		if len(n.children) > 0 || childrenExtra > 0 {
			clone.children = make([]*node[K, V], len(n.children), childrenCap)
			copy(clone.children, n.children)
		}
		s.setOwnedFlags(clone, ownedBoth)
		return clone
	}
	if flags&ownedEntries == 0 && (len(n.entries) > 0 || entriesExtra > 0) {
		cp := make([]entry[K, V], len(n.entries), entriesCap)
		copy(cp, n.entries)
		n.entries = cp
	}
	if flags&ownedChildren == 0 && (len(n.children) > 0 || childrenExtra > 0) {
		cp := make([]*node[K, V], len(n.children), childrenCap)
		copy(cp, n.children)
		n.children = cp
	}
	s.setOwnedFlags(n, ownedBoth)
	return n
}

func (s *builderState[K, V]) insertEntryCOW(n *node[K, V], setBit uint32, idx int, e entry[K, V], maxCap int) *node[K, V] {
	flags, ok := s.ownedFlags(n)
	if ok && flags&ownedEntries != 0 {
		n.dataMap |= setBit
		n.entries = insertEntryMutable(n.entries, idx, e, maxCap)
		return n
	}
	oldLen := len(n.entries)
	newCap := max(builderInitCap, (oldLen+1)*2)
	if maxCap > 0 && newCap > maxCap {
		newCap = maxCap
	}
	next := make([]entry[K, V], oldLen+1, newCap)
	copy(next, n.entries[:idx])
	next[idx] = e
	copy(next[idx+1:], n.entries[idx:])
	if ok {
		n.dataMap |= setBit
		n.entries = next
		s.setOwnedFlags(n, flags|ownedEntries)
		return n
	}
	clone := &node[K, V]{
		dataMap:  n.dataMap | setBit,
		nodeMap:  n.nodeMap,
		entries:  next,
		children: n.children,
	}
	s.setOwnedFlags(clone, ownedEntries)
	return clone
}

func (s *builderState[K, V]) removeEntryCOW(n *node[K, V], clearBit uint32, idx int) *node[K, V] {
	flags, ok := s.ownedFlags(n)
	if ok && flags&ownedEntries != 0 {
		n.dataMap &^= clearBit
		n.entries = removeEntryMutable(n.entries, idx)
		return n
	}
	var next []entry[K, V]
	if len(n.entries) > 1 {
		next = make([]entry[K, V], len(n.entries)-1)
		copy(next, n.entries[:idx])
		copy(next[idx:], n.entries[idx+1:])
	}
	if ok {
		n.dataMap &^= clearBit
		n.entries = next
		s.setOwnedFlags(n, flags|ownedEntries)
		return n
	}
	clone := &node[K, V]{
		dataMap:  n.dataMap &^ clearBit,
		nodeMap:  n.nodeMap,
		entries:  next,
		children: n.children,
	}
	s.setOwnedFlags(clone, ownedEntries)
	return clone
}

func (s *builderState[K, V]) setMutable(n *node[K, V], e entry[K, V], hash uint64, shift uint) (*node[K, V], bool) {
	bit := bitpos(fragment(hash, shift))
	if n.dataMap&bit != 0 {
		idx := index(n.dataMap, bit)
		old := n.entries[idx]
		if equalKeys(old.key, e.key, s.hasher) {
			n = s.ensureEntriesOnly(n)
			n.entries[idx] = e
			return n, false
		}

		child := s.mergeEntriesMutable(old, rehashForSplit(old, hash, shift+fragmentBits, s.hasher), e, hash, shift+fragmentBits)
		n = s.ensureBothMutable(n, 0, 1)
		n.dataMap &^= bit
		n.entries = removeEntryMutable(n.entries, idx)
		childIdx := index(n.nodeMap, bit)
		n.nodeMap |= bit
		n.children = insertChildMutable(n.children, childIdx, child)
		return n, true
	}

	if n.nodeMap&bit != 0 {
		idx := index(n.nodeMap, bit)
		child, added := s.setMutable(n.children[idx], e, hash, shift+fragmentBits)
		n = s.ensureChildrenOnly(n)
		n.children[idx] = child
		return n, added
	}

	if (n.dataMap | n.nodeMap) == 0 {
		return s.setCollisionMutable(n, e, hash, shift)
	}

	return s.insertEntryCOW(n, bit, index(n.dataMap, bit), e, builderMaxBranch), true
}

func (s *builderState[K, V]) setCollisionMutable(n *node[K, V], e entry[K, V], hash uint64, shift uint) (*node[K, V], bool) {
	cHash := rehashForSplit(collisionRepresentative(n.entries, s.hasher), hash, shift, s.hasher)
	if cHash != hash {
		return s.pushCollisionMutable(n, cHash, e, hash, shift), true
	}

	for i, old := range n.entries {
		if equalKeys(old.key, e.key, s.hasher) {
			n = s.ensureEntriesOnly(n)
			n.entries[i] = e
			return n, false
		}
	}

	return s.insertEntryCOW(n, 0, len(n.entries), e, 0), true
}

func (s *builderState[K, V]) pushCollisionMutable(collision *node[K, V], cHash uint64, e entry[K, V], hash uint64, shift uint) *node[K, V] {
	collisionBit := bitpos(fragment(cHash, shift))
	entryBit := bitpos(fragment(hash, shift))
	if collisionBit != entryBit {
		entries := make([]entry[K, V], 1, builderInitCap)
		entries[0] = e
		children := make([]*node[K, V], 1, builderInitCap)
		children[0] = collision
		out := &node[K, V]{
			dataMap:  entryBit,
			nodeMap:  collisionBit,
			entries:  entries,
			children: children,
		}
		s.setOwnedFlags(out, ownedBoth)
		return out
	}
	child := s.pushCollisionMutable(collision, cHash, e, hash, shift+fragmentBits)
	children := make([]*node[K, V], 1, builderInitCap)
	children[0] = child
	out := &node[K, V]{nodeMap: collisionBit, children: children}
	s.setOwnedFlags(out, ownedBoth)
	return out
}

func (s *builderState[K, V]) mergeEntriesMutable(a entry[K, V], aHash uint64, b entry[K, V], bHash uint64, shift uint) *node[K, V] {
	if aHash == bHash {
		entries := make([]entry[K, V], 2, builderInitCap)
		entries[0] = a
		entries[1] = b
		out := &node[K, V]{entries: entries}
		s.setOwnedFlags(out, ownedBoth)
		return out
	}

	aBit := bitpos(fragment(aHash, shift))
	bBit := bitpos(fragment(bHash, shift))
	if aBit != bBit {
		entries := make([]entry[K, V], 2, builderInitCap)
		if aBit < bBit {
			entries[0], entries[1] = a, b
		} else {
			entries[0], entries[1] = b, a
		}
		out := &node[K, V]{dataMap: aBit | bBit, entries: entries}
		s.setOwnedFlags(out, ownedBoth)
		return out
	}

	child := s.mergeEntriesMutable(a, aHash, b, bHash, shift+fragmentBits)
	children := make([]*node[K, V], 1, builderInitCap)
	children[0] = child
	out := &node[K, V]{nodeMap: aBit, children: children}
	s.setOwnedFlags(out, ownedBoth)
	return out
}

func (s *builderState[K, V]) deleteMutable(n *node[K, V], key K, hash uint64, shift uint) (*node[K, V], entry[K, V], deleteState) {
	var zeroEntry entry[K, V]
	bit := bitpos(fragment(hash, shift))
	if n.dataMap&bit != 0 {
		idx := index(n.dataMap, bit)
		e := n.entries[idx]
		if !equalKeys(e.key, key, s.hasher) {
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
		return s.removeEntryCOW(n, bit, idx), zeroEntry, delUpdated
	}

	if n.nodeMap&bit != 0 {
		idx := index(n.nodeMap, bit)
		child, lifted, res := s.deleteMutable(n.children[idx], key, hash, shift+fragmentBits)
		switch res {
		case delUnchanged:
			return n, zeroEntry, delUnchanged
		case delUpdated:
			n = s.ensureChildrenOnly(n)
			n.children[idx] = child
			return n, zeroEntry, delUpdated
		case delCollapsed:
			if shift > 0 && len(n.entries) == 0 && len(n.children) == 1 {
				return nil, lifted, delCollapsed
			}
			n = s.ensureBothMutable(n, 1, 0)
			n.nodeMap &^= bit
			n.children = removeChildMutable(n.children, idx)
			entryIdx := index(n.dataMap, bit)
			n.dataMap |= bit
			n.entries = insertEntryMutable(n.entries, entryIdx, lifted, builderMaxBranch)
			return n, zeroEntry, delUpdated
		default:
			panic("hamt: delete produced empty child")
		}
	}

	if (n.dataMap | n.nodeMap) == 0 {
		return s.deleteCollisionMutable(n, key, hash, shift)
	}

	return n, zeroEntry, delUnchanged
}

func (s *builderState[K, V]) deleteCollisionMutable(n *node[K, V], key K, hash uint64, shift uint) (*node[K, V], entry[K, V], deleteState) {
	var zeroEntry entry[K, V]
	for i, e := range n.entries {
		if !equalKeys(e.key, key, s.hasher) {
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
			entries := make([]entry[K, V], 1, builderInitCap)
			entries[0] = survivor
			out := &node[K, V]{dataMap: bitpos(fragment(hash, 0)), entries: entries}
			s.setOwnedFlags(out, ownedBoth)
			return out, zeroEntry, delUpdated
		default:
			return s.removeEntryCOW(n, 0, i), zeroEntry, delUpdated
		}
	}
	return n, zeroEntry, delUnchanged
}

func insertEntryMutable[K comparable, V any](entries []entry[K, V], idx int, e entry[K, V], maxCap int) []entry[K, V] {
	n := len(entries)
	if n < cap(entries) {
		entries = entries[:n+1]
		copy(entries[idx+1:], entries[idx:n])
		entries[idx] = e
		return entries
	}
	newCap := max(builderInitCap, cap(entries)*2)
	if maxCap > 0 && newCap > maxCap {
		newCap = maxCap
	}
	next := make([]entry[K, V], n+1, newCap)
	copy(next, entries[:idx])
	next[idx] = e
	copy(next[idx+1:], entries[idx:])
	clear(entries)
	return next
}

func removeEntryMutable[K comparable, V any](entries []entry[K, V], idx int) []entry[K, V] {
	last := len(entries) - 1
	if last == 0 {
		clear(entries)
		return nil
	}
	copy(entries[idx:], entries[idx+1:])
	var zero entry[K, V]
	entries[last] = zero
	return entries[:last]
}

func insertChildMutable[K comparable, V any](children []*node[K, V], idx int, child *node[K, V]) []*node[K, V] {
	n := len(children)
	if n < cap(children) {
		children = children[:n+1]
		copy(children[idx+1:], children[idx:n])
		children[idx] = child
		return children
	}
	newCap := min(builderMaxBranch, max(builderInitCap, cap(children)*2))
	next := make([]*node[K, V], n+1, newCap)
	copy(next, children[:idx])
	next[idx] = child
	copy(next[idx+1:], children[idx:])
	clear(children)
	return next
}

func removeChildMutable[K comparable, V any](children []*node[K, V], idx int) []*node[K, V] {
	last := len(children) - 1
	if last == 0 {
		clear(children)
		return nil
	}
	copy(children[idx:], children[idx+1:])
	children[last] = nil
	return children[:last]
}
