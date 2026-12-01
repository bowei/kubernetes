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
	"iter"
	"slices"
	"strings"

	"k8s.io/apimachinery/pkg/labels/internal/kvec/fnv"
	"k8s.io/apimachinery/pkg/labels/internal/kvec/sig"
)

// NewKV creates a new KV from an iterator over the keys and values.
//
//   - Keys are assumed to be unique, constructor does not dedupe.
//   - cap is an optional capacity hint to avoid slice reallocations. This should
//     be the number of key,value pairs.
func NewKV(itr func(yield func(k, v string) bool), cap int) *KV {
	var fkv KV

	fkv.kvs = make([]kv, 0, cap)
	for k, v := range itr {
		fkv.kvs = append(fkv.kvs, makeKV(k, v))
	}
	slices.SortFunc(fkv.kvs, kvCmp)

	for _, e := range fkv.kvs {
		fkv.ksig.Set(e.kbit())
		fkv.kvsig.Set(e.kvbit())
	}
	return &fkv
}

// KV is an optimized key/value structure for Contains and ContainsKeys
// operations.
type KV struct {
	ksig  sig.Fixed128
	kvsig sig.Fixed128

	// kvs are sorted by hash order.
	kvs []kv
}

// Len is the number of key/value pairs.
func (s *KV) Len() int { return len(s.kvs) }

// All returns an iterator over all key/value pairs in s.
func (s *KV) All() iter.Seq2[string, string] {
	return func(yield func(string, string) bool) {
		for _, e := range s.kvs {
			if !yield(e.k, e.v) {
				return
			}
		}
	}
}

func (s *KV) Equal(other *KV) bool {
	if !s.kvsig.Equal(other.kvsig) {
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
func (s *KV) Contains(other *KV) bool {
	// Bits of other's signatures that are missing from s's. Any such bit proves
	// that other holds a pair (or a key) that s cannot hold, so other can be
	// rejected without looking at any element. The converse does not hold: the
	// signatures are approximations, so passing proves nothing.
	if !s.kvsig.Contains(other.kvsig) {
		return false
	}
	// Not implied by the kvsig check above: kbit and kvbit fold different
	// hashes into the same width, so a key other holds and s lacks can collide
	// in one and not the other. This gate only sees that case (a shared key
	// with a different value leaves ksig alone), but it is a second independent
	// chance to reject it, and both signatures sit in the same cache line as
	// the one already read.
	if !s.ksig.Contains(other.ksig) {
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
func (s *KV) Intersects(other *KV) bool {
	// Bits set in both signatures. No such bit proves that no pair (or no key)
	// can be held by both, so the pair of sets can be rejected without looking
	// at any element. The converse does not hold: the signatures are
	// approximations, so passing proves nothing. This is Contains' gate turned
	// around; there the rejection comes from a bit of other's that s lacks, here
	// from the two sharing none at all.
	if !s.kvsig.Intersects(other.kvsig) {
		return false
	}
	// Not implied by the kvsig check above: kbit and kvbit fold different hashes
	// into the same width, so two sets that share no key can still collide in
	// one and not the other. Sharing no key is the stronger fact of the two --
	// it rules out a shared pair outright -- and the signature sits in the cache
	// line already read.
	if !s.ksig.Intersects(other.ksig) {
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

// Union returns a new KV holding every pair of s and every pair of other.
// Neither side is modified.
//
// Where both hold the same key with different values, the pair from s wins. So
// Union is commutative only over sets that agree on the keys they share; read
// a.Union(b) as a, extended by b.
func (s *KV) Union(other *KV) *KV {
	var out KV

	// The union's key set is the union of the two, and a bit is set exactly when
	// some key lands on it, so or-ing the key signatures is exact -- no weaker
	// than building one from the merged pairs below, and a word of work rather
	// than a pair's.
	out.ksig = s.ksig
	out.ksig.Or(other.ksig)

	// The overlap is counted twice, which over-allocates by however much the two
	// share. That is the same trade NewKV makes with its cap hint: one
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
		// NewKV. This is the expensive path: kvbit rehashes every value.
		for _, e := range out.kvs {
			out.kvsig.Set(e.kvbit())
		}
	} else {
		out.kvsig = s.kvsig
		out.kvsig.Or(other.kvsig)
	}

	return &out
}

// gallopAfter is the run of skipped pairs at which Contains stops walking and
// searches instead. It is the point where the walk has already cost about as
// much as the log2 comparisons a search over the remainder would, so the two
// strategies cost the same in the worst case and the search wins outright on
// anything longer.
const gallopAfter = 4

// Key is a key paired with its precomputed FNV-1a hash, avoiding repeated
// hashing across probes in GetKey.
type Key struct {
	khash uint64
	k     string
}

// NewKey precomputes the FNV-1a hash of k.
func NewKey(k string) Key {
	return Key{
		khash: fnv.Hash64([]byte(k)),
		k:     k,
	}
}

// String returns the underlying key string.
func (k Key) String() string { return k.k }

// Bit returns the Fixed128 signature bit offset for k.
func (k Key) Bit() uint { return uint(k.khash & bitMask) }

// KeySig returns s's key signature.
func (s *KV) KeySig() sig.Fixed128 { return s.ksig }

// ContainsKeySig reports whether every bit set in other is set in s's key
// signature. A false result proves s lacks at least one key in other.
func (s *KV) ContainsKeySig(other sig.Fixed128) bool {
	return s.ksig.Contains(other)
}

// ContainsK returns whether s holds a pair for every key in other.
func (s *KV) ContainsK(other *K) bool {
	if !s.ksig.Contains(other.ksig) {
		return false
	}
	if len(other.ks) > len(s.kvs) {
		return false
	}

	i, j := 0, 0
	skipped := 0
	for j < len(other.ks) {
		if len(other.ks)-j > len(s.kvs)-i {
			return false
		}
		switch c := kvKCmp(s.kvs[i], other.ks[j]); {
		case c < 0:
			i++
			skipped++
			if skipped == gallopAfter {
				off, found := slices.BinarySearchFunc(s.kvs[i:], other.ks[j], kvKCmp)
				if !found {
					return false
				}
				i += off
				skipped = 0
			}
			continue
		case c > 0:
			return false
		}
		i++
		j++
		skipped = 0
	}
	return true
}

// IntersectsK returns whether s holds a pair for any key in other.
func (s *KV) IntersectsK(other *K) bool {
	if !s.ksig.Intersects(other.ksig) {
		return false
	}

	i, j := 0, 0
	iSkipped, jSkipped := 0, 0
	for i < len(s.kvs) && j < len(other.ks) {
		switch c := kvKCmp(s.kvs[i], other.ks[j]); {
		case c < 0:
			i++
			iSkipped++
			jSkipped = 0
			if iSkipped == gallopAfter {
				off, _ := slices.BinarySearchFunc(s.kvs[i:], other.ks[j], kvKCmp)
				i += off
				iSkipped = 0
			}
		case c > 0:
			j++
			jSkipped++
			iSkipped = 0
			if jSkipped == gallopAfter {
				off, _ := slices.BinarySearchFunc(other.ks[j:], s.kvs[i], kKVCmp)
				j += off
				jSkipped = 0
			}
		default:
			return true
		}
	}
	return false
}

// ContainsKeys returns whether s holds a pair for every one of the given keys.
// No keys is vacuously true. Duplicate keys are allowed and are checked more
// than once.
func (s *KV) ContainsKeys(keys ...string) bool {
	for _, key := range keys {
		probe := makeKV(key, "")

		// The key's bit is missing from the signature, so no pair in s has it.
		if !s.ksig.Has(probe.kbit()) {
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
func (s *KV) Get(key string) (string, bool) {
	return s.GetKey(NewKey(key))
}

// GetKey returns the value of the pair for a pre-hashed key, and whether such a
// pair exists.
func (s *KV) GetKey(key Key) (string, bool) {
	if !s.ksig.Has(key.Bit()) {
		return "", false
	}

	probe := kv{khash: key.khash, k: key.k}
	i, found := slices.BinarySearchFunc(s.kvs, probe, kvCmp)
	if !found {
		return "", false
	}
	return s.kvs[i].v, true
}

// Hash is a hash representation of the keys and values. Equal KVs hash equal.
// The converse does not hold: 64 bits cannot separate every pair of distinct
// contents.
func (s *KV) Hash() uint64 {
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
// Go map key. Equal KVs compare equal, and unequal KVs do not: where Hash folds
// to 64 bits and so must collide somewhere, this separates every pair of
// distinct contents. See MapKey for the encoding and its caveat on repeated
// keys.
func (s *KV) Comparable() MapKey { return kvMapKey(s.kvs) }

type kv struct {
	khash uint64

	k string
	v string
}

func makeKV(k, v string) kv {
	return kv{
		khash: fnv.Hash64([]byte(k)),
		k:     k,
		v:     v,
	}
}

func kvCmp(a, b kv) int {
	switch {
	case a.khash < b.khash:
		return 1
	case a.khash > b.khash:
		return -1
	default:
		// Distinct keys can share a hash. Break the tie on the key itself so
		// that the ordering is total, which Equal, Contains and ContainsKeys all
		// rely on.
		return strings.Compare(b.k, a.k)
	}
}

func kvKCmp(a kv, b kelem) int {
	switch {
	case a.khash < b.khash:
		return 1
	case a.khash > b.khash:
		return -1
	default:
		return strings.Compare(b.k, a.k)
	}
}

func kKVCmp(a kelem, b kv) int {
	return -kvKCmp(b, a)
}

// bitMask compresses the hash to a bit offset that fits in the signature.
// sig.Fixed128Bits is a power of two, so the low bits address the vector exactly.
const bitMask uint64 = sig.Fixed128Bits - 1

func (x kv) kbit() uint {
	return uint(x.khash & bitMask)
}

func (x kv) kvbit() uint {
	return uint(x.kvhash() & bitMask)
}

// kvhash mixes the key and value hashes into the one hash that stands for the
// pair. It is kvbit before the fold, which is what DKV needs: a Signature holds
// its own mask and folds for itself.
func (x kv) kvhash() uint64 {
	return x.khash ^ fnv.Hash64([]byte(x.v))
}
