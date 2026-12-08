package bankdir

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Component is a part of a BBAN, such as the bank code or the account code.
type Component string

// The BBAN components. The order of AllComponents matters: it is the order in which
// overlapping components are written when a BBAN is built from its components.
const (
	AccountID              Component = "account_id"
	AccountType            Component = "account_type"
	AccountCode            Component = "account_code"
	AccountHolderID        Component = "account_holder_id"
	CurrencyCode           Component = "currency_code"
	BankCode               Component = "bank_code"
	BranchCode             Component = "branch_code"
	NationalChecksumDigits Component = "national_checksum_digits"
)

// allComponents lists every Component in canonical order.
var allComponents = []Component{
	AccountID, AccountType, AccountCode, AccountHolderID,
	CurrencyCode, BankCode, BranchCode, NationalChecksumDigits,
}

// AllComponents returns every Component in canonical order. The result is a copy that
// the caller may modify.
func AllComponents() []Component { return slices.Clone(allComponents) }

// Range is the half-open range [Start, End) of a component within a BBAN.
type Range struct {
	Start int
	End   int
}

// Length returns the number of characters of the range.
func (r Range) Length() int { return r.End - r.Start }

// IsEmpty reports whether the range is unset.
func (r Range) IsEmpty() bool { return r.Start == 0 && r.End == 0 }

// Cut returns the part of s covered by the range.
func (r Range) Cut(s string) string { return slice(s, r.Start, r.End) }

// IBANSpec is the format of the IBAN and national account number (BBAN) of a country.
//
// BBANFormat and IBANFormat use the notation of the SWIFT IBAN registry, e.g. "8!n" for
// exactly eight digits. Positions gives the range of each component within the BBAN.
// An Aspirational country uses IBANs without being part of the SWIFT IBAN registry.
type IBANSpec struct {
	CountryCode  string
	BBANFormat   string
	BBANLength   int
	IBANFormat   string
	IBANLength   int
	InSEPAZone   bool
	Positions    map[Component]Range
	Aspirational bool

	bicLookupComponents []Component
	defaults            map[string]string // default values of components, by component name
	segments            []specSegment
}

// HasPositions reports whether the position of at least one BBAN component is known.
func (s *IBANSpec) HasPositions() bool {
	for _, r := range s.Positions {
		if !r.IsEmpty() {
			return true
		}
	}
	return false
}

// Position returns the range of component c, which is empty if unknown.
func (s *IBANSpec) Position(c Component) Range { return s.Positions[c] }

// BankStatus is the status of a bank code in the registry.
type BankStatus string

const (
	// StatusActive means that the bank code is listed by the official source.
	StatusActive BankStatus = "active"
	// StatusMerged means that the bank was taken over or the code was replaced, so the
	// code still leads to a successor.
	StatusMerged BankStatus = "merged"
	// StatusClosed means that the bank was closed and has no successor.
	StatusClosed BankStatus = "closed"
	// StatusDelisted means that the bank code is no longer listed by the official
	// source, which doesn't say why.
	StatusDelisted BankStatus = "delisted"
)

// SEPAScheme is a SEPA scheme that a payment service provider takes part in. The values
// are the abbreviations of the SCL directory of the Deutsche Bundesbank, and SCT_INST for
// SEPA Instant Credit Transfer, which only the registers of the EPC cover.
type SEPAScheme string

// The SEPA schemes.
const (
	// SEPACreditTransfer is the SEPA Credit Transfer scheme.
	SEPACreditTransfer SEPAScheme = "SCT"
	// SEPAInstantCreditTransfer is the SEPA Instant Credit Transfer scheme.
	SEPAInstantCreditTransfer SEPAScheme = "SCT_INST"
	// SEPACoreDirectDebit is the SEPA Core Direct Debit scheme.
	SEPACoreDirectDebit SEPAScheme = "COR"
	// SEPAB2BDirectDebit is the SEPA Business to Business Direct Debit scheme.
	SEPAB2BDirectDebit SEPAScheme = "B2B"
	// SEPACardClearing is the SEPA Card Clearing scheme.
	SEPACardClearing SEPAScheme = "SCC"
)

// Bank is a bank record of the registry.
//
// A retired bank code is no longer listed by the national registry, but kept so that IBANs
// carrying it can still be identified. Status tells what became of it. If the bank was
// merged, SuccessorBankCode names the bank code of its successor, where it is known, and
// Name and BIC describe the bank that services the code today, while LegacyName and
// LegacyBIC hold the merged bank's own name and BIC.
type Bank struct {
	CountryCode       string     `json:"country_code"`
	BIC               string     `json:"bic"`
	BankCode          string     `json:"bank_code"`
	Name              string     `json:"name"`
	ShortName         string     `json:"short_name,omitempty"`
	Primary           bool       `json:"primary"`
	ChecksumAlgo      string     `json:"checksum_algo"`
	Status            BankStatus `json:"status"`
	SuccessorBankCode string     `json:"successor_bank_code,omitempty"`
	LegacyName        string     `json:"legacy_name,omitempty"`
	LegacyBIC         string     `json:"legacy_bic,omitempty"`
}

var statusRank = map[BankStatus]int{
	StatusActive: 2,
	// Merged codes still lead to a successor, so they rank above closed and delisted ones.
	StatusMerged:   1,
	StatusClosed:   0,
	StatusDelisted: 0,
}

// canonicalBIC returns the canonical form of bic: the 8-character form for a primary
// office (no branch code or "XXX"), the BIC itself otherwise.
func canonicalBIC(bic string) string {
	if len(bic) <= 8 {
		return bic
	}
	if bic[8:] == "XXX" {
		return bic[:8]
	}
	return bic
}

// rankLess reports whether a ranks lower than b for lookups by bank code. Records are
// ranked by status, whether they have a BIC, whether it is the BIC of the primary office,
// Primary and finally the canonical BIC as a stable tie-break.
func rankLess(a, b *Bank) bool {
	ka, kb := rankKey(a), rankKey(b)
	for i := 0; i < 4; i++ {
		if ka.ints[i] != kb.ints[i] {
			return ka.ints[i] < kb.ints[i]
		}
	}
	return ka.bic < kb.bic
}

type lookupKey struct {
	ints [4]int
	bic  string
}

func rankKey(bank *Bank) lookupKey {
	bic := ""
	if bank.BIC != "" {
		bic = canonicalBIC(bank.BIC)
	}
	return lookupKey{
		ints: [4]int{statusRank[bank.Status], b2i(bic != ""), b2i(bic != "" && len(bic) == 8), b2i(bank.Primary)},
		bic:  bic,
	}
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

// clean removes all whitespace from s and converts ASCII letters to upper case, the way
// every input of this package is normalized.
//
// Only ASCII letters are case-folded. Unicode case mapping would turn look-alike
// characters into valid ones, e.g. the dotless "ı" (U+0131) into "I" or the long "ſ"
// (U+017F) into "S", so that an input that displays differently from the stored value
// would be accepted. Other characters are kept, and rejected by the validation.
func clean(s string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z':
			return r - 'a' + 'A'
		case r < utf8.RuneSelf:
			if asciiSpace[r] {
				return -1
			}
			return r
		case unicode.IsSpace(r):
			return -1
		}
		return r
	}, s)
}

var asciiSpace = [utf8.RuneSelf]bool{'\t': true, '\n': true, '\v': true, '\f': true, '\r': true, ' ': true}

// upperASCII converts the ASCII letters of s to upper case, see clean.
func upperASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, s)
}

// maxQuotedInput is the longest input that an error message repeats: a country code.
// Longer inputs, such as an account number or IBAN passed by mistake, are not repeated at
// all, not even in part, so that error messages never contain account numbers.
const maxQuotedInput = 3

// quoteInput returns s for use in an error message: quoted, with control and non-ASCII
// characters escaped, so that untrusted input can't forge log lines, or only its length
// if it is longer than maxQuotedInput.
func quoteInput(s string) string {
	if len(s) > maxQuotedInput {
		return fmt.Sprintf("(%d characters)", len(s))
	}
	return strconv.QuoteToASCII(s)
}

// slice returns s[start:end] if the range lies within s and "" otherwise. end < 0 means
// the end of s.
func slice(s string, start, end int) string {
	if end < 0 {
		end = len(s)
	}
	if start < len(s) && end <= len(s) && start <= end {
		return s[start:end]
	}
	return ""
}
