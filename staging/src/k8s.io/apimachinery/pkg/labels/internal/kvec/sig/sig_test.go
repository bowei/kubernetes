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
	"math/rand"
	"testing"
)

// randMaps returns a generator of small random key-value maps drawn from a
// deliberately narrow pool, so that subsets and near-misses come up often.
func randMaps(seed int64) func() map[string]string {
	rng := rand.New(rand.NewSource(seed))
	keys := []string{"", "a", "b", "c", "ab", "ba", "key", "kex", "a-longer-key", "a-longer-kez"}
	vals := []string{"", "0", "1", "value"}
	return func() map[string]string {
		m := map[string]string{}
		for _, k := range keys {
			if rng.Intn(3) == 0 {
				m[k] = vals[rng.Intn(len(vals))]
			}
		}
		return m
	}
}

func TestSigBits(t *testing.T) {
	for _, tc := range []struct {
		in   uint
		want uint
	}{
		{0, 64},
		{1, 64},
		{63, 64},
		{64, 64},
		{65, 128},
		{128, 128},
		{129, 256},
		{1000, 1024},
		{maxSigBits, maxSigBits},
	} {
		if got := sigBits(tc.in); got != tc.want {
			t.Errorf("sigBits(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
}

func TestNewSignatureWidth(t *testing.T) {
	for _, bitWidth := range []uint{0, 1, 64, 65, 512, 1000} {
		sig := NewSignature(bitWidth)
		want := sigBits(bitWidth)
		if got := sig.BitWidth(); got != want {
			t.Errorf("NewSignature(%d).BitWidth() = %d, want %d", bitWidth, got, want)
		}
		if got := uint(len(sig.words)) * 64; got != want {
			t.Errorf("NewSignature(%d) allocated %d bits, want %d", bitWidth, got, want)
		}
	}
}

func TestNewSignatureTooWide(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Errorf("NewSignature(%d) did not panic", maxSigBits+1)
		}
	}()
	NewSignature(maxSigBits + 1)
}

func TestSignatureContainsMismatchedWidthPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Errorf("Contains across widths 64 and 128 did not panic")
		}
	}()
	NewSignature(64, "a").Contains(NewSignature(128, "a"))
}

func TestSignatureIntersectsMismatchedWidthPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Errorf("Intersects across widths 64 and 128 did not panic")
		}
	}()
	NewSignature(64, "a").Intersects(NewSignature(128, "a"))
}

func TestSignatureOrMismatchedWidthPanics(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Errorf("Or across widths 64 and 128 did not panic")
		}
	}()
	NewSignature(64, "a").Or(NewSignature(128, "a"))
}

// TestSignatureOr pins Or to the signature of the union of the two key sets:
// the result holds every bit of either side and no other, which is what lets a
// caller take it for the signature of a merged set rather than rebuilding one.
func TestSignatureOr(t *testing.T) {
	const width = 128
	for _, tc := range []struct {
		name  string
		s     []string
		other []string
		want  []string
	}{
		{"empty into empty", nil, nil, nil},
		{"empty into some", []string{"a", "b"}, nil, []string{"a", "b"}},
		{"some into empty", nil, []string{"a", "b"}, []string{"a", "b"}},
		{"self", []string{"a", "b"}, []string{"a", "b"}, []string{"a", "b"}},
		{"subset", []string{"a", "b"}, []string{"a"}, []string{"a", "b"}},
		{"disjoint", []string{"a"}, []string{"b"}, []string{"a", "b"}},
		{"overlapping", []string{"a", "b"}, []string{"b", "c"}, []string{"a", "b", "c"}},
	} {
		s, other := NewSignature(width, tc.s...), NewSignature(width, tc.other...)
		want := NewSignature(width, tc.want...)

		s.Or(other)
		if !s.Equal(want) {
			t.Errorf("%s: Or(%v) over %v = %#x, want %#x", tc.name, tc.other, tc.s, s.words, want.words)
		}
		// The argument is untouched: it is the other side's signature, and a
		// caller merging several sets holds on to it.
		if !other.Equal(NewSignature(width, tc.other...)) {
			t.Errorf("%s: Or modified its argument: %#x", tc.name, other.words)
		}
		// Or is commutative, and idempotent once the bits have arrived.
		flipped := NewSignature(width, tc.other...)
		flipped.Or(NewSignature(width, tc.s...))
		if !flipped.Equal(want) {
			t.Errorf("%s: or-ing the other way round = %#x, want %#x", tc.name, flipped.words, want.words)
		}
		s.Or(other)
		if !s.Equal(want) {
			t.Errorf("%s: or-ing twice = %#x, want %#x", tc.name, s.words, want.words)
		}
		// The union contains both sides, which is the property the callers gate
		// on.
		if !s.Contains(NewSignature(width, tc.s...)) || !s.Contains(other) {
			t.Errorf("%s: %#x does not contain both sides", tc.name, s.words)
		}
		// The width is unchanged, so the result stays comparable to its operands.
		if got := s.BitWidth(); got != width {
			t.Errorf("%s: Or changed the width to %d, want %d", tc.name, got, width)
		}
	}
}

func TestSignatureEmpty(t *testing.T) {
	empty := NewSignature(128)
	full := NewSignature(128, "a", "b", "c")

	if !full.Contains(empty) {
		t.Errorf("a non-empty signature does not contain the empty one")
	}
	// The empty signature meets nothing, itself included: it is the one place
	// where Intersects is not Contains turned around.
	if full.Intersects(empty) || empty.Intersects(full) || empty.Intersects(NewSignature(128)) {
		t.Errorf("the empty signature intersects something")
	}
	if !full.Intersects(NewSignature(128, "a", "z")) {
		t.Errorf("signatures sharing the key a do not intersect")
	}
	if !empty.Contains(empty) || !empty.Equal(NewSignature(128)) {
		t.Errorf("the empty signature is not equal to itself")
	}
	if empty.Contains(full) {
		t.Errorf("the empty signature contains a non-empty one")
	}
	// The zero value is a valid, if unusable, width-zero signature.
	var zero Signature
	if !zero.Contains(&Signature{}) || zero.BitWidth() != 0 {
		t.Errorf("the zero Signature does not contain itself")
	}
}

func TestSignatureOrderAndDuplicates(t *testing.T) {
	a := NewSignature(256, "a", "b", "c")
	b := NewSignature(256, "c", "a", "b")
	c := NewSignature(256, "a", "a", "b", "c", "c", "c")
	if !a.Equal(b) {
		t.Errorf("signatures differ by key order")
	}
	if !a.Equal(c) {
		t.Errorf("signatures differ by duplicate keys")
	}
	// Width is part of equality, and a wider signature is not comparable at all.
	if a.Equal(NewSignature(512, "a", "b", "c")) {
		t.Errorf("signatures of different widths compare equal")
	}
}

// TestSignatureCoversEveryKey checks that every key's bit really lands in the
// vector: a signature must contain the single-key signature of each of its
// keys.
func TestSignatureCoversEveryKey(t *testing.T) {
	keys := []string{"", "a", "b", "carrot", "a-longer-key", "\x00\xff"}
	for _, bitWidth := range []uint{64, 65, 128, 1000} {
		sig := NewSignature(bitWidth, keys...)
		for _, k := range keys {
			if !sig.Contains(NewSignature(bitWidth, k)) {
				t.Errorf("width %d: signature of %v is missing key %q", bitWidth, keys, k)
			}
		}
	}
}

// TestSignatureNoFalseNegatives is the property that makes a Signature usable
// as a filter: whenever a really contains b, the signatures must agree. The
// converse is allowed to be wrong, and at width 64 with this key pool it
// regularly is, so it is only counted.
func TestSignatureNoFalseNegatives(t *testing.T) {
	next := randMaps(5)
	for _, bitWidth := range []uint{64, 1024} {
		falsePositives := 0
		for i := 0; i < 10000; i++ {
			am, bm := next(), next()
			a, b := sigOfKeys(bitWidth, am), sigOfKeys(bitWidth, bm)
			got, want := a.Contains(b), containsAllKeys(am, bm)
			if want && !got {
				t.Fatalf("width %d: signature of %v does not contain signature of %v, but the key set does",
					bitWidth, keysOf(am), keysOf(bm))
			}
			if got && !want {
				falsePositives++
			}
		}
		t.Logf("width %d: %d/10000 false positives", bitWidth, falsePositives)
	}
}

// TestSignatureIntersectsNoFalseNegatives is the same property for the gate
// Intersects is: whenever two key sets really share a key, the signatures must
// share a bit. As above, the converse is allowed to be wrong and is counted.
func TestSignatureIntersectsNoFalseNegatives(t *testing.T) {
	next := randMaps(6)
	for _, bitWidth := range []uint{64, 1024} {
		falsePositives := 0
		for i := 0; i < 10000; i++ {
			am, bm := next(), next()
			a, b := sigOfKeys(bitWidth, am), sigOfKeys(bitWidth, bm)
			got, want := a.Intersects(b), shareAKey(am, bm)
			if want && !got {
				t.Fatalf("width %d: signature of %v does not intersect signature of %v, but the key sets do",
					bitWidth, keysOf(am), keysOf(bm))
			}
			if got != b.Intersects(a) {
				t.Fatalf("width %d: Intersects is not symmetric over %v and %v",
					bitWidth, keysOf(am), keysOf(bm))
			}
			if got && !want {
				falsePositives++
			}
		}
		t.Logf("width %d: %d/10000 false positives", bitWidth, falsePositives)
	}
}

// sigOfKeys builds a Signature over the keys of m.
func sigOfKeys(bitWidth uint, m map[string]string) *Signature {
	return NewSignature(bitWidth, keysOf(m)...)
}

func keysOf(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return keys
}

// containsAllKeys is the obvious reference implementation of key containment.
func containsAllKeys(a, b map[string]string) bool {
	for k := range b {
		if _, ok := a[k]; !ok {
			return false
		}
	}
	return true
}

// shareAKey is the obvious reference implementation of key intersection.
func shareAKey(a, b map[string]string) bool {
	for k := range b {
		if _, ok := a[k]; ok {
			return true
		}
	}
	return false
}
