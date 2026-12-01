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
	"math/rand"
	"testing"
)

func TestMapKeyEncoding(t *testing.T) {
	for _, tc := range []struct {
		name string
		got  MapKey
		want MapKey
	}{
		{"empty K", newK().Comparable(), "K"},
		{"empty KV", newKV().Comparable(), "V"},
		{"one key", newK("foo").Comparable(), "K3:foo,"},
		{"one pair", newKV("foo", "1").Comparable(), "V3:foo=1:1,"},
		{"empty key", newK("").Comparable(), "K0:,"},
		{"empty value", newKV("foo", "").Comparable(), "V3:foo=0:,"},
		// The length prefix runs to two digits and beyond without anything
		// separating it from the string it counts, which is why the reader has to
		// stop at the ':' rather than after a fixed number of bytes.
		{"long key", newK("0123456789").Comparable(), "K10:0123456789,"},
		// Delimiters inside the strings. Neither is looked at, so neither can be
		// taken for the structure around it.
		{"delimiters in key", newK("a=b,c:d").Comparable(), "K7:a=b,c:d,"},
		{"delimiters in value", newKV("k", "a=b,c:d").Comparable(), "V1:k=7:a=b,c:d,"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.got; got != tc.want {
				t.Errorf("Comparable() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestMapKeyMultipleElements pins the order down as well as the encoding. Two
// keys are enough, and hash order is not the order they were given in, so the
// expectation is read off the stored order rather than assumed.
func TestMapKeyMultipleElements(t *testing.T) {
	s := newKV("foo", "1", "bar", "22")
	want := "V"
	for _, e := range s.kvs {
		want += fmt.Sprintf("%d:%s=%d:%s,", len(e.k), e.k, len(e.v), e.v)
	}
	if got := s.Comparable(); got != MapKey(want) {
		t.Errorf("Comparable() = %q, want %q", got, want)
	}
}

// TestMapKeyZeroValue: the zero MapKey belongs to no set, so a map with a
// missing entry cannot be mistaken for one holding the empty set.
func TestMapKeyZeroValue(t *testing.T) {
	var zero MapKey
	for _, got := range []MapKey{
		newK().Comparable(),
		newKV().Comparable(),
		newDK().Comparable(),
		newDKV().Comparable(),
	} {
		if got == zero {
			t.Errorf("Comparable() of an empty set = zero MapKey, want distinct")
		}
	}
}

// TestMapKeyDelimiterConfusion is the point of the length prefixes: contents
// that differ only in where the delimiters fall must not encode alike. Each pair
// below collides under a plain "k=v,k=v" join.
func TestMapKeyDelimiterConfusion(t *testing.T) {
	for _, tc := range []struct {
		name string
		a, b *KV
	}{
		{"= moved between key and value", newKV("a=b", "c"), newKV("a", "b=c")},
		{", moved between value and key", newKV("a", "1,b"), newKV("a", "1", "b", "")},
		{"pair split across the comma", newKV("a", "x", "b", "y"), newKV("a", "x,b=y")},
		{"empty value against a missing one", newKV("a", "", "b", ""), newKV("a", "=b=")},
		// A length prefix written into the data. The encoder counts bytes rather
		// than trusting what it finds, so "1:z" is three bytes of key and not a
		// prefix.
		{"length prefix in the key", newKV("1:z", "q"), newKV("1", ":z=1:q")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.a.Equal(tc.b) {
				t.Fatalf("test inputs are equal: %s and %s", dump(tc.a), dump(tc.b))
			}
			if got := tc.a.Comparable(); got == tc.b.Comparable() {
				t.Errorf("%s and %s both encode to %q, want distinct", dump(tc.a), dump(tc.b), got)
			}
		})
	}
}

// TestMapKeyAgreesWithEqual is the contract, over enough random sets to hit
// every relation among them: Comparable is equal exactly where Equal is true.
// Hash only promises the one direction, and the sets are small enough here that
// it holds in both, so the two are checked apart.
func TestMapKeyAgreesWithEqual(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	sets := make([]*KV, 0, 64)
	for range 64 {
		m := map[string]string{}
		for range rnd.Intn(6) {
			m[fmt.Sprintf("key-%d", rnd.Intn(8))] = fmt.Sprintf("value-%d", rnd.Intn(3))
		}
		sets = append(sets, fromMap(m))
	}

	for _, a := range sets {
		for _, b := range sets {
			want := a.Equal(b)
			if got := a.Comparable() == b.Comparable(); got != want {
				t.Errorf("%s.Comparable() == %s.Comparable() = %t, want %t (Equal)",
					dump(a), dump(b), got, want)
			}
			// Equal implies equal hashes; the converse is what Hash does not
			// promise and Comparable does.
			if want && a.Hash() != b.Hash() {
				t.Errorf("%s and %s are Equal but hash %d != %d",
					dump(a), dump(b), a.Hash(), b.Hash())
			}
		}
	}
}

// TestMapKeyAgreesWithEqualK is TestMapKeyAgreesWithEqual over K, whose sets
// differ in their keys alone.
func TestMapKeyAgreesWithEqualK(t *testing.T) {
	rnd := rand.New(rand.NewSource(1))
	sets := make([]*K, 0, 64)
	for range 64 {
		m := map[string]struct{}{}
		for range rnd.Intn(6) {
			m[fmt.Sprintf("key-%d", rnd.Intn(8))] = struct{}{}
		}
		sets = append(sets, fromSet(m))
	}

	for _, a := range sets {
		for _, b := range sets {
			want := a.Equal(b)
			if got := a.Comparable() == b.Comparable(); got != want {
				t.Errorf("%s.Comparable() == %s.Comparable() = %t, want %t (Equal)",
					dumpK(a), dumpK(b), got, want)
			}
		}
	}
}

// TestMapKeyIgnoresInsertionOrder: the elements are encoded in stored order,
// which is fixed by the contents, so the order the constructor saw cannot reach
// the encoding.
func TestMapKeyIgnoresInsertionOrder(t *testing.T) {
	want := newKV("a", "1", "b", "2", "c", "3").Comparable()
	for _, order := range [][]string{
		{"c", "3", "b", "2", "a", "1"},
		{"b", "2", "a", "1", "c", "3"},
		{"c", "3", "a", "1", "b", "2"},
	} {
		if got := newKV(order...).Comparable(); got != want {
			t.Errorf("newKV(%v).Comparable() = %q, want %q", order, got, want)
		}
	}

	wantK := newK("a", "b", "c").Comparable()
	for _, order := range [][]string{{"c", "b", "a"}, {"b", "c", "a"}} {
		if got := newK(order...).Comparable(); got != wantK {
			t.Errorf("newK(%v).Comparable() = %q, want %q", order, got, wantK)
		}
	}
}

// TestMapKeySeparatesTypes: a K and a KV over analogous contents must not
// encode alike, so that a map holding both keeps them apart.
func TestMapKeySeparatesTypes(t *testing.T) {
	for _, tc := range []struct {
		name string
		k    *K
		kv   *KV
	}{
		{"empty", newK(), newKV()},
		{"empty values", newK("a", "b"), newKV("a", "", "b", "")},
		// The keys of the KV read back as the K's keys once the "=" is taken for
		// part of a key, which is the collision the tag rules out.
		{"value folded into the key", newK("a=1"), newKV("a", "1")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.k.Comparable(); got == tc.kv.Comparable() {
				t.Errorf("%s and %s both encode to %q, want distinct",
					dumpK(tc.k), dump(tc.kv), got)
			}
		})
	}
}

// TestMapKeyMatchesDynamic: the signature width is not contents, so the dynamic
// forms encode as the fixed ones do, at any width. This is the same relation
// Hash holds, and it is checked alongside.
func TestMapKeyMatchesDynamic(t *testing.T) {
	keys := []string{"a", "b", "c"}
	pairs := []string{"a", "1", "b", "2", "c", "3"}

	wantK := newK(keys...).Comparable()
	wantKV := newKV(pairs...).Comparable()
	for _, bitWidth := range []uint{8, 64, testWidth, 1024} {
		dk := newDKAt(bitWidth, keys...)
		if got := dk.Comparable(); got != wantK {
			t.Errorf("width %d: DK.Comparable() = %q, want %q (K)", bitWidth, got, wantK)
		}
		if got, want := dk.Hash(), newK(keys...).Hash(); got != want {
			t.Errorf("width %d: DK.Hash() = %d, want %d (K)", bitWidth, got, want)
		}

		dkv := newDKVAt(bitWidth, pairs...)
		if got := dkv.Comparable(); got != wantKV {
			t.Errorf("width %d: DKV.Comparable() = %q, want %q (KV)", bitWidth, got, wantKV)
		}
		if got, want := dkv.Hash(), newKV(pairs...).Hash(); got != want {
			t.Errorf("width %d: DKV.Hash() = %d, want %d (KV)", bitWidth, got, want)
		}
	}
}

// TestMapKeyAsMapKey is what the whole thing is for: distinct contents index
// distinct entries, and a set built again reaches the entry the first one made.
func TestMapKeyAsMapKey(t *testing.T) {
	counts := map[MapKey]int{}
	for _, s := range []*KV{
		newKV("a", "1"),
		newKV("a", "1"),
		newKV("a", "2"),
		newKV("a", "1", "b", "2"),
		newKV("b", "2", "a", "1"),
		newKV(),
	} {
		counts[s.Comparable()]++
	}

	// Four distinct contents among the six, and the two that repeat land on the
	// entry their twin made rather than on one of their own.
	want := []struct {
		s *KV
		n int
	}{
		{newKV("a", "1"), 2},
		{newKV("a", "2"), 1},
		{newKV("b", "2", "a", "1"), 2},
		{newKV(), 1},
	}
	if got := len(counts); got != len(want) {
		t.Fatalf("len(counts) = %d, want %d: %v", got, len(want), counts)
	}
	for _, w := range want {
		if got := counts[w.s.Comparable()]; got != w.n {
			t.Errorf("counts[%s] = %d, want %d", dump(w.s), got, w.n)
		}
	}
}

func TestDecLen(t *testing.T) {
	for _, tc := range []struct {
		n    int
		want int
	}{
		{0, 1}, {1, 1}, {9, 1}, {10, 2}, {99, 2}, {100, 3}, {999, 3}, {1000, 4},
	} {
		if got := decLen(tc.n); got != tc.want {
			t.Errorf("decLen(%d) = %d, want %d", tc.n, got, tc.want)
		}
		if got, want := decLen(tc.n), len(fmt.Sprint(tc.n)); got != want {
			t.Errorf("decLen(%d) = %d, want %d (strconv)", tc.n, got, want)
		}
	}
}

// TestMapKeySizeIsExact checks the sizing pass against what the fill pass
// writes. It is not a correctness property -- a wrong size only costs a regrow
// -- but nothing else would notice if the two drifted apart.
func TestMapKeySizeIsExact(t *testing.T) {
	k := newK("a", "bb", "ccc", "")
	n := 1
	for _, e := range k.ks {
		n += decLen(len(e.k)) + len(e.k) + 2
	}
	if got := len(k.Comparable()); got != n {
		t.Errorf("len(K.Comparable()) = %d, want %d (the size Grow was given)", got, n)
	}

	s := newKV("a", "1", "bb", "", "ccc", "333")
	n = 1
	for _, e := range s.kvs {
		n += decLen(len(e.k)) + len(e.k) + decLen(len(e.v)) + len(e.v) + 4
	}
	if got := len(s.Comparable()); got != n {
		t.Errorf("len(KV.Comparable()) = %d, want %d (the size Grow was given)", got, n)
	}
}

func BenchmarkComparable(b *testing.B) {
	for _, n := range []int{1, 8, 64} {
		s := benchSet(n)
		b.Run(fmt.Sprintf("Comparable/%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = s.Comparable()
			}
		})
		b.Run(fmt.Sprintf("Hash/%d", n), func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				_ = s.Hash()
			}
		})
	}
}
