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
	"fmt"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/labels/internal/kvec/sig"
)

// newK builds a K from the given keys.
func newK(keys ...string) *K {
	return NewK(func(yield func(k string) bool) {
		for _, k := range keys {
			if !yield(k) {
				return
			}
		}
	}, len(keys))
}

// fromSet builds a K from m. Map iteration order is unspecified, so this also
// exercises the constructor's independence from insertion order.
func fromSet(m map[string]struct{}) *K {
	return NewK(func(yield func(k string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}, len(m))
}

// dumpK renders a K as its keys in stored order, for failure messages.
func dumpK(s *K) string {
	var b strings.Builder
	b.WriteByte('{')
	for i, e := range s.ks {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(e.k)
	}
	b.WriteByte('}')
	return b.String()
}

func TestKNew(t *testing.T) {
	s := newK("c", "a", "b")
	if got, want := s.Len(), 3; got != want {
		t.Fatalf("Len() = %d, want %d", got, want)
	}
	if !slices.IsSortedFunc(s.ks, kCmp) {
		t.Errorf("ks = %v, want sorted by kCmp", s.ks)
	}
	if (s.ksig == sig.Fixed128{}) {
		t.Errorf("ksig = 0, want non-zero")
	}
}

func TestKNewIgnoresOrderAndCap(t *testing.T) {
	want := newK("a", "b", "c")
	keys := []string{"c", "a", "b"}
	// The cap argument is only a preallocation hint: too small, exact and too
	// large must all produce the same set.
	for _, cap := range []int{0, 1, 3, 64} {
		got := NewK(func(yield func(k string) bool) {
			for _, k := range keys {
				if !yield(k) {
					return
				}
			}
		}, cap)
		if !got.Equal(want) {
			t.Errorf("cap %d: NewK(...) = %s, want %s", cap, dumpK(got), dumpK(want))
		}
	}
}

func TestKEmpty(t *testing.T) {
	var zero K
	empty := newK()
	for _, s := range []*K{&zero, empty} {
		if got := s.Len(); got != 0 {
			t.Errorf("%s.Len() = %d, want 0", dumpK(s), got)
		}
		if (s.ksig != sig.Fixed128{}) {
			t.Errorf("%s has a non-zero signature %#x", dumpK(s), s.ksig)
		}
		if !s.Contains(&zero) || !s.Contains(empty) {
			t.Errorf("%s does not contain the empty set", dumpK(s))
		}
		if s.Contains(newK("a")) {
			t.Errorf("%s contains a non-empty set", dumpK(s))
		}
		if !s.Equal(&zero) || !s.Equal(empty) {
			t.Errorf("%s is not equal to the empty set", dumpK(s))
		}
		if s.ContainsKeys("a") || s.ContainsKeys("") || s.ContainsKeys("a", "") {
			t.Errorf("%s contains a key", dumpK(s))
		}
		if s.Has("a") || s.Has("") {
			t.Errorf("%s has a key", dumpK(s))
		}
		if !s.ContainsKeys() {
			t.Errorf("%s does not contain the empty key list", dumpK(s))
		}
		// Every non-empty set contains the empty one.
		if !newK("a").Contains(s) {
			t.Errorf("{a} does not contain %s", dumpK(s))
		}
	}
}

func TestKEqual(t *testing.T) {
	a := newK("a", "b")
	for _, tc := range []struct {
		name string
		b    *K
		want bool
	}{
		{"same order", newK("a", "b"), true},
		{"other order", newK("b", "a"), true},
		{"different key", newK("a", "c"), false},
		{"subset", newK("a"), false},
		{"superset", newK("a", "b", "c"), false},
		{"empty", newK(), false},
	} {
		if got := a.Equal(tc.b); got != tc.want {
			t.Errorf("%s: %s.Equal(%s) = %t, want %t", tc.name, dumpK(a), dumpK(tc.b), got, tc.want)
		}
		// Equal is symmetric.
		if got := tc.b.Equal(a); got != tc.want {
			t.Errorf("%s: %s.Equal(%s) = %t, want %t", tc.name, dumpK(tc.b), dumpK(a), got, tc.want)
		}
	}
}

func TestKContains(t *testing.T) {
	a := newK("a", "b", "c")
	for _, tc := range []struct {
		name string
		b    *K
		want bool
	}{
		{"empty", newK(), true},
		{"self", a, true},
		{"one", newK("b"), true},
		{"two", newK("a", "c"), true},
		{"reordered subset", newK("c", "a"), true},
		{"missing key", newK("d"), false},
		{"missing key among present ones", newK("a", "d", "c"), false},
		{"superset", newK("a", "b", "c", "d"), false},
		{"empty key", newK(""), false},
	} {
		if got := a.Contains(tc.b); got != tc.want {
			t.Errorf("%s: %s.Contains(%s) = %t, want %t", tc.name, dumpK(a), dumpK(tc.b), got, tc.want)
		}
	}
}

func TestKIntersects(t *testing.T) {
	a := newK("a", "b", "c")
	for _, tc := range []struct {
		name string
		b    *K
		want bool
	}{
		{"empty", newK(), false},
		{"self", a, true},
		{"one shared", newK("b"), true},
		{"two shared", newK("a", "c"), true},
		{"reordered subset", newK("c", "a"), true},
		{"disjoint", newK("d"), false},
		{"disjoint several", newK("d", "e", "f"), false},
		{"one shared among strangers", newK("d", "b", "e"), true},
		{"superset", newK("a", "b", "c", "d"), true},
		{"empty key", newK(""), false},
	} {
		if got := a.Intersects(tc.b); got != tc.want {
			t.Errorf("%s: %s.Intersects(%s) = %t, want %t", tc.name, dumpK(a), dumpK(tc.b), got, tc.want)
		}
		// Intersection is symmetric, which Contains is not.
		if got := tc.b.Intersects(a); got != tc.want {
			t.Errorf("%s: %s.Intersects(%s) = %t, want %t", tc.name, dumpK(tc.b), dumpK(a), got, tc.want)
		}
	}
}

func TestKContainsKeys(t *testing.T) {
	s := newK("a", "b", "carrot", "")
	for _, tc := range []struct {
		keys []string
		want bool
	}{
		{nil, true},
		{[]string{"a"}, true},
		{[]string{"b"}, true},
		{[]string{"carrot"}, true},
		{[]string{""}, true},
		{[]string{"c"}, false},
		{[]string{"car"}, false},
		{[]string{"carrots"}, false},
		{[]string{"A"}, false},
		{[]string{"1"}, false},
		{[]string{"z"}, false},
		// Only all-present lists hold.
		{[]string{"a", "b"}, true},
		{[]string{"", "a", "b", "carrot"}, true},
		{[]string{"carrot", "a"}, true},
		{[]string{"a", "a", "a"}, true},
		{[]string{"a", "z"}, false},
		{[]string{"z", "a"}, false},
		{[]string{"", "a", "b", "carrot", "d"}, false},
		{[]string{"y", "z"}, false},
	} {
		if got := s.ContainsKeys(tc.keys...); got != tc.want {
			t.Errorf("%s.ContainsKeys(%q) = %t, want %t", dumpK(s), tc.keys, got, tc.want)
		}
		// A single key goes through Has, which ContainsKeys is a fold of.
		if len(tc.keys) == 1 {
			if got := s.Has(tc.keys[0]); got != tc.want {
				t.Errorf("%s.Has(%q) = %t, want %t", dumpK(s), tc.keys[0], got, tc.want)
			}
		}
	}
}

// containsSlowK is the obvious reference implementation.
func containsSlowK(a, b map[string]struct{}) bool {
	for k := range b {
		if _, ok := a[k]; !ok {
			return false
		}
	}
	return true
}

// randSets returns a generator of small random key sets drawn from a
// deliberately narrow pool, so that subsets and near-misses come up often.
func randSets(seed int64) func() map[string]struct{} {
	rng := rand.New(rand.NewSource(seed))
	keys := []string{"", "a", "b", "c", "ab", "ba", "key", "kex", "a-longer-key", "a-longer-kez"}
	return func() map[string]struct{} {
		m := map[string]struct{}{}
		for _, k := range keys {
			if rng.Intn(3) == 0 {
				m[k] = struct{}{}
			}
		}
		return m
	}
}

func TestKContainsRandom(t *testing.T) {
	next := randSets(1)
	for i := 0; i < 10000; i++ {
		am, bm := next(), next()
		a, b := fromSet(am), fromSet(bm)
		if got, want := a.Contains(b), containsSlowK(am, bm); got != want {
			t.Fatalf("%v.Contains(%v) = %t, want %t", am, bm, got, want)
		}
		// A set always contains itself, however it was built.
		if !a.Contains(fromSet(am)) {
			t.Fatalf("%v does not contain itself", am)
		}
	}
}

// TestKContainsRandomLopsided covers the search Contains falls back to once it
// has skipped gallopAfter keys in a row. randSets draws from too small a pool to
// produce a run that long, so the sets here are wide, and the subset is drawn
// thinly enough to leave long stretches of s between its keys.
func TestKContainsRandomLopsided(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	// Long enough to hold runs many times gallopAfter.
	keys := make([]string, 200)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%03d", i)
	}

	for i := 0; i < 2000; i++ {
		// s is most of the pool; other is a sparse sample of the whole pool, so
		// the keys other holds sit far apart in s and some of them are absent.
		sm := map[string]struct{}{}
		for _, k := range keys {
			if rng.Intn(8) != 0 {
				sm[k] = struct{}{}
			}
		}
		om := map[string]struct{}{}
		for _, k := range keys {
			if rng.Intn(20) == 0 {
				om[k] = struct{}{}
			}
		}

		s, other := fromSet(sm), fromSet(om)
		if got, want := s.Contains(other), containsSlowK(sm, om); got != want {
			t.Fatalf("Contains() = %t, want %t\ns     = %s\nother = %s", got, want, dumpK(s), dumpK(other))
		}
		if !s.Contains(fromSet(sm)) {
			t.Fatalf("%s does not contain itself", dumpK(s))
		}
	}
}

// intersectsSlowK is the obvious reference implementation.
func intersectsSlowK(a, b map[string]struct{}) bool {
	for k := range b {
		if _, ok := a[k]; ok {
			return true
		}
	}
	return false
}

func TestKIntersectsRandom(t *testing.T) {
	next := randSets(1)
	for i := 0; i < 10000; i++ {
		am, bm := next(), next()
		a, b := fromSet(am), fromSet(bm)
		want := intersectsSlowK(am, bm)
		if got := a.Intersects(b); got != want {
			t.Fatalf("%v.Intersects(%v) = %t, want %t", am, bm, got, want)
		}
		// Intersection is symmetric.
		if got := b.Intersects(a); got != want {
			t.Fatalf("%v.Intersects(%v) = %t, want %t", bm, am, got, want)
		}
		// A set meets itself unless it is empty.
		if got := a.Intersects(fromSet(am)); got != (len(am) > 0) {
			t.Fatalf("%v.Intersects(itself) = %t, want %t", am, got, len(am) > 0)
		}
	}
}

// TestKIntersectsRandomLopsided covers the searches Intersects falls back to
// once it has skipped gallopAfter keys in a row. Unlike Contains, either side
// can build the run, so the sets are drawn at unequal densities in both
// directions.
func TestKIntersectsRandomLopsided(t *testing.T) {
	rng := rand.New(rand.NewSource(4))
	// Long enough to hold runs many times gallopAfter.
	keys := make([]string, 200)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%03d", i)
	}

	for i := 0; i < 2000; i++ {
		// One dense side and one sparse one, so the keys of the sparse set sit
		// far apart in the dense one. Which side is which alternates, so both
		// gallop paths are walked.
		sm := map[string]struct{}{}
		om := map[string]struct{}{}
		for _, k := range keys {
			if rng.Intn(8) != 0 {
				sm[k] = struct{}{}
			}
			if rng.Intn(20) == 0 {
				om[k] = struct{}{}
			}
		}
		if i%2 == 1 {
			sm, om = om, sm
		}

		s, other := fromSet(sm), fromSet(om)
		if got, want := s.Intersects(other), intersectsSlowK(sm, om); got != want {
			t.Fatalf("Intersects() = %t, want %t\ns     = %s\nother = %s", got, want, dumpK(s), dumpK(other))
		}
	}
}

// TestKIntersectsDisjointLopsided is the miss the test above rarely reaches:
// two large sets drawn from disjoint pools, so the merge runs to the end
// galloping on both sides and still finds nothing.
func TestKIntersectsDisjointLopsided(t *testing.T) {
	var evens, odds []string
	for i := 0; i < 400; i++ {
		if i%2 == 0 {
			evens = append(evens, fmt.Sprintf("key-%03d", i))
		} else {
			odds = append(odds, fmt.Sprintf("key-%03d", i))
		}
	}
	a, b := newK(evens...), newK(odds[:20]...)
	if a.Intersects(b) || b.Intersects(a) {
		t.Errorf("disjoint sets report an intersection")
	}
	// Put one shared key in and it has to be found, wherever it lands.
	for _, k := range evens {
		withK := newK(append(append([]string{}, odds[:20]...), k)...)
		if !a.Intersects(withK) || !withK.Intersects(a) {
			t.Errorf("sets sharing %q report no intersection", k)
		}
	}
}

func TestKUnion(t *testing.T) {
	a := newK("a", "b", "c")
	for _, tc := range []struct {
		name string
		b    *K
		want *K
	}{
		{"empty", newK(), a},
		{"self", a, a},
		{"disjoint", newK("d"), newK("a", "b", "c", "d")},
		{"disjoint several", newK("d", "e"), newK("a", "b", "c", "d", "e")},
		{"overlapping", newK("c", "d"), newK("a", "b", "c", "d")},
		{"subset", newK("b"), a},
		{"superset", newK("a", "b", "c", "d"), newK("a", "b", "c", "d")},
		{"empty key", newK(""), newK("a", "b", "c", "")},
	} {
		// Equal compares the signature and the stored order as well as the keys,
		// so it holds the union to what the constructor would have built.
		if got := a.Union(tc.b); !got.Equal(tc.want) {
			t.Errorf("%s: %s.Union(%s) = %s, want %s", tc.name, dumpK(a), dumpK(tc.b), dumpK(got), dumpK(tc.want))
		}
		// Union of keys is commutative, which the KV form is not.
		if got := tc.b.Union(a); !got.Equal(tc.want) {
			t.Errorf("%s: %s.Union(%s) = %s, want %s", tc.name, dumpK(tc.b), dumpK(a), dumpK(got), dumpK(tc.want))
		}
	}
	// The receiver is untouched by any of the above.
	if want := newK("a", "b", "c"); !a.Equal(want) {
		t.Errorf("Union modified its receiver: %s, want %s", dumpK(a), dumpK(want))
	}
}

func TestKUnionEmpty(t *testing.T) {
	var zero K
	empty := newK()
	for _, s := range []*K{&zero, empty} {
		for _, other := range []*K{&zero, empty} {
			if got := s.Union(other); got.Len() != 0 {
				t.Errorf("union of two empty sets = %s, want {}", dumpK(got))
			}
		}
		// The empty set is the identity, from either side.
		a := newK("a", "b")
		if got := a.Union(s); !got.Equal(a) {
			t.Errorf("%s.Union(%s) = %s, want %s", dumpK(a), dumpK(s), dumpK(got), dumpK(a))
		}
		if got := s.Union(a); !got.Equal(a) {
			t.Errorf("%s.Union(%s) = %s, want %s", dumpK(s), dumpK(a), dumpK(got), dumpK(a))
		}
	}
}

// unionSlowK is the obvious reference implementation.
func unionSlowK(a, b map[string]struct{}) map[string]struct{} {
	m := maps.Clone(a)
	maps.Copy(m, b)
	return m
}

func TestKUnionRandom(t *testing.T) {
	next := randSets(7)
	for i := 0; i < 10000; i++ {
		am, bm, cm := next(), next(), next()
		a, b, c := fromSet(am), fromSet(bm), fromSet(cm)
		want := fromSet(unionSlowK(am, bm))

		got := a.Union(b)
		if !got.Equal(want) {
			t.Fatalf("%v.Union(%v) = %s, want %s", am, bm, dumpK(got), dumpK(want))
		}
		if flipped := b.Union(a); !flipped.Equal(want) {
			t.Fatalf("%v.Union(%v) = %s, want %s (not commutative)", bm, am, dumpK(flipped), dumpK(want))
		}
		if again := got.Union(got); !again.Equal(want) {
			t.Fatalf("%s.Union(itself) = %s, want %s", dumpK(got), dumpK(again), dumpK(want))
		}
		// The union holds every key of both sides and nothing else, which
		// Contains states in both directions.
		if !got.Contains(a) || !got.Contains(b) {
			t.Fatalf("%s.Union(%s) = %s, which does not contain both sides", dumpK(a), dumpK(b), dumpK(got))
		}
		if !fromSet(unionSlowK(am, bm)).Contains(got) {
			t.Fatalf("%v.Union(%v) = %s, which holds a key neither side has", am, bm, dumpK(got))
		}
		// Associativity, which is where an operand aliasing an earlier result
		// would show up.
		left, right := a.Union(b).Union(c), a.Union(b.Union(c))
		if !left.Equal(right) {
			t.Fatalf("(%v+%v)+%v = %s, %v+(%v+%v) = %s", am, bm, cm, dumpK(left), am, bm, cm, dumpK(right))
		}
		// Neither operand was modified along the way.
		if !a.Equal(fromSet(am)) || !b.Equal(fromSet(bm)) {
			t.Fatalf("Union modified an operand: %s, %s, want %v, %v", dumpK(a), dumpK(b), am, bm)
		}
	}
}

// TestKUnionRandomLopsided runs the merge over sets far wider than randSets
// draws, where one side supplies long runs of keys in a row and the tails copy
// in bulk.
func TestKUnionRandomLopsided(t *testing.T) {
	rng := rand.New(rand.NewSource(8))
	keys := make([]string, 200)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%03d", i)
	}

	for i := 0; i < 2000; i++ {
		// One dense side and one sparse one, alternating which is the receiver.
		am := map[string]struct{}{}
		bm := map[string]struct{}{}
		for _, k := range keys {
			if rng.Intn(8) != 0 {
				am[k] = struct{}{}
			}
			if rng.Intn(20) == 0 {
				bm[k] = struct{}{}
			}
		}
		if i%2 == 1 {
			am, bm = bm, am
		}

		a, b := fromSet(am), fromSet(bm)
		want := fromSet(unionSlowK(am, bm))
		if got := a.Union(b); !got.Equal(want) {
			t.Fatalf("Union() = %s, want %s\na = %s\nb = %s", dumpK(got), dumpK(want), dumpK(a), dumpK(b))
		}
	}
}

func TestKEqualRandom(t *testing.T) {
	next := randSets(2)
	for i := 0; i < 10000; i++ {
		am, bm := next(), next()
		a, b := fromSet(am), fromSet(bm)
		want := containsSlowK(am, bm) && containsSlowK(bm, am)
		if got := a.Equal(b); got != want {
			t.Fatalf("%v.Equal(%v) = %t, want %t", am, bm, got, want)
		}
	}
}

func TestKContainsKeysRandom(t *testing.T) {
	next := randSets(3)
	probes := []string{"", "a", "b", "c", "ab", "ba", "key", "kex", "a-longer-key", "a-longer-kez", "zzz", "A", "0"}
	for i := 0; i < 10000; i++ {
		m := next()
		s := fromSet(m)
		for _, k := range probes {
			_, want := m[k]
			if got := s.ContainsKeys(k); got != want {
				t.Fatalf("%v.ContainsKeys(%q) = %t, want %t", m, k, got, want)
			}
			if got := s.Has(k); got != want {
				t.Fatalf("%v.Has(%q) = %t, want %t", m, k, got, want)
			}
			// Pairs hold only when both keys do.
			for _, k2 := range probes {
				_, want2 := m[k2]
				want := want && want2
				if got := s.ContainsKeys(k, k2); got != want {
					t.Fatalf("%v.ContainsKeys(%q, %q) = %t, want %t", m, k, k2, got, want)
				}
			}
		}
		// The whole key set is present, and stays so under duplication.
		keys := slices.Collect(maps.Keys(m))
		if !s.ContainsKeys(keys...) {
			t.Fatalf("%v.ContainsKeys(%q) = false, want true", m, keys)
		}
		if !s.ContainsKeys(append(slices.Clone(keys), keys...)...) {
			t.Fatalf("%v.ContainsKeys(%q twice over) = false, want true", m, keys)
		}
	}
}

func TestKHash(t *testing.T) {
	a := newK("a", "b")
	for _, tc := range []struct {
		name string
		b    *K
		want bool
	}{
		{"same order", newK("a", "b"), true},
		{"other order", newK("b", "a"), true},
		{"different key", newK("a", "c"), false},
		{"subset", newK("a"), false},
		{"superset", newK("a", "b", "c"), false},
		{"empty", newK(), false},
		// The keys reach the fold as their hashes, which are a fixed eight
		// bytes each, so a key cannot run into the next one.
		{"keys joined", newK("ab"), false},
	} {
		if got := a.Hash() == tc.b.Hash(); got != tc.want {
			t.Errorf("%s: %s.Hash() = %#x, %s.Hash() = %#x, want equal = %t",
				tc.name, dumpK(a), a.Hash(), dumpK(tc.b), tc.b.Hash(), tc.want)
		}
	}
	// The zero K and the empty one hold the same keys, so they hash alike.
	var zero K
	if got, want := zero.Hash(), newK().Hash(); got != want {
		t.Errorf("zero K Hash() = %#x, empty K Hash() = %#x, want equal", got, want)
	}
}

// TestKHashRandom checks the guarantee Hash actually makes: Equal sets hash
// equal. Unequal sets are only expected to hash apart, which is checked here as
// well because the inputs are small enough that a collision means a mistake in
// the folding rather than the 64-bit birthday bound.
func TestKHashRandom(t *testing.T) {
	next := randSets(4)
	for i := 0; i < 10000; i++ {
		am, bm := next(), next()
		a, b := fromSet(am), fromSet(bm)
		want := a.Equal(b)
		if got := a.Hash() == b.Hash(); got != want {
			t.Fatalf("%v.Hash() = %#x, %v.Hash() = %#x, want equal = %t", am, a.Hash(), bm, b.Hash(), want)
		}
		// The order the keys were yielded in does not reach the hash.
		if got, want := fromSet(am).Hash(), a.Hash(); got != want {
			t.Fatalf("%v.Hash() = %#x on a rebuild, want %#x", am, got, want)
		}
	}
}

func TestKSignatureIsOrderIndependent(t *testing.T) {
	a := newK("a", "b", "c")
	b := newK("c", "b", "a")
	if a.ksig != b.ksig {
		t.Errorf("ksig = %#x and %#x, want equal", a.ksig, b.ksig)
	}
}

// TestKSignatureMatchesKV pins K's ksig to KV's. The two fold the same hash
// through the same mask, so the properties sig_test.go establishes for KV's
// signature -- that every element is covered, and that bitMask addresses the
// vector exactly -- carry over to K only for as long as this holds.
func TestKSignatureMatchesKV(t *testing.T) {
	next := randSets(5)
	for i := 0; i < 1000; i++ {
		m := next()
		k := fromSet(m)
		pairs := NewKV(func(yield func(k, v string) bool) {
			for key := range m {
				if !yield(key, "ignored") {
					return
				}
			}
		}, len(m))
		if k.ksig != pairs.ksig {
			t.Fatalf("%v: K ksig = %#x, KV ksig = %#x, want equal", m, k.ksig, pairs.ksig)
		}
	}
}

// TestKSignatureCollision covers the case the signature cannot decide: the keys
// "k31" and "k40" have FNV hashes that agree in the low bits kbit keeps, so
// these two sets have identical ksig despite differing. Equal and Contains must
// fall through to comparing the keys themselves.
func TestKSignatureCollision(t *testing.T) {
	a := newK("k31")
	b := newK("k40")

	if a.ksig != b.ksig {
		t.Fatalf("signatures %#x and %#x differ, want equal: the collision no longer holds, pick new keys",
			a.ksig, b.ksig)
	}
	if a.ks[0].khash == b.ks[0].khash {
		t.Fatalf("the keys share a khash, want not: the test is exercising the tie-break rather than the signature")
	}
	if a.Equal(b) || b.Equal(a) {
		t.Errorf("%s.Equal(%s) = true, want false: the keys differ", dumpK(a), dumpK(b))
	}
	if a.Contains(b) || b.Contains(a) {
		t.Errorf("%s and %s Contain each other, want not: the keys differ", dumpK(a), dumpK(b))
	}
	if a.Has("k40") || b.Has("k31") {
		t.Errorf("%s or %s has the other's key", dumpK(a), dumpK(b))
	}
}

// forcedK builds a K from elements whose khash the caller chooses, mirroring
// NewK. It exists to fabricate hash collisions, which cannot be produced by
// hashing real keys.
func forcedK(elems ...kelem) *K {
	var s K
	s.ks = slices.Clone(elems)
	slices.SortFunc(s.ks, kCmp)
	for _, e := range s.ks {
		s.ksig.Set(e.kbit())
	}
	return &s
}

// TestKHashCollision covers distinct keys that share a khash. FNV-64 collisions
// are not findable by hand, so the elements are synthesized. Nothing can tell
// the keys apart except the tie-break in kCmp: the signature is identical, and
// so is Hash, which folds the khash rather than the key.
//
// ContainsKeys and Has are absent here because they hash the key they are
// given, so they cannot be reached with a fabricated khash.
func TestKHashCollision(t *testing.T) {
	const h = 0x0123456789abcdef
	a := forcedK(kelem{khash: h, k: "a"})
	b := forcedK(kelem{khash: h, k: "b"})
	both := forcedK(kelem{khash: h, k: "a"}, kelem{khash: h, k: "b"})

	if a.ksig != b.ksig {
		t.Fatalf("signatures %#x and %#x differ, want equal: the test is not exercising the tie-break", a.ksig, b.ksig)
	}
	if !slices.IsSortedFunc(both.ks, kCmp) {
		t.Errorf("ks = %v, want sorted by kCmp", both.ks)
	}
	if a.Contains(b) || b.Contains(a) {
		t.Errorf("%s and %s Contain each other, want not: the keys differ", dumpK(a), dumpK(b))
	}
	if a.Equal(b) {
		t.Errorf("%s.Equal(%s) = true, want false: the keys differ", dumpK(a), dumpK(b))
	}
	if !both.Contains(a) {
		t.Errorf("%s does not contain %s", dumpK(both), dumpK(a))
	}
	if !both.Contains(b) {
		t.Errorf("%s does not contain %s", dumpK(both), dumpK(b))
	}
	if !both.Contains(both) {
		t.Errorf("%s does not contain itself", dumpK(both))
	}
	if a.Contains(both) {
		t.Errorf("%s contains the larger %s", dumpK(a), dumpK(both))
	}
}

func TestKCmpIsATotalOrder(t *testing.T) {
	// Equal hashes must not compare equal unless the keys match, otherwise the
	// sort order is unspecified and the merge in Contains cannot rely on it.
	const h = 0x0123456789abcdef
	x := kelem{khash: h, k: "a"}
	y := kelem{khash: h, k: "b"}
	if got := kCmp(x, y); got == 0 {
		t.Errorf("kCmp(%v, %v) = 0, want non-zero", x, y)
	}
	if kCmp(x, y) != -kCmp(y, x) {
		t.Errorf("kCmp(%v, %v) = %d and kCmp(%v, %v) = %d, want opposites", x, y, kCmp(x, y), y, x, kCmp(y, x))
	}
	// The same key and hash compares equal to itself.
	if got := kCmp(x, kelem{khash: h, k: "a"}); got != 0 {
		t.Errorf("kCmp(%v, %v) = %d, want 0", x, x, got)
	}
	// kCmp agrees with kvCmp, which the two types' merges both depend on being
	// the hash order.
	if got, want := kCmp(x, y), kvCmp(kv{khash: h, k: "a"}, kv{khash: h, k: "b"}); got != want {
		t.Errorf("kCmp = %d, kvCmp = %d, want equal", got, want)
	}
}
