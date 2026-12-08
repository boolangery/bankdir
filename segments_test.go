package bankdir

import (
	"fmt"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

// segmentsRegex is the regular expression of a BBAN spec, which matchSegments replaces.
func segmentsRegex(segments []specSegment) string {
	classes := map[byte]string{'n': `\d`, 'a': `[A-Z]`, 'c': `[A-Za-z0-9]`, 'e': ` `}
	var b strings.Builder
	b.WriteString("^")
	for _, s := range segments {
		b.WriteString(classes[s.Class])
		if s.Exact {
			fmt.Fprintf(&b, "{%d}", s.Count)
		} else {
			fmt.Fprintf(&b, "{1,%d}", s.Count)
		}
	}
	b.WriteString("$")
	return b.String()
}

// TestMatchSegments checks matchSegments against the regular expression of the spec, on
// the specs of the registry and on random ones with variable-length segments.
func TestMatchSegments(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	specs := []string{"2n", "3!n", "2a3n", "4!a2c", "3c2!n", "1e2!a", "4!n10c", "2n2n"}
	for _, cc := range IBANCountries() {
		spec, _ := defaultRegistry.ibanSpec(cc)
		specs = append(specs, spec.BBANFormat)
	}
	const chars = "0123456789ABCZaz -é"
	for _, text := range specs {
		segments, err := parseBBANSpec(text)
		if err != nil {
			t.Fatal(err)
		}
		re := regexp.MustCompile(segmentsRegex(segments))
		for i := 0; i < 2000; i++ {
			var s []byte
			if i%2 == 0 {
				// A random string of the spec's classes, often a match.
				for _, seg := range segments {
					n := seg.Count
					if !seg.Exact {
						n = 1 + r.IntN(seg.Count)
					}
					for j := 0; j < n; j++ {
						s = append(s, map[byte]byte{'n': '7', 'a': 'Q', 'c': "4Kk"[r.IntN(3)], 'e': ' '}[seg.Class])
					}
				}
				if len(s) > 0 && r.IntN(3) == 0 {
					s[r.IntN(len(s))] = chars[r.IntN(len(chars))]
				}
			} else {
				for j := r.IntN(40); j > 0; j-- {
					s = append(s, chars[r.IntN(len(chars))])
				}
			}
			if got, want := matchSegments(string(s), segments), re.MatchString(string(s)); got != want {
				t.Fatalf("spec %s, %q: got %v, want %v", text, s, got, want)
			}
		}
	}
}
