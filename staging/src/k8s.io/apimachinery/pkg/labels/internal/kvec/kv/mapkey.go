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
	"strconv"
	"strings"
)

// MapKey is a comparable representation that can be used with the built-in
// Go map types.
//
// Two MapKeys are equal exactly when the sets they were taken from hold the
// same contents, so a MapKey stands in for the set itself as a map key or in a
// == comparison. That is stronger than Hash, which folds to 64 bits and so
// cannot separate every pair of distinct contents.
//
// The zero MapKey belongs to no set: an empty set encodes to its type tag, and
// so is not the empty string.
//
// # Encoding
//
// The representation is the elements in stored order, which is hash order and
// therefore fixed by the contents alone, behind a byte saying which kind of set
// they came from:
//
//	K, DK:    "K" then, per key,  <len(k)>:<k> ","
//	KV, DKV:  "V" then, per pair, <len(k)>:<k> "=" <len(v)>:<v> ","
//
// So the keys {foo, bar} give "K3:bar,3:foo," and the pairs {foo: 1, a=b: c,d}
// give "V3:a=b=3:c,d,3:foo=1:1,".
//
// Keys and values are arbitrary strings, and either may hold the delimiters.
// The length prefixes are what separate one string from the next -- a reader
// knows how far to go before it reaches a delimiter, so a key holding "," can
// never be taken for the end of an element. The "=" and "," themselves are
// there to be read by a human and carry no meaning. Nothing is escaped, and
// neither key nor value is examined beyond its length.
//
// The type tag keeps the two encodings apart, so a map holding MapKeys from
// both a K and a KV cannot confuse the one for the other. DK shares K's tag and
// DKV shares KV's: the signature width is a property of the structure rather
// than of its contents, and Hash leaves it out for the same reason.
//
// The constructors do not dedupe, and a set built with a repeated key has no
// canonical stored order, so its MapKey is one of several. This is the caveat
// Equal carries, in the same place and for the same reason.
type MapKey string

// kMapKey encodes keys, for K and DK.
func kMapKey(ks []kelem) MapKey {
	// Sizing the builder exactly costs a pass over the lengths and saves the
	// regrowth-and-copy that appending blind would pay for. Neither key nor
	// value is read in this pass, so it touches only the string headers.
	n := 1
	for _, e := range ks {
		// The two are the lenSep and the elemSep.
		n += decLen(len(e.k)) + len(e.k) + 2
	}

	var b strings.Builder
	b.Grow(n)
	b.WriteByte(kTag)
	// scratch holds the decimal length while it is written out. It is stack
	// allocated and reused across elements, so the whole encoding is the one
	// allocation Grow made above.
	var scratch [20]byte
	for _, e := range ks {
		writeString(&b, scratch[:], e.k)
		b.WriteByte(elemSep)
	}
	return MapKey(b.String())
}

// kvMapKey encodes key/value pairs, for KV and DKV.
func kvMapKey(kvs []kv) MapKey {
	n := 1
	for _, e := range kvs {
		// The four are the two lenSeps, the pairSep and the elemSep.
		n += decLen(len(e.k)) + len(e.k) + decLen(len(e.v)) + len(e.v) + 4
	}

	var b strings.Builder
	b.Grow(n)
	b.WriteByte(kvTag)
	var scratch [20]byte
	for _, e := range kvs {
		writeString(&b, scratch[:], e.k)
		b.WriteByte(pairSep)
		writeString(&b, scratch[:], e.v)
		b.WriteByte(elemSep)
	}
	return MapKey(b.String())
}

const (
	// kTag and kvTag open the encoding and say which kind of set it came from.
	kTag  = 'K'
	kvTag = 'V'

	// lenSep closes a length prefix, pairSep sits between a key and its value,
	// and elemSep follows every element. Only lenSep is load bearing; see the
	// note on MapKey.
	lenSep  = ':'
	pairSep = '='
	elemSep = ','
)

// writeString appends the length-prefixed form of s. scratch is working room
// for the decimal length and is not read on the way in.
func writeString(b *strings.Builder, scratch []byte, s string) {
	b.Write(strconv.AppendUint(scratch[:0], uint64(len(s)), 10))
	b.WriteByte(lenSep)
	b.WriteString(s)
}

// decLen is the number of digits strconv writes for n, which is a length and so
// never negative.
func decLen(n int) int {
	d := 1
	for n >= 10 {
		n /= 10
		d++
	}
	return d
}
