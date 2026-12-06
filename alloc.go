package hamt

import "unsafe"

// Co-allocated node slabs pack a 56-byte node[K, V] and its immutable slice
// backing array into a single heap object. Hot small sizes live in tiny
// functions within Go's inlining budget; larger arities delegate to cold
// helpers so callers inline the common path.

const maxCoallocEntryBytes = 64

func newSingleNode[K comparable, V any](e entry[K, V], hash uint64, shift uint) *node[K, V] {
	s := new(struct {
		n node[K, V]
		e [1]entry[K, V]
	})
	s.e[0] = e
	s.n.dataMap = bitpos(fragment(hash, shift))
	s.n.entries = s.e[:1:1]
	return &s.n
}

func newPairNode[K comparable, V any](dataMap uint32, e0, e1 entry[K, V]) *node[K, V] {
	s := new(struct {
		n node[K, V]
		e [2]entry[K, V]
	})
	s.e[0] = e0
	s.e[1] = e1
	s.n.dataMap = dataMap
	s.n.entries = s.e[:2:2]
	return &s.n
}

func newSingleChildNode[K comparable, V any](nodeMap uint32, child *node[K, V]) *node[K, V] {
	s := new(struct {
		n node[K, V]
		c [1]*node[K, V]
	})
	s.c[0] = child
	s.n.nodeMap = nodeMap
	s.n.children = s.c[:1:1]
	return &s.n
}

func newEntryAndChildNode[K comparable, V any](dataMap uint32, e entry[K, V], nodeMap uint32, child *node[K, V]) *node[K, V] {
	s := new(struct {
		n node[K, V]
		c [1]*node[K, V]
		e [1]entry[K, V]
	})
	s.c[0] = child
	s.e[0] = e
	s.n.dataMap = dataMap
	s.n.nodeMap = nodeMap
	s.n.entries = s.e[:1:1]
	s.n.children = s.c[:1:1]
	return &s.n
}

func allocNodeWithChildren[K comparable, V any](dataMap, nodeMap uint32, sharedEntries []entry[K, V], nChildren int) *node[K, V] {
	if nChildren == 32 {
		s := new(struct {
			n node[K, V]
			c [32]*node[K, V]
		})
		s.n.dataMap = dataMap
		s.n.nodeMap = nodeMap
		s.n.entries = sharedEntries
		s.n.children = s.c[:32:32]
		return &s.n
	}
	switch {
	case nChildren <= 2:
		if nChildren <= 1 {
			if nChildren <= 0 {
				return &node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: sharedEntries}
			}
			s := new(struct {
				n node[K, V]
				c [1]*node[K, V]
			})
			s.n.dataMap = dataMap
			s.n.nodeMap = nodeMap
			s.n.entries = sharedEntries
			s.n.children = s.c[:1:1]
			return &s.n
		}
		s := new(struct {
			n node[K, V]
			c [2]*node[K, V]
		})
		s.n.dataMap = dataMap
		s.n.nodeMap = nodeMap
		s.n.entries = sharedEntries
		s.n.children = s.c[:2:2]
		return &s.n
	case nChildren <= 4:
		s := new(struct {
			n node[K, V]
			c [4]*node[K, V]
		})
		s.n.dataMap = dataMap
		s.n.nodeMap = nodeMap
		s.n.entries = sharedEntries
		s.n.children = s.c[:nChildren:nChildren]
		return &s.n
	case nChildren <= 8:
		s := new(struct {
			n node[K, V]
			c [8]*node[K, V]
		})
		s.n.dataMap = dataMap
		s.n.nodeMap = nodeMap
		s.n.entries = sharedEntries
		s.n.children = s.c[:nChildren:nChildren]
		return &s.n
	default:
		return allocNodeWithChildrenLarge(dataMap, nodeMap, sharedEntries, nChildren)
	}
}

func allocNodeWithChildrenLarge[K comparable, V any](dataMap, nodeMap uint32, sharedEntries []entry[K, V], nChildren int) *node[K, V] {
	switch {
	case nChildren <= 12:
		s := new(struct {
			n node[K, V]
			c [12]*node[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: sharedEntries, children: s.c[:nChildren:nChildren]}
		return &s.n
	case nChildren <= 16:
		s := new(struct {
			n node[K, V]
			c [16]*node[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: sharedEntries, children: s.c[:nChildren:nChildren]}
		return &s.n
	case nChildren <= 20:
		s := new(struct {
			n node[K, V]
			c [20]*node[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: sharedEntries, children: s.c[:nChildren:nChildren]}
		return &s.n
	case nChildren <= 24:
		s := new(struct {
			n node[K, V]
			c [24]*node[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: sharedEntries, children: s.c[:nChildren:nChildren]}
		return &s.n
	default:
		s := new(struct {
			n node[K, V]
			c [32]*node[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: sharedEntries, children: s.c[:nChildren:nChildren]}
		return &s.n
	}
}

func allocNodeWithEntries[K comparable, V any](dataMap, nodeMap uint32, sharedChildren []*node[K, V], nEntries int) *node[K, V] {
	if nEntries <= 2 {
		if nEntries <= 1 {
			if nEntries <= 0 {
				return &node[K, V]{dataMap: dataMap, nodeMap: nodeMap, children: sharedChildren}
			}
			s := new(struct {
				n node[K, V]
				e [1]entry[K, V]
			})
			s.n.dataMap = dataMap
			s.n.nodeMap = nodeMap
			s.n.entries = s.e[:1:1]
			s.n.children = sharedChildren
			return &s.n
		}
		s := new(struct {
			n node[K, V]
			e [2]entry[K, V]
		})
		s.n.dataMap = dataMap
		s.n.nodeMap = nodeMap
		s.n.entries = s.e[:2:2]
		s.n.children = sharedChildren
		return &s.n
	}
	if unsafe.Sizeof(entry[K, V]{}) <= maxCoallocEntryBytes && nEntries <= 4 {
		s := new(struct {
			n node[K, V]
			e [4]entry[K, V]
		})
		s.n.dataMap = dataMap
		s.n.nodeMap = nodeMap
		s.n.entries = s.e[:nEntries:nEntries]
		s.n.children = sharedChildren
		return &s.n
	}
	return allocNodeWithEntriesLarge(dataMap, nodeMap, sharedChildren, nEntries)
}

func allocNodeWithEntriesLarge[K comparable, V any](dataMap, nodeMap uint32, sharedChildren []*node[K, V], nEntries int) *node[K, V] {
	if unsafe.Sizeof(entry[K, V]{}) > maxCoallocEntryBytes || nEntries > 32 {
		return &node[K, V]{
			dataMap:  dataMap,
			nodeMap:  nodeMap,
			entries:  make([]entry[K, V], nEntries),
			children: sharedChildren,
		}
	}
	switch {
	case nEntries <= 8:
		s := new(struct {
			n node[K, V]
			e [8]entry[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: s.e[:nEntries:nEntries], children: sharedChildren}
		return &s.n
	case nEntries <= 16:
		s := new(struct {
			n node[K, V]
			e [16]entry[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: s.e[:nEntries:nEntries], children: sharedChildren}
		return &s.n
	case nEntries <= 24:
		s := new(struct {
			n node[K, V]
			e [24]entry[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: s.e[:nEntries:nEntries], children: sharedChildren}
		return &s.n
	default:
		s := new(struct {
			n node[K, V]
			e [32]entry[K, V]
		})
		s.n = node[K, V]{dataMap: dataMap, nodeMap: nodeMap, entries: s.e[:nEntries:nEntries], children: sharedChildren}
		return &s.n
	}
}
