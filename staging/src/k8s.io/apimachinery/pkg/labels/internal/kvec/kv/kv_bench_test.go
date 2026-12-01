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
	"slices"
	"testing"
)

func benchSet(n int) *KV {
	return NewKV(func(yield func(k, v string) bool) {
		for i := 0; i < n; i++ {
			if !yield(fmt.Sprintf("key-%04d", i), fmt.Sprintf("value-%04d", i*7)) {
				return
			}
		}
	}, n)
}

func BenchmarkContains(b *testing.B) {
	big := benchSet(64)
	hit := newKV("key-0016", "value-0112", "key-0017", "value-0119")
	miss := newKV("key-1000", "value-0007", "key-1001", "value-0014")
	if !big.Contains(hit) || big.Contains(miss) {
		b.Fatal("benchmark inputs are wrong")
	}

	b.Run("hit", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if !big.Contains(hit) {
				b.Fatal("want contains")
			}
		}
	})
	b.Run("miss", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if big.Contains(miss) {
				b.Fatal("want !contains")
			}
		}
	})
}

// BenchmarkIntersects is the Contains benchmark above over the same inputs, so
// that the two are directly comparable. The hit is the interesting case: it
// stops at the first shared pair rather than walking the whole of other, so
// where it lands in the merge is most of the cost.
func BenchmarkIntersects(b *testing.B) {
	big := benchSet(64)
	// Early and late say where the shared pair sits in hash order, which is
	// unrelated to the numbering of the keys; both are read off the merge below.
	hit := newKV("key-0016", "value-0112", "key-0017", "value-0119")
	miss := newKV("key-1000", "value-0007", "key-1001", "value-0014")
	// Same keys as hit, wrong values: the merge finds them and rejects both, so
	// this is the miss that the signatures cannot gate.
	sameKeys := newKV("key-0016", "wrong", "key-0017", "wrong")
	if !big.Intersects(hit) || big.Intersects(miss) || big.Intersects(sameKeys) {
		b.Fatal("benchmark inputs are wrong")
	}

	b.Run("hit", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if !big.Intersects(hit) {
				b.Fatal("want intersects")
			}
		}
	})
	b.Run("miss", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if big.Intersects(miss) {
				b.Fatal("want !intersects")
			}
		}
	})
	b.Run("miss/shared keys", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if big.Intersects(sameKeys) {
				b.Fatal("want !intersects")
			}
		}
	})
}

// benchSizes are the element counts used by the pairwise benchmarks.
var benchSizes = []struct {
	name string
	n    int
}{
	{"1k", 1_000},
	{"10k", 10_000},
	{"100k", 100_000},
	{"1M", 1_000_000},
}

// BenchmarkContainsPairwise times Contains for every pair of sizes. benchSet(m)
// is a prefix of benchSet(n) for m <= n, so those calls are genuine hits that
// run the merge to completion; the calls where other is the larger set are
// rejected on the length check and measure the early exit.
//
// At these sizes both signatures are saturated on both sides, so they never
// reject: this is the case where the merge has to do the work.
func BenchmarkContainsPairwise(b *testing.B) {
	sets := make(map[int]*KV, len(benchSizes))
	for _, s := range benchSizes {
		sets[s.n] = benchSet(s.n)
	}

	for _, s := range benchSizes {
		for _, o := range benchSizes {
			big, other := sets[s.n], sets[o.n]
			want := o.n <= s.n
			if got := big.Contains(other); got != want {
				b.Fatalf("%s.Contains(%s) = %t, want %t", s.name, o.name, got, want)
			}
			b.Run(fmt.Sprintf("s=%s/other=%s", s.name, o.name), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if big.Contains(other) != want {
						b.Fatal("wrong result")
					}
				}
			})
		}
	}
}

// BenchmarkIntersectsPairwise times Intersects for every pair of sizes, against
// BenchmarkContainsPairwise over the same sets. benchSet(m) is a prefix of
// benchSet(n) for m <= n, so every pair here shares its first pair in key order
// and the merge stops there; there is no length check to exit on, so both
// triangles do the same work.
func BenchmarkIntersectsPairwise(b *testing.B) {
	sets := make(map[int]*KV, len(benchSizes))
	for _, s := range benchSizes {
		sets[s.n] = benchSet(s.n)
	}

	for _, s := range benchSizes {
		for _, o := range benchSizes {
			big, other := sets[s.n], sets[o.n]
			if !big.Intersects(other) {
				b.Fatalf("%s.Intersects(%s) = false, want true", s.name, o.name)
			}
			b.Run(fmt.Sprintf("s=%s/other=%s", s.name, o.name), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if !big.Intersects(other) {
						b.Fatal("wrong result")
					}
				}
			})
		}
	}
}

// BenchmarkIntersectsDisjoint is the case the pairwise benchmark cannot reach:
// two sets that share nothing, so the merge runs to the end of the shorter side
// galloping on both. The signatures saturate at these sizes and so do not
// reject.
func BenchmarkIntersectsDisjoint(b *testing.B) {
	for _, s := range benchSizes {
		evens := NewKV(func(yield func(k, v string) bool) {
			for i := 0; i < s.n; i += 2 {
				if !yield(fmt.Sprintf("key-%07d", i), "v") {
					return
				}
			}
		}, s.n/2)
		odds := NewKV(func(yield func(k, v string) bool) {
			for i := 1; i < s.n; i += 2 {
				if !yield(fmt.Sprintf("key-%07d", i), "v") {
					return
				}
			}
		}, s.n/2)
		if evens.Intersects(odds) {
			b.Fatalf("%s: disjoint sets report an intersection", s.name)
		}
		b.Run(s.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				if evens.Intersects(odds) {
					b.Fatal("wrong result")
				}
			}
		})
	}
}

// benchSetFrom is benchSet offset by start, for building a set disjoint from
// it. The keys interleave in hash order regardless, so the offset changes what
// the merge holds, not how it walks.
func benchSetFrom(start, n int) *KV {
	return NewKV(func(yield func(k, v string) bool) {
		for i := start; i < start+n; i++ {
			if !yield(fmt.Sprintf("key-%04d", i), fmt.Sprintf("value-%04d", i*7)) {
				return
			}
		}
	}, n)
}

// benchSetConflicting is benchSet with every value changed, so that a union
// against benchSet(n) drops one on every key and has to rebuild its kvsig.
func benchSetConflicting(n int) *KV {
	return NewKV(func(yield func(k, v string) bool) {
		for i := 0; i < n; i++ {
			if !yield(fmt.Sprintf("key-%04d", i), fmt.Sprintf("other-%04d", i*7)) {
				return
			}
		}
	}, n)
}

// BenchmarkUnion times the merge over the shapes that change what it does,
// alongside BenchmarkKUnion on the same key sets. Unlike Contains there is no
// early exit and no gallop, so the cost is the merge and the allocation of the
// result. The conflicting case is the one that separates this from the key-only
// form: dropping a value costs a pass over the result to rebuild kvsig, where
// every other case or-s the two signatures as K does.
func BenchmarkUnion(b *testing.B) {
	for _, s := range benchSizes[:3] {
		same, disjoint := benchSet(s.n), benchSetFrom(s.n, s.n)
		small := benchSetFrom(s.n, s.n/100)
		for _, tc := range []struct {
			name  string
			other *KV
			want  int
		}{
			{"identical", benchSet(s.n), s.n},
			{"disjoint", disjoint, 2 * s.n},
			{"lopsided", small, s.n + s.n/100},
			{"conflicting", benchSetConflicting(s.n), s.n},
		} {
			if got := same.Union(tc.other).Len(); got != tc.want {
				b.Fatalf("%s/%s: union has %d pairs, want %d", s.name, tc.name, got, tc.want)
			}
			b.Run(fmt.Sprintf("n=%s/%s", s.name, tc.name), func(b *testing.B) {
				for i := 0; i < b.N; i++ {
					if same.Union(tc.other).Len() != tc.want {
						b.Fatal("wrong result")
					}
				}
			})
		}
	}
}

func BenchmarkContainsKeys(b *testing.B) {
	big := benchSet(64)
	b.Run("hit", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if !big.ContainsKeys("key-0033") {
				b.Fatal("want contains")
			}
		}
	})
	b.Run("miss", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if big.ContainsKeys("key-1000") {
				b.Fatal("want !contains")
			}
		}
	})
	// Several keys at once: all present, and the same list with one miss
	// appended, which pays for the whole scan before rejecting.
	hits := []string{"key-0000", "key-0011", "key-0033", "key-0063"}
	misses := append(slices.Clone(hits), "key-1000")
	b.Run("multi-hit", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if !big.ContainsKeys(hits...) {
				b.Fatal("want contains")
			}
		}
	})
	b.Run("multi-miss", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if big.ContainsKeys(misses...) {
				b.Fatal("want !contains")
			}
		}
	})
}

// BenchmarkContainsKeysSaturation measures the signature gate as the set fills
// it. A KV carries sig.Fixed128Bits bits, so a set of n keys leaves about
// (1-1/sig.Fixed128Bits)^n of them clear, and only a probe landing on a clear bit is
// rejected without a search. The gate therefore decays as n grows, and the cost
// of a missing key rises from a bit test towards the binary search it was meant
// to save.
//
// The probes rotate through keys the set does not hold, so each figure averages
// over both outcomes. Timing one fixed key instead would measure only whether
// that key happens to collide, which is a property of the key and not of the
// signature.
func BenchmarkContainsKeysSaturation(b *testing.B) {
	probes := make([]string, 64)
	for i := range probes {
		probes[i] = fmt.Sprintf("absent-%04d", i)
	}

	for _, n := range []int{8, 16, 32, 64, 128, 256, 1024} {
		set := benchSet(n)
		b.Run(fmt.Sprintf("n=%d", n), func(b *testing.B) {
			j := 0
			for i := 0; i < b.N; i++ {
				if set.ContainsKeys(probes[j]) {
					b.Fatal("want !contains")
				}
				if j++; j == len(probes) {
					j = 0
				}
			}
		})
	}
}

// BenchmarkHash times the fold over the whole set. There is no early exit to
// measure: Hash always walks every pair.
func BenchmarkHash(b *testing.B) {
	for _, size := range benchSizes {
		s := benchSet(size.n)
		b.Run(size.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				sink = s.Hash()
			}
		})
	}
}

// sink keeps the compiler from folding away the benchmarked call.
var sink uint64
