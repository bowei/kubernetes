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
	"slices"
	"sort"
	"testing"

	"k8s.io/apimachinery/pkg/labels/internal/kvec/sig"
)

// testWidth is the signature width the DK/DKV tests build at unless they are
// testing the width itself. It is Fixed128Bits so that the cross-checks against
// K and KV compare two implementations of the same gate rather than two
// differently sized ones.
const testWidth = sig.Fixed128Bits

// newDK builds a DK from the given keys, at testWidth.
func newDK(keys ...string) *DK {
	return NewDK(testWidth, func(yield func(k string) bool) {
		for _, k := range keys {
			if !yield(k) {
				return
			}
		}
	}, len(keys))
}

// dkFromSet builds a DK from m at the given width. Map iteration order is
// unspecified, so this also exercises the constructor's independence from
// insertion order.
func dkFromSet(bitWidth uint, m map[string]struct{}) *DK {
	return NewDK(bitWidth, func(yield func(k string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}, len(m))
}

// newDKV builds a DKV from alternating key, value arguments, at testWidth.
func newDKV(kvs ...string) *DKV {
	return NewDKV(testWidth, func(yield func(k, v string) bool) {
		for i := 0; i < len(kvs); i += 2 {
			if !yield(kvs[i], kvs[i+1]) {
				return
			}
		}
	}, len(kvs)/2)
}

// dkvFromMap builds a DKV from m at the given width.
func dkvFromMap(bitWidth uint, m map[string]string) *DKV {
	return NewDKV(bitWidth, func(yield func(k, v string) bool) {
		for k, v := range m {
			if !yield(k, v) {
				return
			}
		}
	}, len(m))
}

// keySet is the key set of m, for driving the DK tests from the same generator
// the DKV tests use.
func keySet(m map[string]string) map[string]struct{} {
	s := make(map[string]struct{}, len(m))
	for k := range m {
		s[k] = struct{}{}
	}
	return s
}

func TestDKNew(t *testing.T) {
	s := newDK("c", "a", "b")
	if got, want := s.Len(), 3; got != want {
		t.Fatalf("Len() = %d, want %d", got, want)
	}
	if got, want := s.BitWidth(), uint(testWidth); got != want {
		t.Errorf("BitWidth() = %d, want %d", got, want)
	}
	if !slices.IsSortedFunc(s.ks, kCmp) {
		t.Errorf("ks = %v, want sorted by kCmp", s.ks)
	}
	empty := sig.NewSignature(testWidth)
	if s.ksig.Equal(empty) {
		t.Errorf("ksig = 0, want non-zero")
	}
}

func TestDKVNew(t *testing.T) {
	s := newDKV("c", "3", "a", "1", "b", "2")
	if got, want := s.Len(), 3; got != want {
		t.Fatalf("Len() = %d, want %d", got, want)
	}
	if got, want := s.BitWidth(), uint(testWidth); got != want {
		t.Errorf("BitWidth() = %d, want %d", got, want)
	}
	if !slices.IsSortedFunc(s.kvs, kvCmp) {
		t.Errorf("kvs = %v, want sorted by kvCmp", s.kvs)
	}
	empty := sig.NewSignature(testWidth)
	if s.ksig.Equal(empty) {
		t.Errorf("ksig = 0, want non-zero")
	}
	if s.kvsig.Equal(empty) {
		t.Errorf("kvsig = 0, want non-zero")
	}
}

// TestDKVBitWidthIsRounded pins the constructors to NewSignature's rounding
// rather than to the width the caller asked for.
func TestDKVBitWidthIsRounded(t *testing.T) {
	for _, tc := range []struct {
		asked, want uint
	}{
		{0, 64},
		{1, 64},
		{64, 64},
		{65, 128},
		{128, 128},
		{129, 256},
		{1000, 1024},
	} {
		if got := newDKAt(tc.asked, "a", "b").BitWidth(); got != tc.want {
			t.Errorf("NewDK(%d, ...).BitWidth() = %d, want %d", tc.asked, got, tc.want)
		}
		if got := newDKVAt(tc.asked, "a", "1").BitWidth(); got != tc.want {
			t.Errorf("NewDKV(%d, ...).BitWidth() = %d, want %d", tc.asked, got, tc.want)
		}
	}
}

func newDKAt(bitWidth uint, keys ...string) *DK {
	return NewDK(bitWidth, func(yield func(k string) bool) {
		for _, k := range keys {
			if !yield(k) {
				return
			}
		}
	}, len(keys))
}

func newDKVAt(bitWidth uint, kvs ...string) *DKV {
	return NewDKV(bitWidth, func(yield func(k, v string) bool) {
		for i := 0; i < len(kvs); i += 2 {
			if !yield(kvs[i], kvs[i+1]) {
				return
			}
		}
	}, len(kvs)/2)
}

func TestDKVEmpty(t *testing.T) {
	dk, dkv := newDK(), newDKV()
	if got := dk.Len(); got != 0 {
		t.Errorf("DK.Len() = %d, want 0", got)
	}
	if got := dkv.Len(); got != 0 {
		t.Errorf("DKV.Len() = %d, want 0", got)
	}
	// The empty set contains only the empty set, and every set contains it.
	if !dk.Contains(newDK()) {
		t.Errorf("empty DK does not contain the empty DK")
	}
	if dk.Contains(newDK("a")) {
		t.Errorf("empty DK contains {a}")
	}
	if !newDK("a").Contains(newDK()) {
		t.Errorf("{a} does not contain the empty DK")
	}
	if !dkv.Contains(newDKV()) {
		t.Errorf("empty DKV does not contain the empty DKV")
	}
	if dkv.Contains(newDKV("a", "1")) {
		t.Errorf("empty DKV contains {a=1}")
	}
	if !newDKV("a", "1").Contains(newDKV()) {
		t.Errorf("{a=1} does not contain the empty DKV")
	}
	// The empty set meets nothing, itself included -- the one place where
	// Intersects is not simply Contains turned around.
	if dk.Intersects(newDK()) || dk.Intersects(newDK("a")) || newDK("a").Intersects(dk) {
		t.Errorf("empty DK intersects something")
	}
	if dkv.Intersects(newDKV()) || dkv.Intersects(newDKV("a", "1")) || newDKV("a", "1").Intersects(dkv) {
		t.Errorf("empty DKV intersects something")
	}
	// No keys is vacuously true, even of the empty set.
	if !dk.ContainsKeys() || !dkv.ContainsKeys() {
		t.Errorf("ContainsKeys() on an empty set = false, want true")
	}
	if dk.Has("a") {
		t.Errorf("empty DK has key a")
	}
	if _, ok := dkv.Get("a"); ok {
		t.Errorf("empty DKV has key a")
	}
}

// TestDKMirrorsK cross-checks DK against K over random sets: at equal width the
// two differ only in how the signature is stored, so every answer must agree.
func TestDKMirrorsK(t *testing.T) {
	next := randMaps(11)
	for i := 0; i < 10000; i++ {
		am, bm := keySet(next()), keySet(next())
		a, b := dkFromSet(testWidth, am), dkFromSet(testWidth, bm)
		ka, kb := fromSet(am), fromSet(bm)

		if got, want := a.Contains(b), ka.Contains(kb); got != want {
			t.Fatalf("%v.Contains(%v) = %t, want %t (K)", am, bm, got, want)
		}
		if got, want := a.Intersects(b), ka.Intersects(kb); got != want {
			t.Fatalf("%v.Intersects(%v) = %t, want %t (K)", am, bm, got, want)
		}
		if got, want := a.Intersects(b), intersectsSlowK(am, bm); got != want {
			t.Fatalf("%v.Intersects(%v) = %t, want %t (reference)", am, bm, got, want)
		}
		if got, want := a.Equal(b), ka.Equal(kb); got != want {
			t.Fatalf("%v.Equal(%v) = %t, want %t (K)", am, bm, got, want)
		}
		if got, want := a.Hash(), ka.Hash(); got != want {
			t.Fatalf("%v.Hash() = %#x, want %#x (K)", am, got, want)
		}
		if got, want := a.Len(), ka.Len(); got != want {
			t.Fatalf("%v.Len() = %d, want %d (K)", am, got, want)
		}
		for _, k := range []string{"", "a", "b", "c", "absent", "a-longer-key"} {
			if got, want := a.Has(k), ka.Has(k); got != want {
				t.Fatalf("%v.Has(%q) = %t, want %t (K)", am, k, got, want)
			}
		}
		keys := sortedKeys(bm)
		if got, want := a.ContainsKeys(keys...), ka.ContainsKeys(keys...); got != want {
			t.Fatalf("%v.ContainsKeys(%v) = %t, want %t (K)", am, keys, got, want)
		}
	}
}

// TestDKVMirrorsKV cross-checks DKV against KV over random maps, as
// TestDKMirrorsK does for the key-only pair.
func TestDKVMirrorsKV(t *testing.T) {
	next := randMaps(12)
	for i := 0; i < 10000; i++ {
		am, bm := next(), next()
		a, b := dkvFromMap(testWidth, am), dkvFromMap(testWidth, bm)
		ka, kb := fromMap(am), fromMap(bm)

		if got, want := a.Contains(b), ka.Contains(kb); got != want {
			t.Fatalf("%v.Contains(%v) = %t, want %t (KV)", am, bm, got, want)
		}
		if got, want := a.Contains(b), containsSlow(am, bm); got != want {
			t.Fatalf("%v.Contains(%v) = %t, want %t (reference)", am, bm, got, want)
		}
		if got, want := a.Intersects(b), ka.Intersects(kb); got != want {
			t.Fatalf("%v.Intersects(%v) = %t, want %t (KV)", am, bm, got, want)
		}
		if got, want := a.Intersects(b), intersectsSlow(am, bm); got != want {
			t.Fatalf("%v.Intersects(%v) = %t, want %t (reference)", am, bm, got, want)
		}
		if got, want := a.Equal(b), ka.Equal(kb); got != want {
			t.Fatalf("%v.Equal(%v) = %t, want %t (KV)", am, bm, got, want)
		}
		if got, want := a.Hash(), ka.Hash(); got != want {
			t.Fatalf("%v.Hash() = %#x, want %#x (KV)", am, got, want)
		}
		for k, v := range am {
			gotV, gotOK := a.Get(k)
			if !gotOK || gotV != v {
				t.Fatalf("%v.Get(%q) = %q, %t, want %q, true", am, k, gotV, gotOK, v)
			}
		}
		if _, ok := a.Get("absent"); ok {
			t.Fatalf("%v.Get(\"absent\") reported a hit", am)
		}
		keys := sortedKeys(bm)
		if got, want := a.ContainsKeys(keys...), ka.ContainsKeys(keys...); got != want {
			t.Fatalf("%v.ContainsKeys(%v) = %t, want %t (KV)", am, keys, got, want)
		}
	}
}

// TestDKUnionMirrorsK cross-checks DK.Union against K.Union over random sets,
// as TestDKMirrorsK does for the read-only operations.
func TestDKUnionMirrorsK(t *testing.T) {
	next := randMaps(21)
	for i := 0; i < 10000; i++ {
		am, bm := keySet(next()), keySet(next())
		a, b := dkFromSet(testWidth, am), dkFromSet(testWidth, bm)

		got := a.Union(b)
		want := dkFromSet(testWidth, unionSlowK(am, bm))
		if !got.Equal(want) {
			t.Fatalf("%v.Union(%v) = %v, want %v", am, bm, got.ks, want.ks)
		}
		// The union a K would have built, element for element and hash for hash.
		if kgot, kwant := fromSet(am).Union(fromSet(bm)), fromSet(unionSlowK(am, bm)); !kwant.Equal(kgot) {
			t.Fatalf("%v.Union(%v) = %s, want %s (K)", am, bm, dumpK(kgot), dumpK(kwant))
		}
		if gotHash, wantHash := got.Hash(), fromSet(am).Union(fromSet(bm)).Hash(); gotHash != wantHash {
			t.Fatalf("%v.Union(%v).Hash() = %#x, want %#x (K)", am, bm, gotHash, wantHash)
		}
		if gotWidth, wantWidth := got.BitWidth(), a.BitWidth(); gotWidth != wantWidth {
			t.Fatalf("union has width %d, want the receiver's %d", gotWidth, wantWidth)
		}
		// Neither operand was modified. A Signature holds its bits in a slice, so
		// a union that copied the header rather than allocating would write its
		// merged bits straight into the receiver.
		if !a.Equal(dkFromSet(testWidth, am)) || !b.Equal(dkFromSet(testWidth, bm)) {
			t.Fatalf("Union modified an operand: %v, %v, want %v, %v", a.ks, b.ks, am, bm)
		}
	}
}

// TestDKVUnionMirrorsKV cross-checks DKV.Union against KV.Union over random
// maps, as TestDKUnionMirrorsK does for the key-only pair.
func TestDKVUnionMirrorsKV(t *testing.T) {
	next := randMaps(22)
	for i := 0; i < 10000; i++ {
		am, bm := next(), next()
		a, b := dkvFromMap(testWidth, am), dkvFromMap(testWidth, bm)

		got := a.Union(b)
		want := dkvFromMap(testWidth, unionSlow(am, bm))
		if !got.Equal(want) {
			t.Fatalf("%v.Union(%v) = %v, want %v", am, bm, got.kvs, want.kvs)
		}
		if kvgot, kvwant := fromMap(am).Union(fromMap(bm)), fromMap(unionSlow(am, bm)); !kvwant.Equal(kvgot) {
			t.Fatalf("%v.Union(%v) = %s, want %s (KV)", am, bm, dump(kvgot), dump(kvwant))
		}
		if gotHash, wantHash := got.Hash(), fromMap(am).Union(fromMap(bm)).Hash(); gotHash != wantHash {
			t.Fatalf("%v.Union(%v).Hash() = %#x, want %#x (KV)", am, bm, gotHash, wantHash)
		}
		if gotWidth, wantWidth := got.BitWidth(), a.BitWidth(); gotWidth != wantWidth {
			t.Fatalf("union has width %d, want the receiver's %d", gotWidth, wantWidth)
		}
		// The receiver's value stands on every key the two share.
		for k, v := range am {
			if gotV, ok := got.Get(k); !ok || gotV != v {
				t.Fatalf("%v.Union(%v).Get(%q) = %q, %t, want %q, true", am, bm, k, gotV, ok, v)
			}
		}
		// Neither operand was modified; see TestDKUnionMirrorsK on why the
		// signature makes this worth stating.
		if !a.Equal(dkvFromMap(testWidth, am)) || !b.Equal(dkvFromMap(testWidth, bm)) {
			t.Fatalf("Union modified an operand: %v, %v, want %v, %v", a.kvs, b.kvs, am, bm)
		}
	}
}

// TestDKVUnionWidthDoesNotChangeAnswers is TestDKVWidthDoesNotChangeAnswers for
// Union: the width tunes the gate and nothing else, so the merged elements are
// the same at every width, including one the keys saturate.
func TestDKVUnionWidthDoesNotChangeAnswers(t *testing.T) {
	next := randMaps(23)
	for i := 0; i < 2000; i++ {
		am, bm := next(), next()
		wantM := unionSlow(am, bm)
		for _, w := range []uint{64, 128, 256, 4096} {
			a, b := dkvFromMap(w, am), dkvFromMap(w, bm)
			if got, want := a.Union(b), dkvFromMap(w, wantM); !got.Equal(want) {
				t.Fatalf("width %d: %v.Union(%v) = %v, want %v", w, am, bm, got.kvs, want.kvs)
			}
			ak, bk := dkFromSet(w, keySet(am)), dkFromSet(w, keySet(bm))
			if got, want := ak.Union(bk), dkFromSet(w, keySet(wantM)); !got.Equal(want) {
				t.Fatalf("width %d: keys of %v union keys of %v = %v, want %v", w, am, bm, got.ks, want.ks)
			}
		}
	}
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// TestDKVWidthDoesNotChangeAnswers is the point of the dynamic variants: the
// width tunes how often the signature gate rejects, and nothing else. Every
// width must give the same answers, including one narrow enough that the keys
// saturate it and the gate rejects nothing at all.
func TestDKVWidthDoesNotChangeAnswers(t *testing.T) {
	next := randMaps(13)
	for i := 0; i < 2000; i++ {
		am, bm := next(), next()
		want := containsSlow(am, bm)
		wantEq := len(am) == len(bm) && want
		wantMeet := intersectsSlow(am, bm)
		for _, w := range []uint{64, 128, 256, 4096} {
			a, b := dkvFromMap(w, am), dkvFromMap(w, bm)
			if got := a.Contains(b); got != want {
				t.Fatalf("width %d: %v.Contains(%v) = %t, want %t", w, am, bm, got, want)
			}
			if got := a.Intersects(b); got != wantMeet {
				t.Fatalf("width %d: %v.Intersects(%v) = %t, want %t", w, am, bm, got, wantMeet)
			}
			if got := a.Equal(b); got != wantEq {
				t.Fatalf("width %d: %v.Equal(%v) = %t, want %t", w, am, bm, got, wantEq)
			}
			ak, bk := dkFromSet(w, keySet(am)), dkFromSet(w, keySet(bm))
			wantK := containsKeysSlow(am, bm)
			if got := ak.Contains(bk); got != wantK {
				t.Fatalf("width %d: keys of %v contains keys of %v = %t, want %t", w, am, bm, got, wantK)
			}
			wantMeetK := intersectsSlowK(keySet(am), keySet(bm))
			if got := ak.Intersects(bk); got != wantMeetK {
				t.Fatalf("width %d: keys of %v intersects keys of %v = %t, want %t", w, am, bm, got, wantMeetK)
			}
		}
	}
}

func containsKeysSlow(a, b map[string]string) bool {
	for k := range b {
		if _, ok := a[k]; !ok {
			return false
		}
	}
	return true
}

// TestDKVMismatchedWidthPanics pins the precondition Signature.Contains and
// Signature.Intersects enforce: a comparison across widths has no answer that
// keeps the gate one-sided, so it must fail loudly rather than guess.
func TestDKVMismatchedWidthPanics(t *testing.T) {
	for _, tc := range []struct {
		name string
		call func()
	}{
		{"DK.Contains", func() { newDKAt(64, "a").Contains(newDKAt(256, "a")) }},
		{"DK.Intersects", func() { newDKAt(64, "a").Intersects(newDKAt(256, "a")) }},
		{"DKV.Contains", func() { newDKVAt(64, "a", "1").Contains(newDKVAt(256, "a", "1")) }},
		{"DKV.Intersects", func() { newDKVAt(64, "a", "1").Intersects(newDKVAt(256, "a", "1")) }},
		// Union has the same precondition for the same reason: the merged
		// elements have no signature the two widths could share.
		{"DK.Union", func() { newDKAt(64, "a").Union(newDKAt(256, "a")) }},
		{"DKV.Union", func() { newDKVAt(64, "a", "1").Union(newDKVAt(256, "a", "1")) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Errorf("%s across widths did not panic", tc.name)
				}
			}()
			tc.call()
		})
	}
}

// TestDKVUnequalAcrossWidths covers Equal, which is defined across widths
// instead of panicking: it reports unequal, as the signatures cannot agree.
func TestDKVUnequalAcrossWidths(t *testing.T) {
	if newDKAt(64, "a").Equal(newDKAt(256, "a")) {
		t.Errorf("DKs of different widths compared equal")
	}
	if newDKVAt(64, "a", "1").Equal(newDKVAt(256, "a", "1")) {
		t.Errorf("DKVs of different widths compared equal")
	}
}

// TestDKVSignatureCoversEveryElement checks that every element's bit really
// lands in the signature, at every width. A fold that disagreed with the
// allocated width would silently drop most elements.
func TestDKVSignatureCoversEveryElement(t *testing.T) {
	next := randMaps(14)
	for i := 0; i < 500; i++ {
		m := next()
		for _, w := range []uint{64, 128, 1024} {
			s := dkvFromMap(w, m)
			for _, e := range s.kvs {
				if !s.ksig.Has(e.khash) {
					t.Fatalf("width %d: %v: ksig is missing the bit for key %q", w, m, e.k)
				}
				if !s.kvsig.Has(e.kvhash()) {
					t.Fatalf("width %d: %v: kvsig is missing the bit for %s=%s", w, m, e.k, e.v)
				}
			}
			k := dkFromSet(w, keySet(m))
			for _, e := range k.ks {
				if !k.ksig.Has(e.khash) {
					t.Fatalf("width %d: %v: DK ksig is missing the bit for key %q", w, m, e.k)
				}
			}
		}
	}
}

// TestDKVWiderSignatureRejectsMore is the reason to reach for the dynamic
// variants: on a set large enough to saturate 128 bits, a wider signature keeps
// rejecting absent keys where the fixed one has given up. It asserts only the
// direction, as the rate depends on the hash.
func TestDKVWiderSignatureRejectsMore(t *testing.T) {
	const n = 2048
	keys := make([]string, n)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%06d", i)
	}
	probes := make([]string, 4096)
	for i := range probes {
		probes[i] = fmt.Sprintf("absent-%06d", i)
	}

	var prev float64
	for _, w := range []uint{128, 1024, 8192, 65536} {
		s := NewDK(w, func(yield func(k string) bool) {
			for _, k := range keys {
				if !yield(k) {
					return
				}
			}
		}, len(keys))

		rejected := 0
		for _, p := range probes {
			if !s.ksig.Has(makeK(p).khash) {
				rejected++
			}
		}
		rate := float64(rejected) / float64(len(probes))
		t.Logf("width %6d: ksig rejects %5.1f%% of absent keys", w, 100*rate)
		if rate < prev {
			t.Errorf("width %d: rejection rate %.3f fell below %.3f; a wider signature should only reject more", w, rate, prev)
		}
		prev = rate
	}
	if prev < 0.5 {
		t.Errorf("widest signature rejects only %.1f%% of absent keys, want a clear majority", 100*prev)
	}
}

// TestDKVContainsRandomLopsided covers the search Contains falls back to once
// it has skipped gallopAfter elements in a row. randMaps draws from too small a
// pool to produce a run that long, so the sets here are wide and the subset is
// drawn thinly.
func TestDKVContainsRandomLopsided(t *testing.T) {
	rng := rand.New(rand.NewSource(15))
	keys := make([]string, 200)
	for i := range keys {
		keys[i] = fmt.Sprintf("key-%03d", i)
	}

	for i := 0; i < 200; i++ {
		am := map[string]string{}
		for _, k := range keys {
			if rng.Intn(2) == 0 {
				am[k] = fmt.Sprintf("v%d", rng.Intn(4))
			}
		}
		// Draw the subset thinly, so long stretches of a sit between its pairs.
		bm := map[string]string{}
		for k, v := range am {
			if rng.Intn(16) == 0 {
				bm[k] = v
			}
		}
		// Half the time, corrupt one pair so the answer is not always true.
		if rng.Intn(2) == 0 && len(bm) > 0 {
			for k := range bm {
				bm[k] += "!"
				break
			}
		}

		a, b := dkvFromMap(1024, am), dkvFromMap(1024, bm)
		if got, want := a.Contains(b), containsSlow(am, bm); got != want {
			t.Fatalf("Contains = %t, want %t (a=%d pairs, b=%d pairs)", got, want, len(am), len(bm))
		}
		// Intersects gallops on whichever side is running ahead, so it is run
		// both ways round here.
		if got, want := a.Intersects(b), intersectsSlow(am, bm); got != want {
			t.Fatalf("Intersects = %t, want %t (a=%d pairs, b=%d pairs)", got, want, len(am), len(bm))
		}
		if got, want := b.Intersects(a), intersectsSlow(am, bm); got != want {
			t.Fatalf("reversed Intersects = %t, want %t (a=%d pairs, b=%d pairs)", got, want, len(am), len(bm))
		}

		ak, bk := dkFromSet(1024, keySet(am)), dkFromSet(1024, keySet(bm))
		if got, want := ak.Contains(bk), containsKeysSlow(am, bm); got != want {
			t.Fatalf("DK Contains = %t, want %t (a=%d keys, b=%d keys)", got, want, len(am), len(bm))
		}
		wantMeetK := intersectsSlowK(keySet(am), keySet(bm))
		if got := ak.Intersects(bk); got != wantMeetK {
			t.Fatalf("DK Intersects = %t, want %t (a=%d keys, b=%d keys)", got, wantMeetK, len(am), len(bm))
		}
		if got := bk.Intersects(ak); got != wantMeetK {
			t.Fatalf("reversed DK Intersects = %t, want %t (a=%d keys, b=%d keys)", got, wantMeetK, len(am), len(bm))
		}
	}
}
