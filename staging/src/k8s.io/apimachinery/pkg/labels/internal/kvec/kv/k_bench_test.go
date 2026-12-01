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

func benchKSet(n int) *K {
	return NewK(func(yield func(k string) bool) {
		for i := 0; i < n; i++ {
			if !yield(fmt.Sprintf("key-%04d", i)) {
				return
			}
		}
	}, n)
}

func BenchmarkKContains(b *testing.B) {
	big := benchKSet(64)
	hit := newK("key-0016", "key-0017")
	miss := newK("key-1000", "key-1001")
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

// BenchmarkKContainsPairwise times Contains for every pair of sizes, alongside
// BenchmarkContainsPairwise on the same key sets. benchKSet(m) is a prefix of
// benchKSet(n) for m <= n, so those calls are genuine hits that run the merge to
// completion; the calls where other is the larger set are rejected on the length
// check and measure the early exit.
//
// At these sizes the signature is saturated on both sides, so it never rejects:
// this is the case where the merge has to do the work. The gap against KV is
// what dropping the value comparison and the second signature buys.
func BenchmarkKContainsPairwise(b *testing.B) {
	sets := make(map[int]*K, len(benchSizes))
	for _, s := range benchSizes {
		sets[s.n] = benchKSet(s.n)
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

// benchKSetFrom is benchKSet offset by start, for building a set disjoint from
// it. The keys interleave in hash order regardless, so the offset changes what
// the merge holds, not how it walks.
func benchKSetFrom(start, n int) *K {
	return NewK(func(yield func(k string) bool) {
		for i := start; i < start+n; i++ {
			if !yield(fmt.Sprintf("key-%04d", i)) {
				return
			}
		}
	}, n)
}

// BenchmarkKUnion times the merge over the three shapes that change what it
// does: two sets that agree, two that share nothing, and one much larger than
// the other. Unlike Contains there is no early exit and no gallop, so the cost
// is the merge plus the allocation of the result, and the shapes differ only in
// how many elements come out.
func BenchmarkKUnion(b *testing.B) {
	for _, s := range benchSizes[:3] {
		same, disjoint := benchKSet(s.n), benchKSetFrom(s.n, s.n)
		small := benchKSetFrom(s.n, s.n/100)
		for _, tc := range []struct {
			name  string
			other *K
			want  int
		}{
			{"identical", benchKSet(s.n), s.n},
			{"disjoint", disjoint, 2 * s.n},
			{"lopsided", small, s.n + s.n/100},
		} {
			if got := same.Union(tc.other).Len(); got != tc.want {
				b.Fatalf("%s/%s: union has %d keys, want %d", s.name, tc.name, got, tc.want)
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

func BenchmarkKContainsKeys(b *testing.B) {
	big := benchKSet(64)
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

// BenchmarkKContainsKeysSaturation measures the signature gate as the set fills
// it, on the same terms as BenchmarkContainsKeysSaturation. K folds the same
// kbit onto the same width, so the rejection rate is KV's; what differs is the
// binary search left over when the gate lets a probe through, over elements half
// the size.
func BenchmarkKContainsKeysSaturation(b *testing.B) {
	probes := make([]string, 64)
	for i := range probes {
		probes[i] = fmt.Sprintf("absent-%04d", i)
	}

	for _, n := range []int{8, 16, 32, 64, 128, 256, 1024} {
		set := benchKSet(n)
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

// BenchmarkKHash times the fold over the whole set. There is no early exit to
// measure: Hash always walks every key.
func BenchmarkKHash(b *testing.B) {
	for _, size := range benchSizes {
		s := benchKSet(size.n)
		b.Run(size.name, func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				sink = s.Hash()
			}
		})
	}
}
