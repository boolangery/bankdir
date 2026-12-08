package bankdir

import (
	"strings"
	"unicode/utf8"
)

// maskChar replaces the hidden characters of a masked IBAN or BBAN.
const maskChar = '*'

// visibleTail is the number of trailing characters that a masked value keeps.
const visibleTail = 4

// minMaskedLength is the shortest masked part that still lets the last characters show:
// below it, revealing them would give away most of the value, so everything is hidden.
const minMaskedLength = 4

// Masked returns the IBAN with every character hidden but the country code, the check
// digits and the last 4 characters, e.g. "DE89**************3000", for logs and user
// interfaces. The length is kept, since it is fixed per country.
//
// It works on IBANs that are not valid too, and never reveals more than the first 4 and
// the last 4 characters; values too short to keep the last 4 hidden are masked entirely
// after the first 4.
func (i IBAN) Masked() string { return maskValue(i.value, 4) }

// MaskedFormatted returns Masked in blocks of 4 characters, e.g.
// "DE89 **** **** **** **30 00".
func (i IBAN) MaskedFormatted() string { return groupsOf4(i.Masked()) }

// Masked returns the BBAN with every character hidden but the last 4, e.g.
// "**************3000".
func (b BBAN) Masked() string { return maskValue(b.value, 0) }

// MaskIBAN normalizes s like ParseIBAN and masks it like IBAN.Masked, without validating
// it. Use it to log input that may hold an IBAN, valid or not.
func MaskIBAN(s string) string { return NewIBANUnchecked(s).Masked() }

// maskValue keeps the first head and the last visibleTail bytes of s and masks the rest.
// Normalized values are ASCII, so bytes are characters; anything else is masked whole.
func maskValue(s string, head int) string {
	for i := 0; i < len(s); i++ {
		if s[i] >= utf8.RuneSelf {
			return strings.Repeat(string(maskChar), utf8.RuneCountInString(s))
		}
	}
	if len(s) <= head {
		return s
	}
	tail := visibleTail
	if len(s)-head-tail < minMaskedLength {
		tail = 0
	}
	var b strings.Builder
	b.Grow(len(s))
	b.WriteString(s[:head])
	for n := len(s) - head - tail; n > 0; n-- {
		b.WriteByte(maskChar)
	}
	b.WriteString(s[len(s)-tail:])
	return b.String()
}

func groupsOf4(s string) string {
	var b strings.Builder
	for start := 0; start < len(s); start += 4 {
		if start > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(safeSlice(s, start, start+4))
	}
	return b.String()
}
