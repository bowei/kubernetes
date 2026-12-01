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

// NewDKV creates a new DKV from an iterator over the keys and values.
//
//   - bitWidth is the width of both signatures, rounded up as NewSignature
//     describes. Use DKV.BitWidth to recover the width actually allocated, and
//     size it against the number of pairs: a signature the pairs fill up sets
//     every bit and stops rejecting anything.
//   - Keys are assumed to be unique, constructor does not dedupe.
//   - cap is an optional capacity hint to avoid slice reallocations. This should
//     be the number of key,value pairs.
func NewDKV(bitWidth uint, itr func(yield func(k, v string) bool), cap int) *DKV {
	var dkv DKV

	dkv.ksig = *sig.NewSignature(bitWidth)
	dkv.kvsig = *sig.NewSignature(bitWidth)
	dkv.kvs = make([]kv, 0, cap)
	for k, v := range itr {
		dkv.kvs = append(dkv.kvs, makeKV(k, v))
	}
	slices.SortFunc(dkv.kvs, kvCmp)

	for _, e := range dkv.kvs {
		dkv.ksig.Set(e.khash)
		dkv.kvsig.Set(e.kvhash())
	}
	return &dkv
}

// DKV is KV with a per-instance signature width: the same key/value structure
// and the same operations, over sig.Signatures rather than sig.Fixed128s. The
// width is chosen at construction instead of compile time, which buys
// selectivity on pair sets too large for 128 bits, at the cost of two
// allocations per DKV and signature loops the compiler cannot unroll. Prefer KV
// where 128 bits is enough.
//
// Only DKVs of equal width can be compared; see Contains.
//
// The zero DKV is not usable: its signatures have width zero, and every
// operation below folds a hash onto them. Construct with NewDKV.
type DKV struct {
	ksig  sig.Signature
	kvsig sig.Signature

	// kvs are sorted by hash order.
	kvs []kv
}

// Len is the number of key/value pairs.
func (s *DKV) Len() int { return len(s.kvs) }

// BitWidth is the width of the signatures, after the rounding NewSignature
// applies. Contains requires both sides to agree on this value.
func (s *DKV) BitWidth() uint { return s.ksig.BitWidth() }

// Equal returns whether the two hold the same pairs. DKVs of different widths
// are never equal, as their signatures cannot be compared.
func (s *DKV) Equal(other *DKV) bool {
	if !s.kvsig.Equal(&other.kvsig) {
		return false
	}
	if len(s.kvs) != len(other.kvs) {
		return false
	}
	for i := range s.kvs {
		if s.kvs[i].khash != other.kvs[i].khash {
			return false
		}
		if s.kvs[i].k != other.kvs[i].k {
			return false
		}
		if s.kvs[i].v != other.kvs[i].v {
			return false
		}
	}
	return true
}

// Contains returns whether every key-value pair in other is also in s.
//
// Panics if the two have different widths: the signature gates below have no
// answer that preserves their one-sided guarantee across widths, and the
// mismatch is a construction error rather than a property of the pairs.
func (s *DKV) Contains(other *DKV) bool {
	// Bits of other's signatures that are missing from s's. Any such bit proves
	// that other holds a pair (or a key) that s cannot hold, so other can be
	// rejected without looking at any element. The converse does not hold: the
	// signatures are approximations, so passing proves nothing.
	if !s.kvsig.Contains(&other.kvsig) {
		return false
	}
	// Not implied by the kvsig check above: khash and kvhash fold different
	// hashes into the same width, so a key other holds and s lacks can collide
	// in one and not the other. This gate only sees that case (a shared key
	// with a different value leaves ksig alone), but it is a second independent
	// chance to reject it.
	if !s.ksig.Contains(&other.ksig) {
		return false
	}
	if len(other.kvs) > len(s.kvs) {
		return false
	}

	// Both sides are sorted by kvCmp, so a single merge pass suffices.
	i, j := 0, 0
	// skipped counts the pairs of s passed over in a row for the pair of other
	// currently being placed. A short run is cheaper to walk than to search, so
	// the merge runs as it stands until a run proves s is much the larger side,
	// at which point searching takes over; that is the case where the walk
	// would otherwise cost a comparison per pair of s.
	skipped := 0
	for j < len(other.kvs) {
		if len(other.kvs)-j > len(s.kvs)-i {
			// More pairs remain in other than in s.
			return false
		}
		switch c := kvCmp(s.kvs[i], other.kvs[j]); {
		case c < 0:
			// s.kvs[i] sorts first, so it is a key other does not have.
			i++
			skipped++
			if skipped == gallopAfter {
				// The run is long enough that searching out the rest of it
				// beats walking it. This is checked here rather than at the top
				// of the loop so that a merge of two similar sets, which never
				// builds a run this long, does not pay for the test at all.
				off, found := slices.BinarySearchFunc(s.kvs[i:], other.kvs[j], kvCmp)
				if !found {
					// other.kvs[j] holds a key that does not appear in s.
					return false
				}
				// s.kvs[i] now matches, and the next pass makes the comparison
				// again to land on the value check below.
				i += off
				skipped = 0
			}
			continue
		case c > 0:
			// other.kvs[j] holds a key that does not appear in s.
			return false
		}
		if s.kvs[i].v != other.kvs[j].v {
			// Same key, different value.
			return false
		}
		i++
		j++
		skipped = 0
	}
	return true
}

// Intersects returns whether any key-value pair of other is also a pair of s. A
// key held by both with different values does not count. An empty set intersects
// nothing, so either side being empty is false.
//
// Panics if the two have different widths, for the reason Contains does.
func (s *DKV) Intersects(other *DKV) bool {
	// Bits set in both signatures. No such bit proves that no pair (or no key)
	// can be held by both, so the pair of sets can be rejected without looking
	// at any element. The converse does not hold: the signatures are
	// approximations, so passing proves nothing. This is Contains' gate turned
	// around; there the rejection comes from a bit of other's that s lacks, here
	// from the two sharing none at all.
	if !s.kvsig.Intersects(&other.kvsig) {
		return false
	}
	// Not implied by the kvsig check above: khash and kvhash fold different
	// hashes into the same width, so two sets that share no key can still
	// collide in one and not the other. Sharing no key is the stronger fact of
	// the two: it rules out a shared pair outright.
	if !s.ksig.Intersects(&other.ksig) {
		return false
	}

	// Both sides are sorted by kvCmp, so a single merge pass suffices. Unlike
	// Contains there is no length precondition to check: neither side being the
	// larger says anything about whether they meet.
	i, j := 0, 0
	// iSkipped and jSkipped count the pairs passed over in a row on each side.
	// Contains needs only the one counter, as a pair of other that s lacks ends
	// the walk there; here either side can run ahead, so each gets its own. A
	// short run is cheaper to walk than to search, so the merge runs as it
	// stands until a run proves one side is much the larger, at which point
	// searching takes over.
	iSkipped, jSkipped := 0, 0
	for i < len(s.kvs) && j < len(other.kvs) {
		switch c := kvCmp(s.kvs[i], other.kvs[j]); {
		case c < 0:
			// s.kvs[i] sorts first, so it is a key other does not have.
			i++
			iSkipped++
			jSkipped = 0
			if iSkipped == gallopAfter {
				// The run is long enough that searching out the rest of it beats
				// walking it. Where Contains treats a failed search as proof of
				// a missing key, here it is only a jump: everything before the
				// insertion point sorts ahead of other.kvs[j] and so cannot
				// match it, and the next pass advances j instead.
				off, _ := slices.BinarySearchFunc(s.kvs[i:], other.kvs[j], kvCmp)
				i += off
				iSkipped = 0
			}
			continue
		case c > 0:
			// other.kvs[j] sorts first, so it is a key s does not have.
			j++
			jSkipped++
			iSkipped = 0
			if jSkipped == gallopAfter {
				off, _ := slices.BinarySearchFunc(other.kvs[j:], s.kvs[i], kvCmp)
				j += off
				jSkipped = 0
			}
			continue
		}
		if s.kvs[i].v == other.kvs[j].v {
			return true
		}
		// Same key, different value. Keys are unique within a set, so neither
		// element can match anything further along the other side.
		i++
		j++
		iSkipped = 0
		jSkipped = 0
	}
	return false
}

// Union returns a new DKV holding every pair of s and every pair of other.
// Neither side is modified. The result has the width of s.
//
// Where both hold the same key with different values, the pair from s wins. So
// Union is commutative only over sets that agree on the keys they share; read
// a.Union(b) as a, extended by b.
//
// Panics if the two have different widths: a pair folds onto a different bit
// under a different width, so there is no signature the merged pairs could
// share.
func (s *DKV) Union(other *DKV) *DKV {
	var out DKV

	// Fresh signatures rather than copies of s's: a Signature holds its bits in
	// a slice, so assigning one shares the words with the original and the
	// writes below would go through to s.
	out.ksig = *sig.NewSignature(s.BitWidth())
	out.kvsig = *sig.NewSignature(s.BitWidth())
	// The union's key set is the union of the two, and a bit is set exactly when
	// some key lands on it, so or-ing the key signatures is exact -- no weaker
	// than building one from the merged pairs below, and a word of work rather
	// than a pair's. This is also what rejects a mismatched width, before any
	// pair is looked at.
	out.ksig.Or(&s.ksig)
	out.ksig.Or(&other.ksig)

	// The overlap is counted twice, which over-allocates by however much the two
	// share. That is the same trade NewDKV makes with its cap hint: one
	// allocation, sized once, rather than a counting pass to size it exactly.
	out.kvs = make([]kv, 0, len(s.kvs)+len(other.kvs))

	// Both sides are sorted by kvCmp, so a single merge pass emits the result in
	// order. Unlike Contains there is nothing to gain from galloping over a run:
	// every pair skipped there is a pair copied here, so a search saves no work.
	i, j := 0, 0
	// dropped records that a value of other lost to one of s. Until that
	// happens every pair of both sides is a pair of the result, so the two kvsigs
	// or together to exactly the result's; once it has, other's kvsig holds a bit
	// for a pair that is not in the result and the signature has to be rebuilt.
	dropped := false
	for i < len(s.kvs) && j < len(other.kvs) {
		switch c := kvCmp(s.kvs[i], other.kvs[j]); {
		case c < 0:
			out.kvs = append(out.kvs, s.kvs[i])
			i++
		case c > 0:
			out.kvs = append(out.kvs, other.kvs[j])
			j++
		default:
			// The same key on both sides; kvCmp compares keys alone, so the
			// values may still differ. s wins, as documented above.
			out.kvs = append(out.kvs, s.kvs[i])
			dropped = dropped || s.kvs[i].v != other.kvs[j].v
			i++
			j++
		}
	}
	// Whichever side is left is already sorted and holds nothing the other could
	// have matched, so it copies in whole.
	out.kvs = append(out.kvs, s.kvs[i:]...)
	out.kvs = append(out.kvs, other.kvs[j:]...)

	if dropped {
		// A losing value's bit belongs to no pair of the result, so the
		// signature is built from the merged pairs. Extra bits would still gate
		// correctly, being one-sided, but Equal compares kvsig exactly, and a
		// union carrying them would compare unequal to the same pairs handed to
		// NewDKV. This is the expensive path: kvhash rehashes every value.
		for _, e := range out.kvs {
			out.kvsig.Set(e.kvhash())
		}
	} else {
		out.kvsig.Or(&s.kvsig)
		out.kvsig.Or(&other.kvsig)
	}

	return &out
}

// ContainsKeys returns whether s holds a pair for every one of the given keys.
// No keys is vacuously true. Duplicate keys are allowed and are checked more
// than once.
func (s *DKV) ContainsKeys(keys ...string) bool {
	for _, key := range keys {
		probe := makeKV(key, "")

		// The key's bit is missing from the signature, so no pair in s has it.
		if !s.ksig.Has(probe.khash) {
			return false
		}

		if _, found := slices.BinarySearchFunc(s.kvs, probe, kvCmp); !found {
			return false
		}
	}
	return true
}

// Get returns the value of the pair with the given key, and whether such a
// pair exists.
func (s *DKV) Get(key string) (string, bool) {
	probe := makeKV(key, "")

	// The key's bit is missing from the signature, so no pair in s has it.
	if !s.ksig.Has(probe.khash) {
		return "", false
	}

	i, found := slices.BinarySearchFunc(s.kvs, probe, kvCmp)
	if !found {
		return "", false
	}
	return s.kvs[i].v, true
}

// Hash is a hash representation of the keys and values. Equal DKVs hash equal.
// The converse does not hold: 64 bits cannot separate every pair of distinct
// contents. The signature width is not folded in, so a DKV and a KV over the
// same pairs hash alike.
func (s *DKV) Hash() uint64 {
	hash := fnv.OffsetBasis64
	for _, e := range s.kvs {
		// khash is a fixed eight bytes and so delimits itself. The value is
		// length-prefixed, without which its bytes could run into the next
		// pair and give two different sets the same stream of bytes to fold.
		hash = fnv.AddWord64(hash, e.khash)
		hash = fnv.AddWord64(hash, uint64(len(e.v)))
		hash = fnv.Add64(hash, []byte(e.v))
	}
	return hash
}

// Comparable is a representation of the keys and values that can be used as a
// Go map key. It separates every pair of distinct contents, where Hash folds to
// 64 bits and so must collide somewhere.
//
// The signature width is not encoded, so a DKV and a KV over the same pairs hash
// alike and compare alike. Two DKVs of different widths do too, which Equal does
// not: it rejects them outright, having no way to compare their signatures.
// Reading Comparable as the contents alone -- which is what a map key wants --
// is the same choice Hash makes, and the two agree with Equal wherever Equal
// considers a pair comparable at all. See MapKey for the encoding and its caveat
// on repeated keys.
func (s *DKV) Comparable() MapKey { return kvMapKey(s.kvs) }
