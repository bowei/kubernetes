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

package sig

import (
	"fmt"
	"testing"
)

// hex renders a fixed vector as its words in hex. It takes any because the
// tests below print values of their type parameter, which vet's printf check
// cannot see through to a formattable type.
func hex(f any) string { return fmt.Sprintf("%#x", f) }

// fixedPtr is the operations every fixed vector shares. The methods sit on the
// pointer receiver, so the tests below are written over the pointer type PT and
// its element type T, which is the value the methods take and compare.
type fixedPtr[T any] interface {
	*T
	Equal(T) bool
	Contains(T) bool
	Intersects(T) bool
	Set(uint)
	Or(T)
}

// fixedOf returns a fixed vector with the given bits set.
func fixedOf[T any, PT fixedPtr[T]](bits ...uint) T {
	var f T
	for _, b := range bits {
		PT(&f).Set(b)
	}
	return f
}

func TestFixed64(t *testing.T) {
	testFixedSetCoversEveryBit(t, Fixed64Bits, func(f *Fixed64) []uint64 { return f[:] })
	testFixedContains[Fixed64](t, Fixed64Bits)
	testFixedIntersects[Fixed64](t, Fixed64Bits)
	testFixedEqual[Fixed64](t, Fixed64Bits)
	testFixedOr[Fixed64](t, Fixed64Bits)
	testFixedNoFalseNegatives[Fixed64](t, []uint{0, 1, 2, 31, 62, Fixed64Bits - 1})
}

func TestFixed128(t *testing.T) {
	testFixedSetCoversEveryBit(t, Fixed128Bits, func(f *Fixed128) []uint64 { return f[:] })
	testFixedContains[Fixed128](t, Fixed128Bits)
	testFixedIntersects[Fixed128](t, Fixed128Bits)
	testFixedEqual[Fixed128](t, Fixed128Bits)
	testFixedOr[Fixed128](t, Fixed128Bits)
	testFixedNoFalseNegatives[Fixed128](t, []uint{0, 1, 63, 64, 65, Fixed128Bits - 1})
}

func TestFixed256(t *testing.T) {
	testFixedSetCoversEveryBit(t, Fixed256Bits, func(f *Fixed256) []uint64 { return f[:] })
	testFixedContains[Fixed256](t, Fixed256Bits)
	testFixedIntersects[Fixed256](t, Fixed256Bits)
	testFixedEqual[Fixed256](t, Fixed256Bits)
	testFixedOr[Fixed256](t, Fixed256Bits)
	testFixedNoFalseNegatives[Fixed256](t, []uint{0, 63, 64, 127, 128, Fixed256Bits - 1})
}

// testFixedSetCoversEveryBit pins the unrolled Set to the width of the vector:
// every offset below nbits must set a bit of its own, and between them they must
// cover the whole vector. Offsets at or above nbits must set nothing at all.
//
// words hands back the underlying vector, which the shared methods do not
// expose; it is what lets this check reach past the API to the storage.
func testFixedSetCoversEveryBit[T comparable, PT fixedPtr[T]](t *testing.T, nbits uint, words func(*T) []uint64) {
	t.Helper()

	var all, want, zero T
	for i := range words(&want) {
		words(&want)[i] = ^uint64(0)
	}
	for bit := uint(0); bit < nbits; bit++ {
		f := fixedOf[T, PT](bit)
		if f == zero {
			t.Fatalf("Set(%d) set no bit", bit)
		}
		if PT(&all).Contains(f) {
			t.Errorf("Set(%d) reused a bit already set by a lower offset", bit)
		}
		fw := words(&f)
		for i, w := range words(&all) {
			words(&all)[i] = w | fw[i]
		}
	}
	if all != want {
		t.Errorf("bits reachable through Set = %s, want %s", hex(all), hex(want))
	}

	// Out of range offsets are documented to drop rather than wrap onto a bit
	// that a real element could own.
	for _, bit := range []uint{nbits, nbits + 1, 2*nbits - 1, 2 * nbits} {
		if f := fixedOf[T, PT](bit); f != zero {
			t.Errorf("Set(%d) = %s, want no bit set for an offset at or above %d", bit, hex(f), nbits)
		}
	}
}

func testFixedContains[T comparable, PT fixedPtr[T]](t *testing.T, nbits uint) {
	t.Helper()

	var empty T
	// lo sits in the first word and hi in the last, so that a difference in
	// either is exercised. Both leave room for a neighbouring offset.
	lo, hi := uint(1), nbits-2
	both := fixedOf[T, PT](lo, hi)
	for _, tc := range []struct {
		name  string
		s     T
		other T
		want  bool
	}{
		{"empty contains empty", empty, empty, true},
		{"any contains empty", both, empty, true},
		{"empty contains none", empty, both, false},
		{"self", both, both, true},
		{"subset in the first word", both, fixedOf[T, PT](lo), true},
		{"subset in the last word", both, fixedOf[T, PT](hi), true},
		{"missing bit in the first word", both, fixedOf[T, PT](lo, lo+1), false},
		{"missing bit in the last word", both, fixedOf[T, PT](hi, hi+1), false},
		{"disjoint", fixedOf[T, PT](lo), fixedOf[T, PT](hi), false},
	} {
		if got := PT(&tc.s).Contains(tc.other); got != tc.want {
			t.Errorf("%s: %s.Contains(%s) = %t, want %t", tc.name, hex(tc.s), hex(tc.other), got, tc.want)
		}
	}
}

func testFixedIntersects[T comparable, PT fixedPtr[T]](t *testing.T, nbits uint) {
	t.Helper()

	var empty T
	// lo sits in the first word and hi in the last, so that an overlap in
	// either is exercised. Both leave room for a neighbouring offset.
	lo, hi := uint(1), nbits-2
	both := fixedOf[T, PT](lo, hi)
	for _, tc := range []struct {
		name  string
		s     T
		other T
		want  bool
	}{
		// The empty vector meets nothing, itself included: it is the one place
		// where Intersects is not Contains turned around.
		{"empty against empty", empty, empty, false},
		{"any against empty", both, empty, false},
		{"self", both, both, true},
		{"overlap in the first word", both, fixedOf[T, PT](lo), true},
		{"overlap in the last word", both, fixedOf[T, PT](hi), true},
		{"one bit shared of two", both, fixedOf[T, PT](lo, hi+1), true},
		{"disjoint within a word", fixedOf[T, PT](lo), fixedOf[T, PT](lo + 1), false},
		{"disjoint across words", fixedOf[T, PT](lo), fixedOf[T, PT](hi), false},
		{"superset", fixedOf[T, PT](lo), both, true},
	} {
		if got := PT(&tc.s).Intersects(tc.other); got != tc.want {
			t.Errorf("%s: %s.Intersects(%s) = %t, want %t", tc.name, hex(tc.s), hex(tc.other), got, tc.want)
		}
		// Intersects is symmetric, which Contains is not.
		if got := PT(&tc.other).Intersects(tc.s); got != tc.want {
			t.Errorf("%s: %s.Intersects(%s) = %t, want %t", tc.name, hex(tc.other), hex(tc.s), got, tc.want)
		}
	}
}

func testFixedEqual[T comparable, PT fixedPtr[T]](t *testing.T, nbits uint) {
	t.Helper()

	var empty T
	lo, hi := uint(1), nbits-2
	both := fixedOf[T, PT](lo, hi)
	for _, tc := range []struct {
		name  string
		s     T
		other T
		want  bool
	}{
		{"empty", empty, empty, true},
		{"self", both, both, true},
		{"order of the offsets", fixedOf[T, PT](lo, hi), fixedOf[T, PT](hi, lo), true},
		{"repeated offsets", both, fixedOf[T, PT](lo, lo, hi), true},
		{"differs in the first word", both, fixedOf[T, PT](lo+1, hi), false},
		{"differs in the last word", both, fixedOf[T, PT](lo, hi+1), false},
		{"subset", both, fixedOf[T, PT](lo), false},
		{"empty against non-empty", empty, both, false},
	} {
		if got := PT(&tc.s).Equal(tc.other); got != tc.want {
			t.Errorf("%s: %s.Equal(%s) = %t, want %t", tc.name, hex(tc.s), hex(tc.other), got, tc.want)
		}
		// Equal is symmetric.
		if got := PT(&tc.other).Equal(tc.s); got != tc.want {
			t.Errorf("%s: %s.Equal(%s) = %t, want %t", tc.name, hex(tc.other), hex(tc.s), got, tc.want)
		}
	}
}

// testFixedOr pins Or to the union of the two sets of offsets: the result holds
// every bit of either side and no other, which is what lets a caller take it for
// the signature of a merged set rather than rebuilding one.
func testFixedOr[T comparable, PT fixedPtr[T]](t *testing.T, nbits uint) {
	t.Helper()

	var empty T
	// lo sits in the first word and hi in the last, so that a bit arriving in
	// either is exercised. Both leave room for a neighbouring offset.
	lo, hi := uint(1), nbits-2
	both := fixedOf[T, PT](lo, hi)
	for _, tc := range []struct {
		name  string
		s     T
		other T
		want  T
	}{
		{"empty into empty", empty, empty, empty},
		{"empty into some", both, empty, both},
		{"some into empty", empty, both, both},
		{"self", both, both, both},
		{"subset", both, fixedOf[T, PT](lo), both},
		{"disjoint within a word", fixedOf[T, PT](lo), fixedOf[T, PT](lo + 1), fixedOf[T, PT](lo, lo+1)},
		{"disjoint across words", fixedOf[T, PT](lo), fixedOf[T, PT](hi), both},
		{"overlapping", fixedOf[T, PT](lo, hi), fixedOf[T, PT](hi, hi+1), fixedOf[T, PT](lo, hi, hi+1)},
	} {
		s, other := tc.s, tc.other
		PT(&s).Or(other)
		if s != tc.want {
			t.Errorf("%s: %s.Or(%s) = %s, want %s", tc.name, hex(tc.s), hex(other), hex(s), hex(tc.want))
		}
		// The argument is taken by value, so it cannot have been written to.
		if other != tc.other {
			t.Errorf("%s: Or modified its argument: %s, want %s", tc.name, hex(other), hex(tc.other))
		}
		// Or is commutative, and idempotent once the bits have arrived.
		flipped := tc.other
		PT(&flipped).Or(tc.s)
		if flipped != tc.want {
			t.Errorf("%s: %s.Or(%s) = %s, want %s", tc.name, hex(tc.other), hex(tc.s), hex(flipped), hex(tc.want))
		}
		PT(&s).Or(other)
		if s != tc.want {
			t.Errorf("%s: or-ing twice = %s, want %s", tc.name, hex(s), hex(tc.want))
		}
		// The union contains both sides, which is the property the callers gate
		// on.
		if !PT(&s).Contains(tc.s) || !PT(&s).Contains(tc.other) {
			t.Errorf("%s: %s does not contain both %s and %s", tc.name, hex(s), hex(tc.s), hex(tc.other))
		}
	}
}

// testFixedNoFalseNegatives is the property that makes a fixed vector usable as
// a filter: whenever the offsets of one set contain the offsets of another, the
// signatures must agree. Offsets are used directly here rather than hashed keys,
// as folding onto a bit is the caller's business. The callers pass offsets that
// span every word and include the boundaries between them.
func testFixedNoFalseNegatives[T comparable, PT fixedPtr[T]](t *testing.T, offsets []uint) {
	t.Helper()

	// Every subset of the offsets, against every other.
	for a := 0; a < 1<<len(offsets); a++ {
		for b := 0; b < 1<<len(offsets); b++ {
			var sa, sb T
			for i, off := range offsets {
				if a&(1<<i) != 0 {
					PT(&sa).Set(off)
				}
				if b&(1<<i) != 0 {
					PT(&sb).Set(off)
				}
			}
			// The offsets are distinct, so containment of the bits is exactly
			// containment of the sets and there are no false positives either.
			want := a&b == b
			if got := PT(&sa).Contains(sb); got != want {
				t.Fatalf("%s.Contains(%s) = %t, want %t (offsets %06b and %06b)", hex(sa), hex(sb), got, want, a, b)
			}
			if got := PT(&sa).Equal(sb); got != (a == b) {
				t.Fatalf("%s.Equal(%s) = %t, want %t (offsets %06b and %06b)", hex(sa), hex(sb), got, a == b, a, b)
			}
			if got := PT(&sa).Intersects(sb); got != (a&b != 0) {
				t.Fatalf("%s.Intersects(%s) = %t, want %t (offsets %06b and %06b)", hex(sa), hex(sb), got, a&b != 0, a, b)
			}
		}
	}
}
