package schwifty

import (
	"regexp"
	"strings"
	"unicode"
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

// AllComponents lists every Component in canonical order.
var AllComponents = []Component{
	AccountID, AccountType, AccountCode, AccountHolderID,
	CurrencyCode, BankCode, BranchCode, NationalChecksumDigits,
}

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
// BBANSpec and IBANSpec use the notation of the SWIFT IBAN registry, e.g. "8!n" for
// exactly eight digits. Positions gives the range of each component within the BBAN.
// An Aspirational country uses IBANs without being part of the SWIFT IBAN registry.
type IBANSpec struct {
	Country             string
	BBANSpec            string
	BBANLength          int
	IBANSpec            string
	IBANLength          int
	InSEPAZone          bool
	Regex               *regexp.Regexp
	Positions           map[Component]Range
	BICLookupComponents []Component
	Defaults            map[string]string // default values of components, by component name
	Aspirational        bool

	segments []specSegment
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
	// StatusActive: the bank code is listed by the official source.
	StatusActive BankStatus = "active"
	// StatusMerged: the bank was taken over or the code was replaced, so the code still
	// leads to a successor.
	StatusMerged BankStatus = "merged"
	// StatusClosed: the bank was closed and has no successor.
	StatusClosed BankStatus = "closed"
	// StatusDelisted: the bank code is no longer listed by the official source, which
	// doesn't say why.
	StatusDelisted BankStatus = "delisted"
)

// SEPAScheme is a SEPA scheme that a payment service provider takes part in. The values
// are the abbreviations of the SCL directory of the Deutsche Bundesbank.
type SEPAScheme string

const (
	SEPACreditTransfer  SEPAScheme = "SCT"
	SEPACoreDirectDebit SEPAScheme = "COR"
	SEPAB2BDirectDebit  SEPAScheme = "B2B"
	SEPACardClearing    SEPAScheme = "SCC"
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

// Clean removes all whitespace from s and converts it to upper case, the way every
// input of this package is normalized.
func Clean(s string) string {
	return strings.ToUpper(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, s))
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
