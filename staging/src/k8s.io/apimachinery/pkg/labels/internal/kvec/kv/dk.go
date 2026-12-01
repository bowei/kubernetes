/*
Copyright The Kubernetes Authors.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package kv

import (
	"slices"

	"k8s.io/apimachinery/pkg/labels/internal/kvec/fnv"
	"k8s.io/apimachinery/pkg/labels/internal/kvec/sig"
)

// NewDK creates a new DK from an iterator over the keys.
//
//   - bitWidth is the width of the signature, rounded up as NewSignature
//     describes. Use DK.BitWidth to recover the width actually allocated, and
//     size it against the number of keys: a signature the keys fill up sets
//     every bit and stops rejecting anything.
//   - Keys are assumed to be unique, constructor does not dedupe.
//   - cap is an optional capacity hint to avoid slice reallocations. This should
//     be the number of keys.
func NewDK(bitWidth uint, itr func(yield func(k string) bool), cap int) *DK {
	var dk DK

	dk.ksig = *sig.NewSignature(bitWidth)
	dk.ks = make([]kelem, 0, cap)
	for k := range itr {
		dk.ks = append(dk.ks, makeK(k))
	}
	slices.SortFunc(dk.ks, kCmp)

	for _, e := range dk.ks {
		dk.ksig.Set(e.khash)
	}
	return &dk
}

// DK is K with a per-instance signature width: the same set-of-keys structure
// and the same operations, over a sig.Signature rather than a sig.Fixed128. The
// width is chosen at construction instead of compile time, which buys
// selectivity on key sets too large for 128 bits, at the cost of an allocation
// per DK and a signature loop the compiler cannot unroll. Prefer K where 128
// bits is enough.
//
// Only DKs of equal width can be compared; see Contains.
//
// The zero DK is not usable: its signature has width zero, and every operation
// below folds a hash onto it. Construct with NewDK.
type DK struct {
	ksig sig.Signature

	// ks are sorted by hash order.
	ks []kelem
}

// Len is the number of keys.
func (s *DK) Len() int { return len(s.ks) }

// BitWidth is the width of the signature, after the rounding NewSignature
// applies. Contains requires both sides to agree on this value.
func (s *DK) BitWidth() uint { return s.ksig.BitWidth() }

// Equal returns whether the two hold the same keys. DKs of different widths are
// never equal, as their signatures cannot be compared.
func (s *DK) Equal(other *DK) bool {
	if !s.ksig.Equal(&other.ksig) {
		return false
	}
	if len(s.ks) != len(other.ks) {
		return false
	}
	for i := range s.ks {
		if s.ks[i].khash != other.ks[i].khash {
			return false
		}
		if s.ks[i].k != other.ks[i].k {
			return false
		}
	}
	return true
}

// Contains returns whether every key in other is also in s.
//
// Panics if the two have different widths: the signature gate below has no
// answer that preserves its one-sided guarantee across widths, and the mismatch
// is a construction error rather than a property of the keys.
func (s *DK) Contains(other *DK) bool {
	// Bits of other's signature that are missing from s's. Any such bit proves
	// that other holds a key that s cannot hold, so other can be rejected
	// without looking at any element. The converse does not hold: the signature
	// is an approximation, so passing proves nothing. DKV gets a second,
	// independent go at this rejection from its kvsig; there is only the one
	// signature here.
	if !s.ksig.Contains(&other.ksig) {
		return false
	}
	if len(other.ks) > len(s.ks) {
		return false
	}

	// Both sides are sorted by kCmp, so a single merge pass suffices.
	i, j := 0, 0
	// skipped counts the keys of s passed over in a row for the key of other
	// currently being placed. A short run is cheaper to walk than to search, so
	// the merge runs as it stands until a run proves s is much the larger side,
	// at which point searching takes over; that is the case where the walk
	// would otherwise cost a comparison per key of s.
	skipped := 0
	for j < len(other.ks) {
		if len(other.ks)-j > len(s.ks)-i {
			// More keys remain in other than in s.
			return false
		}
		switch c := kCmp(s.ks[i], other.ks[j]); {
		case c < 0:
			// s.ks[i] sorts first, so it is a key other does not have.
			i++
			skipped++
			if skipped == gallopAfter {
				// The run is long enough that searching out the rest of it
				// beats walking it. This is checked here rather than at the top
				// of the loop so that a merge of two similar sets, which never
				// builds a run this long, does not pay for the test at all.
				off, found := slices.BinarySearchFunc(s.ks[i:], other.ks[j], kCmp)
				if !found {
					// other.ks[j] holds a key that does not appear in s.
					return false
				}
				// s.ks[i] now matches, and the next pass makes the comparison
				// again to land on the advance below.
				i += off
				skipped = 0
			}
			continue
		case c > 0:
			// other.ks[j] holds a key that does not appear in s.
			return false
		}
		i++
		j++
		skipped = 0
	}
	return true
}

// Intersects returns whether any key of other is also a key of s. An empty set
// intersects nothing, so either side being empty is false.
//
// Panics if the two have different widths, for the reason Contains does.
func (s *DK) Intersects(other *DK) bool {
	// Bits set in both signatures. No such bit proves that no key can be held by
	// both, so the pair can be rejected without looking at any element. The
	// converse does not hold: the signature is an approximation, so passing
	// proves nothing. This is Contains' gate turned around; there the rejection
	// comes from a bit of other's that s lacks, here from the two sharing none
	// at all.
	if !s.ksig.Intersects(&other.ksig) {
		return false
	}

	// Both sides are sorted by kCmp, so a single merge pass suffices. Unlike
	// Contains there is no length precondition to check: neither side being the
	// larger says anything about whether they meet.
	i, j := 0, 0
	// iSkipped and jSkipped count the keys passed over in a row on each side.
	// Contains needs only the one counter, as a key of other that s lacks ends
	// the walk there; here either side can run ahead, so each gets its own. A
	// short run is cheaper to walk than to search, so the merge runs as it
	// stands until a run proves one side is much the larger, at which point
	// searching takes over.
	iSkipped, jSkipped := 0, 0
	for i < len(s.ks) && j < len(other.ks) {
		switch c := kCmp(s.ks[i], other.ks[j]); {
		case c < 0:
			// s.ks[i] sorts first, so it is a key other does not have.
			i++
			iSkipped++
			jSkipped = 0
			if iSkipped == gallopAfter {
				// The run is long enough that searching out the rest of it beats
				// walking it. Where Contains treats a failed search as proof of
				// a missing key, here it is only a jump: everything before the
				// insertion point sorts ahead of other.ks[j] and so cannot match
				// it, and the next pass advances j instead.
				off, _ := slices.BinarySearchFunc(s.ks[i:], other.ks[j], kCmp)
				i += off
				iSkipped = 0
			}
		case c > 0:
			// other.ks[j] sorts first, so it is a key s does not have.
			j++
			jSkipped++
			iSkipped = 0
			if jSkipped == gallopAfter {
				off, _ := slices.BinarySearchFunc(other.ks[j:], s.ks[i], kCmp)
				j += off
				jSkipped = 0
			}
		default:
			// Same key on both sides.
			return true
		}
	}
	return false
}

// Union returns a new DK holding every key of s and every key of other. Neither
// side is modified. The result has the width of s.
//
// Panics if the two have different widths: a key folds onto a different bit
// under a different width, so there is no signature the merged keys could share.
func (s *DK) Union(other *DK) *DK {
	var out DK

	// A fresh signature rather than a copy of s's: a Signature holds its bits in
	// a slice, so assigning one shares the words with the original and the or
	// below would write through to s.
	out.ksig = *sig.NewSignature(s.BitWidth())
	// The union's key set is the union of the two, and a bit is set exactly when
	// some key lands on it, so or-ing the signatures is exact -- no weaker than
	// building one from the merged keys below, and a word of work rather than a
	// key's. This is also what rejects a mismatched width, before any key is
	// looked at.
	out.ksig.Or(&s.ksig)
	out.ksig.Or(&other.ksig)

	// The overlap is counted twice, which over-allocates by however much the two
	// share. That is the same trade NewDK makes with its cap hint: one
	// allocation, sized once, rather than a counting pass to size it exactly.
	out.ks = make([]kelem, 0, len(s.ks)+len(other.ks))

	// Both sides are sorted by kCmp, so a single merge pass emits the result in
	// order. Unlike Contains there is nothing to gain from galloping over a run:
	// every key skipped there is a key copied here, so a search saves no work.
	i, j := 0, 0
	for i < len(s.ks) && j < len(other.ks) {
		switch c := kCmp(s.ks[i], other.ks[j]); {
		case c < 0:
			out.ks = append(out.ks, s.ks[i])
			i++
		case c > 0:
			out.ks = append(out.ks, other.ks[j])
			j++
		default:
			// The same key on both sides. kCmp is a total order over distinct
			// keys, so this is the only way a key can be emitted twice, and
			// taking one of the two elements is all the deduping needed.
			out.ks = append(out.ks, s.ks[i])
			i++
			j++
		}
	}
	// Whichever side is left is already sorted and holds nothing the other could
	// have matched, so it copies in whole.
	out.ks = append(out.ks, s.ks[i:]...)
	out.ks = append(out.ks, other.ks[j:]...)

	return &out
}

// ContainsKeys returns whether s holds every one of the given keys. No keys is
// vacuously true. Duplicate keys are allowed and are checked more than once.
func (s *DK) ContainsKeys(keys ...string) bool {
	for _, key := range keys {
		if !s.Has(key) {
			return false
		}
	}
	return true
}

// Has returns whether s holds the given key.
func (s *DK) Has(key string) bool {
	probe := makeK(key)

	// The key's bit is missing from the signature, so s does not hold it.
	if !s.ksig.Has(probe.khash) {
		return false
	}

	_, found := slices.BinarySearchFunc(s.ks, probe, kCmp)
	return found
}

// Hash is a hash representation of the keys. Equal DKs hash equal. The converse
// does not hold: 64 bits cannot separate every pair of distinct contents. The
// signature width is not folded in, so a DK and a K over the same keys hash
// alike.
func (s *DK) Hash() uint64 {
	hash := fnv.OffsetBasis64
	for _, e := range s.ks {
		// khash is a fixed eight bytes and so delimits itself. DKV
		// length-prefixes its values because their bytes would otherwise run
		// into the next pair; nothing of variable width reaches this fold.
		hash = fnv.AddWord64(hash, e.khash)
	}
	return hash
}

// Comparable is a representation of the keys that can be used as a Go map key.
// It separates every pair of distinct key sets, where Hash folds to 64 bits and
// so must collide somewhere.
//
// The signature width is not encoded, so a DK and a K over the same keys hash
// alike and compare alike. Two DKs of different widths do too, which Equal does
// not: it rejects them outright, having no way to compare their signatures.
// Reading Comparable as the contents alone -- which is what a map key wants --
// is the same choice Hash makes, and the two agree with Equal wherever Equal
// considers a pair comparable at all. See MapKey for the encoding and its caveat
// on repeated keys.
func (s *DK) Comparable() MapKey { return kMapKey(s.ks) }
