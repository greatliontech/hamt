package hamt

import (
	"maps"
	"testing"
)

type fuzzBytesHasher struct{}

func (fuzzBytesHasher) Hash(s string) uint64 {
	// Deliberately narrow hash mixing low & high fragments to trigger splits,
	// deep prefixes, and full 64-bit collisions under fuzzing.
	if len(s) == 0 {
		return 0
	}
	h := uint64(s[0]&3) << 60
	if len(s) > 1 {
		h |= uint64(s[1] & 7)
	}
	return h
}

func (fuzzBytesHasher) Equal(a, b string) bool { return a == b }

func FuzzMapAndBuilderOps(f *testing.F) {
	f.Add([]byte{0, 1, 'a', 10, 1, 1, 'b', 20, 2, 1, 'a', 3, 0, 4, 1, 'c', 30, 5})
	f.Add([]byte{4, 2, 'x', 'y', 1, 4, 2, 'x', 'z', 2, 5, 2, 2, 'x', 'y'})
	f.Add([]byte{})

	f.Fuzz(func(t *testing.T, prog []byte) {
		useCustom := len(prog)%2 == 1
		var m0 Map[string, byte]
		if useCustom {
			m0 = NewWithHasher[string, byte](fuzzBytesHasher{})
		}

		type snap struct {
			m    Map[string, byte]
			want map[string]byte
		}
		snaps := []snap{{m: m0, want: map[string]byte{}}}
		var curB *Builder[string, byte]
		var bWant map[string]byte

		for i := 0; i < len(prog); {
			op := prog[i] % 7
			i++
			kLen := 0
			if i < len(prog) {
				kLen = int(prog[i] % 4)
				i++
			}
			if i+kLen > len(prog) {
				break
			}
			key := string(prog[i : i+kLen])
			i += kLen
			var val byte
			if i < len(prog) {
				val = prog[i]
				i++
			}

			cur := snaps[len(snaps)-1]
			switch op {
			case 0:
				nw := maps.Clone(cur.want)
				nw[key] = val
				nm := cur.m.Set(key, val)
				snaps = append(snaps, snap{m: nm, want: nw})
			case 1:
				nw := maps.Clone(cur.want)
				delete(nw, key)
				nm := cur.m.Delete(key)
				snaps = append(snaps, snap{m: nm, want: nw})
			case 2:
				got, ok := cur.m.Get(key)
				wv, wok := cur.want[key]
				if ok != wok || got != wv {
					t.Fatalf("Get(%q) = (%d, %v), want (%d, %v)", key, got, ok, wv, wok)
				}
			case 3:
				if curB == nil {
					curB = cur.m.Builder()
					bWant = maps.Clone(cur.want)
				}
				curB.Set(key, val)
				bWant[key] = val
			case 4:
				if curB == nil {
					if useCustom {
						curB = NewBuilderWithHasher[string, byte](fuzzBytesHasher{})
					} else {
						curB = NewBuilder[string, byte]()
					}
					bWant = map[string]byte{}
				}
				curB.Delete(key)
				delete(bWant, key)
			case 5:
				if curB != nil {
					if curB.Len() != len(bWant) {
						t.Fatalf("Builder.Len() = %d, want %d", curB.Len(), len(bWant))
					}
					bGot, bOK := curB.Get(key)
					bwVal, bwOK := bWant[key]
					if bOK != bwOK || bGot != bwVal {
						t.Fatalf("Builder.Get(%q) = (%d, %v), want (%d, %v)", key, bGot, bOK, bwVal, bwOK)
					}
					snaps = append(snaps, snap{m: curB.Map(), want: bWant})
					curB = nil
					bWant = nil
				}
			case 6:
				// Branch off the oldest snapshot.
				nw := maps.Clone(snaps[0].want)
				nw[key] = val
				snaps = append(snaps, snap{m: snaps[0].m.Set(key, val), want: nw})
			}
		}

		if curB != nil {
			snaps = append(snaps, snap{m: curB.Map(), want: bWant})
		}
		for idx, s := range snaps {
			if !mapsEqual(s.m, s.want) {
				t.Fatalf("snap %d diverged from reference map", idx)
			}
			if err := checkMap(s.m); err != nil {
				t.Fatalf("snap %d failed checkMap: %v", idx, err)
			}
		}
	})
}
