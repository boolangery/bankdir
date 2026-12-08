// Package packed holds read-only registry data in pointer-free form, so that the garbage
// collector doesn't have to scan it: strings are stored once in a single string and
// referenced by uint32 ids, and BICs are packed into fixed-size keys.
//
// A Go string or map holds pointers that every garbage collection walks. A registry of
// tens of thousands of records held as structs of strings in maps costs far more in
// collection work than in memory; held as slices of integers, it costs nothing to scan.
package packed

import (
	"math"
	"strings"
)

// Strings is an immutable table of distinct strings, referenced by their id. The id 0 is
// the empty string. The strings returned share the table's memory, which holds a single
// pointer for the garbage collector.
type Strings struct {
	data string
	ends []uint32 // ends[id] is the end of string id in data; ends[0] is 0
}

// Get returns the string of id. It panics if the id is out of range.
func (t *Strings) Get(id uint32) string {
	if id == 0 {
		return ""
	}
	return t.data[t.ends[id-1]:t.ends[id]]
}

// Len returns the number of strings in the table, the empty string included.
func (t *Strings) Len() int { return len(t.ends) }

// Size returns the number of bytes the table holds.
func (t *Strings) Size() int { return len(t.data) + 4*cap(t.ends) }

// StringsBuilder builds a Strings table, storing each distinct string once.
type StringsBuilder struct {
	buf  strings.Builder
	ends []uint32
	ids  map[string]uint32
}

// Add returns the id of s, adding it to the table if it is not in it yet. It panics if the
// table outgrows 4 GiB, which the embedded registries are far from.
func (b *StringsBuilder) Add(s string) uint32 {
	if s == "" {
		return 0
	}
	if id, ok := b.ids[s]; ok {
		return id
	}
	if b.ids == nil {
		b.ids = map[string]uint32{}
		b.ends = []uint32{0}
	}
	if b.buf.Len()+len(s) > math.MaxUint32 || len(b.ends) >= math.MaxUint32 {
		panic("packed: string table too large")
	}
	b.buf.WriteString(s)
	id := uint32(len(b.ends))
	b.ends = append(b.ends, uint32(b.buf.Len()))
	// The key is the copy in the table, so that the map doesn't keep the caller's string.
	b.ids[b.buf.String()[b.buf.Len()-len(s):]] = id
	return id
}

// Strings returns the table. The builder must not be used afterwards.
func (b *StringsBuilder) Strings() Strings {
	t := Strings{data: strings.Clone(b.buf.String()), ends: append(make([]uint32, 0, len(b.ends)), b.ends...)}
	if len(t.ends) == 0 {
		t.ends = []uint32{0}
	}
	*b = StringsBuilder{}
	return t
}

// BICKey is a BIC packed into an integer: each of its up to 11 characters is a base-37
// digit (0 for a missing character, then the digits and the upper case letters), so that
// keys sort like the BICs they pack and an 8-character BIC sorts before its branches.
// 37^11 is below 2^64.
type BICKey uint64

// MakeBICKey returns the key of bic, or false if it is empty, longer than 11 characters or
// has characters other than digits and upper case ASCII letters, and so can't be a BIC.
func MakeBICKey(bic string) (BICKey, bool) {
	if bic == "" || len(bic) > 11 {
		return 0, false
	}
	var k BICKey
	for i := 0; i < 11; i++ {
		var d BICKey
		if i < len(bic) {
			switch c := bic[i]; {
			case c >= '0' && c <= '9':
				d = BICKey(c-'0') + 1
			case c >= 'A' && c <= 'Z':
				d = BICKey(c-'A') + 11
			default:
				return 0, false
			}
		}
		k = k*37 + d
	}
	return k, true
}

// String returns the BIC of the key.
func (k BICKey) String() string {
	var b [11]byte
	for i := 10; i >= 0; i-- {
		switch d := byte(k % 37); {
		case d == 0:
			b[i] = 0
		case d <= 10:
			b[i] = '0' + d - 1
		default:
			b[i] = 'A' + d - 11
		}
		k /= 37
	}
	n := len(b)
	for n > 0 && b[n-1] == 0 {
		n--
	}
	return string(b[:n])
}
