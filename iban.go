package bankdir

import (
	"errors"
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

var ibanStructureRe = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]+$`)

// ibanMaxLength is the maximum length of an IBAN in any country, set by ISO 13616.
const ibanMaxLength = 34

// IBAN is an International Bank Account Number, stored in its normalized form (whitespace
// removed, upper case). Create one with ParseIBAN.
type IBAN struct {
	value string
	bban  BBAN
}

// Option configures the validation of ParseIBAN and IBAN.Validate.
type Option func(*validateOptions)

type validateOptions struct {
	validateBBAN bool
	strict       bool
}

// WithBBANValidation also validates the national check digits of the BBAN. For German
// banks the method is picked by bank code.
func WithBBANValidation() Option { return func(o *validateOptions) { o.validateBBAN = true } }

// WithStrictNationalChecksum implies WithBBANValidation and fails with
// ErrNationalChecksumNotVerified for countries whose national check digits cannot be
// verified because no algorithm is known for them.
func WithStrictNationalChecksum() Option {
	return func(o *validateOptions) { o.validateBBAN, o.strict = true, true }
}

// ParseIBAN normalizes and validates s. The returned IBAN is usable even if the error is
// not nil, e.g. to inspect its components.
//
// The error matches ErrInvalidStructure, ErrInvalidCountryCode, ErrInvalidLength or
// ErrInvalidChecksumDigits. With WithBBANValidation it can also match
// ErrInvalidBBANChecksum or ErrInvalidAccountCode, and with WithStrictNationalChecksum
// ErrNationalChecksumNotVerified. An error that is only about the registry also matches
// ErrRegistryMismatch.
func ParseIBAN(s string, opts ...Option) (IBAN, error) {
	iban := NewIBANUnchecked(s)
	return iban, iban.Validate(opts...)
}

// MustParseIBAN is like ParseIBAN but panics on an invalid IBAN.
func MustParseIBAN(s string, opts ...Option) IBAN {
	iban, err := ParseIBAN(s, opts...)
	if err != nil {
		panic(err)
	}
	return iban
}

// NewIBANUnchecked normalizes s without validating it.
func NewIBANUnchecked(s string) IBAN {
	value := clean(s)
	return IBAN{value: value, bban: BBAN{countryCode: slice(value, 0, 2), value: slice(value, 4, -1)}}
}

// IBANFromBBAN creates an IBAN from a BBAN, computing the IBAN check digits.
func IBANFromBBAN(countryCode, bban string, opts ...Option) (IBAN, error) {
	countryCode, bban = clean(countryCode), clean(bban)
	digits, err := safely(func() (string, error) { return iso7064Mod97.compute([]string{bban, countryCode}) })
	if err != nil {
		return NewIBANUnchecked(countryCode + "00" + bban), err
	}
	return ParseIBAN(countryCode+digits+bban, opts...)
}

// IBANFromComponents generates an IBAN from its components. Bank code and account code
// shorter than their national representation are padded with zeros, and the national
// check digits are computed where possible.
func IBANFromComponents(countryCode string, components Components) (IBAN, error) {
	countryCode = clean(countryCode)
	bban, err := BBANFromComponents(countryCode, components)
	if err != nil {
		return IBAN{}, err
	}
	return IBANFromBBAN(countryCode, bban.value)
}

// Validate validates the characters, the country specific format and length and the
// check digits of the IBAN. The error matches the same kinds as for ParseIBAN.
func (i IBAN) Validate(opts ...Option) error {
	var o validateOptions
	for _, opt := range opts {
		opt(&o)
	}
	if !ibanStructureRe.MatchString(i.value) {
		return newError(ErrInvalidStructure, "invalid characters in IBAN")
	}
	spec, err := defaultRegistry.ibanSpec(i.CountryCode())
	if errors.Is(err, ErrInvalidCountryCode) {
		return i.registryMismatch(err)
	}
	if err != nil {
		return err
	}
	if spec.IBANLength != len(i.value) {
		return i.registryMismatch(newError(ErrInvalidLength, "invalid IBAN length"))
	}
	if !matchSegments(i.bban.value, spec.segments) {
		return i.registryMismatch(newError(ErrInvalidStructure, "invalid BBAN structure: doesn't match %q", spec.BBANFormat))
	}
	if err := i.validateChecksumDigits(); err != nil {
		return err
	}
	if o.validateBBAN {
		return i.bban.ValidateNationalChecksum(o.strict)
	}
	return nil
}

// registryMismatch returns err, an error of a check that depends on the registry, marked to
// match ErrRegistryMismatch if the IBAN passes every check that doesn't.
func (i IBAN) registryMismatch(err error) error {
	var e *Error
	if len(i.value) <= ibanMaxLength && i.validateChecksumDigits() == nil && errors.As(err, &e) {
		e.registryMismatch = true
	}
	return err
}

// validateChecksumDigits validates the ISO 7064 MOD 97-10 check digits of the IBAN.
func (i IBAN) validateChecksumDigits() error {
	// Comparing with the computed check digits is stricter than "numeric % 97 == 1": ISO
	// 7064 MOD 97-10 only yields 02 to 98, so the aliases 00, 01 and 99 are rejected.
	expected, err := safely(func() (string, error) {
		return iso7064Mod97.compute([]string{i.bban.value, i.CountryCode()})
	})
	if err != nil || expected != i.ChecksumDigits() {
		return newError(ErrInvalidChecksumDigits, "invalid checksum digits")
	}
	return nil
}

// IsValid reports whether the IBAN is valid, without validating the BBAN checksum.
func (i IBAN) IsValid() bool { return i.Validate() == nil }

// String returns the IBAN in its compact form.
func (i IBAN) String() string { return i.value }

// Formatted returns the IBAN in blocks of 4 characters.
func (i IBAN) Formatted() string {
	var parts []string
	for start := 0; start < len(i.value); start += 4 {
		parts = append(parts, safeSlice(i.value, start, start+4))
	}
	return strings.Join(parts, " ")
}

// Numeric returns the numeric representation of the IBAN used for the check digits.
func (i IBAN) Numeric() (*big.Int, error) {
	digits, err := safely(func() (string, error) { return numerify(i.bban.value + slice(i.value, 0, 4)), nil })
	if err != nil {
		return nil, err
	}
	n, ok := new(big.Int).SetString(digits, 10)
	if !ok {
		return nil, newError(ErrInvalidStructure, "invalid IBAN")
	}
	return n, nil
}

// Spec returns the specification of the IBAN's country.
// The result is a copy that the caller may modify.
func (i IBAN) Spec() (*IBANSpec, error) { return i.bban.Spec() }

// BBAN returns the national part of the IBAN.
func (i IBAN) BBAN() BBAN { return i.bban }

// CountryCode returns the ISO 3166 alpha-2 country code.
func (i IBAN) CountryCode() string { return slice(i.value, 0, 2) }

// ChecksumDigits returns the two IBAN check digits.
func (i IBAN) ChecksumDigits() string { return slice(i.value, 2, 4) }

// Country returns the name of the IBAN's country and whether it is known.
func (i IBAN) Country() (string, bool) {
	name, ok := countryName(i.CountryCode())
	return name, ok
}

// InSEPAZone reports whether the country takes part in SEPA. Use SEPASchemes for the
// schemes the bank takes part in.
func (i IBAN) InSEPAZone() bool {
	spec, err := defaultRegistry.ibanSpec(i.CountryCode())
	return err == nil && spec.InSEPAZone
}

// IsAspirational reports whether the country's IBAN format is reserved but not yet in the
// official IBAN registry.
func (i IBAN) IsAspirational() bool { return i.bban.IsAspirational() }

// SEPASchemes returns the SEPA schemes the bank of the IBAN takes part in.
func (i IBAN) SEPASchemes() []SEPAScheme { return i.bban.SEPASchemes() }

// BIC returns the BIC of the IBAN's bank code and whether it is known.
func (i IBAN) BIC() (BIC, bool) { return i.bban.BIC() }

// Bank returns the bank of the IBAN's bank code, or nil.
func (i IBAN) Bank() *Bank { return i.bban.Bank() }

// BankName returns the name of the bank, or "".
func (i IBAN) BankName() string { return i.bban.BankName() }

// BankShortName returns the short name of the bank, or "".
func (i IBAN) BankShortName() string { return i.bban.BankShortName() }

// BankCode returns the country specific bank code.
func (i IBAN) BankCode() string { return i.bban.BankCode() }

// BranchCode returns the branch code, if available.
func (i IBAN) BranchCode() string { return i.bban.BranchCode() }

// AccountCode returns the domestic account code.
func (i IBAN) AccountCode() string { return i.bban.AccountCode() }

// AccountID returns the holder specific account identification (Brazil only).
func (i IBAN) AccountID() string { return i.bban.AccountID() }

// AccountType returns the account type (Seychelles, Brazil and Bulgaria only).
func (i IBAN) AccountType() string { return i.bban.AccountType() }

// AccountHolderID returns the account holder's national identification (Iceland only).
func (i IBAN) AccountHolderID() string { return i.bban.AccountHolderID() }

// CurrencyCode returns the account's currency code (Mauritania, Seychelles, Guatemala).
func (i IBAN) CurrencyCode() string { return i.bban.CurrencyCode() }

// NationalChecksumDigits returns the national check digits, if available.
func (i IBAN) NationalChecksumDigits() string { return i.bban.NationalChecksumDigits() }

// MarshalText implements encoding.TextMarshaler.
func (i IBAN) MarshalText() ([]byte, error) { return []byte(i.value), nil }

// UnmarshalText implements encoding.TextUnmarshaler. It validates the IBAN.
func (i *IBAN) UnmarshalText(text []byte) error {
	parsed, err := ParseIBAN(string(text))
	if err != nil {
		return err
	}
	*i = parsed
	return nil
}

// GoString implements fmt.GoStringer.
func (i IBAN) GoString() string { return fmt.Sprintf("bankdir.NewIBANUnchecked(%q)", i.value) }
