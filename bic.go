package bankdir

import (
	"regexp"
	"sort"
	"strings"
)

var (
	bicISO9362Re = regexp.MustCompile(`^[A-Z0-9]{4}[A-Z]{2}[A-Z0-9]{2}(?:[A-Z0-9]{3})?$`)
	bicSWIFTRe   = regexp.MustCompile(`^[A-Z]{4}[A-Z]{2}[A-Z0-9]{2}(?:[A-Z0-9]{3})?$`)
)

// Country codes SWIFT uses in BICs that are not (yet) part of ISO 3166-1. Kosovo's banks
// are assigned the user-assigned code XK, which the IBAN registry uses as well.
var nonISOCountryCodes = map[string]bool{"XK": true}

// BIC is a Business Identifier Code (ISO 9362), stored in its normalized form (whitespace
// removed, upper case). The zero value is an empty, invalid BIC.
//
// The validation follows ISO 9362:2022, which allows digits in the business party prefix
// (the first 4 characters). Use ValidateSWIFT for the stricter SWIFT BIC policy.
type BIC string

// ParseBIC normalizes and validates s. The returned BIC is the normalized value even if
// the error is not nil.
func ParseBIC(s string) (BIC, error) {
	b := BIC(clean(s))
	if err := b.Validate(); err != nil {
		return b, err
	}
	return b, nil
}

// MustParseBIC is like ParseBIC but panics on an invalid BIC.
func MustParseBIC(s string) BIC {
	b, err := ParseBIC(s)
	if err != nil {
		panic(err)
	}
	return b
}

// NewBICUnchecked normalizes s without validating it.
func NewBICUnchecked(s string) BIC { return BIC(clean(s)) }

// BICFromBankCode returns the BIC of the bank with the given domestic bank code, the best
// ranked one if there are several. The error matches ErrInvalidBankCode if the bank code
// is unknown or none of its records has a BIC.
func BICFromBankCode(countryCode, bankCode string) (BIC, error) {
	candidates, err := BICCandidatesFromBankCode(countryCode, bankCode)
	if err != nil {
		return "", err
	}
	if len(candidates) == 0 {
		return "", newError(ErrInvalidBankCode, "no BIC for this bank code in %s", quoteInput(clean(countryCode)))
	}
	return candidates[0], nil
}

// BICCandidatesFromBankCode returns the BICs of the bank code, the best ranked first. The
// error matches ErrInvalidBankCode if the bank code is unknown. The result is empty, with
// a nil error, if the bank code is known but none of its records has a BIC.
func BICCandidatesFromBankCode(countryCode, bankCode string) ([]BIC, error) {
	countryCode, bankCode = clean(countryCode), clean(bankCode)
	banks := BanksByCode(countryCode, bankCode)
	if len(banks) == 0 {
		return nil, newError(ErrInvalidBankCode, "unknown bank code for country %s", quoteInput(countryCode))
	}
	sorted := sortByRank(banks)
	var out []BIC
	seen := map[string]bool{}
	for _, b := range sorted {
		if b.BIC == "" || seen[b.BIC] {
			continue
		}
		seen[b.BIC] = true
		bic, err := ParseBIC(b.BIC)
		if err != nil {
			return nil, err
		}
		out = append(out, bic)
	}
	return out, nil
}

// sortByRank returns the banks ordered by their lookup rank, the best first. Banks of the
// same rank keep their order.
func sortByRank(banks []*Bank) []*Bank {
	sorted := append([]*Bank(nil), banks...)
	sort.SliceStable(sorted, func(i, j int) bool { return rankLess(sorted[j], sorted[i]) })
	return sorted
}

// String returns the BIC.
func (b BIC) String() string { return string(b) }

// Validate checks the length, structure and country code of the BIC (ISO 9362:2022).
func (b BIC) Validate() error { return b.validate(bicISO9362Re) }

// ValidateSWIFT is like Validate but applies the stricter SWIFT BIC policy, which
// disallows digits in the business party prefix.
func (b BIC) ValidateSWIFT() error { return b.validate(bicSWIFTRe) }

func (b BIC) validate(re *regexp.Regexp) error {
	if n := len(b); n != 8 && n != 11 {
		return newError(ErrInvalidLength, "invalid BIC length %d", n)
	}
	if !re.MatchString(string(b)) {
		return newError(ErrInvalidStructure, "invalid BIC structure")
	}
	cc := b.CountryCode()
	if _, ok := countryName(cc); !ok && !nonISOCountryCodes[cc] {
		return newError(ErrInvalidCountryCode, "invalid BIC country code %s", quoteInput(cc))
	}
	return nil
}

// IsValid reports whether the BIC is valid.
func (b BIC) IsValid() bool { return b.Validate() == nil }

// PartyPrefix returns the business party prefix (the first 4 characters), which
// earlier editions of ISO 9362 called the institution code. It is not the domestic bank code, see
// DomesticBankCodes.
func (b BIC) PartyPrefix() string { return slice(string(b), 0, 4) }

// CountryCode returns the ISO 3166 alpha-2 country code.
func (b BIC) CountryCode() string { return slice(string(b), 4, 6) }

// LocationCode returns the location code.
func (b BIC) LocationCode() string { return slice(string(b), 6, 8) }

// BranchCode returns the branch code, if any.
func (b BIC) BranchCode() string { return slice(string(b), 8, 11) }

// Country returns the name of the country of the BIC and whether it is known.
func (b BIC) Country() (string, bool) {
	name, ok := countryName(b.CountryCode())
	return name, ok
}

// Formatted returns the BIC separated in blocks, e.g. "MARK DE F1 100".
func (b BIC) Formatted() string {
	parts := []string{b.PartyPrefix(), b.CountryCode(), b.LocationCode()}
	if bc := b.BranchCode(); bc != "" {
		parts = append(parts, bc)
	}
	return strings.Join(parts, " ")
}

// Canonical returns the BIC in the canonical form of its primary office: a BIC without
// branch code and the same BIC with the branch code "XXX" are both returned in their
// 8-character form, so that two BICs denote the same office if their canonical forms are
// equal.
func (b BIC) Canonical() BIC { return BIC(canonicalBIC(string(b))) }

// Type returns the type of the BIC: "testing", "passive", "reverse billing" or "default".
func (b BIC) Type() string {
	loc := b.LocationCode()
	if len(loc) < 2 {
		return ""
	}
	switch loc[1] {
	case '0':
		return "testing"
	case '1':
		return "passive"
	case '2':
		return "reverse billing"
	}
	return "default"
}

// Banks returns the bank records of the BIC, the best ranked first. Records of the same
// rank are ordered by name and bank code.
func (b BIC) Banks() []*Bank {
	banks := BanksByBIC(string(b))
	sort.SliceStable(banks, func(i, j int) bool {
		if banks[i].Name != banks[j].Name {
			return banks[i].Name < banks[j].Name
		}
		return banks[i].BankCode < banks[j].BankCode
	})
	return sortByRank(banks)
}

func (b BIC) rankedBanks() []*Bank {
	banks := b.Banks()
	if len(banks) == 0 && b.BranchCode() != "" {
		// Not every national registry lists branches, so fall back to the institution.
		banks = BIC(string(b)[:8]).Banks()
	}
	return banks
}

func (b BIC) lookupValues(get func(*Bank) string) []string {
	var out []string
	seen := map[string]bool{}
	for _, bank := range b.rankedBanks() {
		if v := get(bank); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// Bank returns the best ranked bank record of the BIC, or nil. For a branch BIC that the
// registry doesn't list, it is the record of the institution.
func (b BIC) Bank() *Bank {
	if banks := b.rankedBanks(); len(banks) > 0 {
		return banks[0]
	}
	return nil
}

// Exists reports whether the BIC is in the registry.
func (b BIC) Exists() bool { return len(b.Banks()) > 0 }

// DomesticBankCodes returns the country specific bank codes associated with the BIC.
func (b BIC) DomesticBankCodes() []string {
	return b.lookupValues(func(bank *Bank) string { return bank.BankCode })
}

// BankNames returns the names of the banks associated with the BIC.
func (b BIC) BankNames() []string {
	return b.lookupValues(func(bank *Bank) string { return bank.Name })
}

// BankShortNames returns the short names of the banks associated with the BIC.
func (b BIC) BankShortNames() []string {
	return b.lookupValues(func(bank *Bank) string { return bank.ShortName })
}

// SEPASchemes returns the SEPA schemes the institution of the BIC takes part in, according
// to the SCL directory of the Deutsche Bundesbank, sorted. An empty result means that the
// participation is unknown. SEPA Instant Credit Transfers are not covered: see
// SEPAReachability, from the registers of participants of the EPC.
func (b BIC) SEPASchemes() []SEPAScheme {
	schemes, ok := sepaSchemesOf(string(b))
	if !ok && b.BranchCode() != "" {
		schemes, _ = sepaSchemesOf(string(b)[:8])
	}
	out := append([]SEPAScheme(nil), schemes...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// MarshalText implements encoding.TextMarshaler.
func (b BIC) MarshalText() ([]byte, error) { return []byte(b), nil }

// UnmarshalText implements encoding.TextUnmarshaler. It validates the BIC.
func (b *BIC) UnmarshalText(text []byte) error {
	parsed, err := ParseBIC(string(text))
	if err != nil {
		return err
	}
	*b = parsed
	return nil
}
