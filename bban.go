package schwifty

import (
	"strings"
)

// BBAN is the Basic Bank Account Number, the national account number of a country. Its
// format is decided by the national central bank or payment authority of each country.
type BBAN struct {
	countryCode string
	value       string
}

// NewBBAN returns the BBAN value of the country, normalized but not validated.
func NewBBAN(countryCode, value string) BBAN {
	return BBAN{countryCode: countryCode, value: clean(value)}
}

// Components are the national components of a BBAN, keyed by Component.
type Components map[Component]string

// BBANFromComponents builds a BBAN from its national components. Missing components are
// filled with zeros and the national check digits are computed where the country has a
// default checksum algorithm.
func BBANFromComponents(countryCode string, values Components) (BBAN, error) {
	spec, err := defaultRegistry.ibanSpec(countryCode)
	if err != nil {
		return BBAN{}, err
	}
	if !spec.HasPositions() {
		return BBAN{}, newError(ErrUnsupported, "BBAN generation for %s not supported", countryCode)
	}
	components := map[Component]string{}
	for _, c := range AllComponents {
		components[c] = zfill(clean(values[c]), spec.Positions[c].Length())
	}
	splitBranchCode(components, spec.Positions, values)

	for _, c := range AllComponents {
		r := spec.Positions[c]
		if r.IsEmpty() {
			continue
		}
		if len(components[c]) > r.Length() {
			name := strings.ToUpper(string(c)[:1]) + strings.ReplaceAll(string(c)[1:], "_", " ")
			kind := ErrInvalidStructure
			switch c {
			case BankCode:
				kind = ErrInvalidBankCode
			case BranchCode:
				kind = ErrInvalidBranchCode
			case AccountCode, AccountID, AccountType, AccountHolderID:
				kind = ErrInvalidAccountCode
			}
			return BBAN{}, newError(kind, "%s exceeds maximum size %d", name, r.Length())
		}
	}

	checksum, err := computeNationalChecksum(countryCode, components)
	if err != nil {
		return BBAN{}, err
	}
	if checksum != "" {
		components[NationalChecksumDigits] = checksum
	}

	bban := strings.Repeat("0", spec.BBANLength)
	for _, c := range AllComponents {
		r := spec.Positions[c]
		if r.IsEmpty() {
			continue
		}
		bban = safeSlice(bban, 0, r.Start) + components[c] + safeSlice(bban, r.End, len(bban))
	}
	return BBAN{countryCode: countryCode, value: bban}, nil
}

// safeSlice slices s, clamping the bounds to the string.
func safeSlice(s string, start, end int) string {
	if start > len(s) {
		start = len(s)
	}
	if end > len(s) {
		end = len(s)
	}
	if start > end {
		return ""
	}
	return s[start:end]
}

func zfill(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

// splitBranchCode splits a bank code that includes the branch code, unless the branch
// code was given separately.
func splitBranchCode(components map[Component]string, ranges map[Component]Range, values Components) {
	bankLen, branchLen := ranges[BankCode].Length(), ranges[BranchCode].Length()
	bank := components[BankCode]
	if clean(values[BranchCode]) == "" && len(bank) == bankLen+branchLen {
		components[BranchCode] = bank[bankLen : bankLen+branchLen]
		components[BankCode] = bank[:bankLen]
	}
}

func computeNationalChecksum(countryCode string, components map[Component]string) (string, error) {
	algo := lookupAlgorithm(countryCode, "default")
	if algo == nil {
		return "", nil
	}
	return safely(func() (string, error) {
		values := make([]string, 0, len(algo.accepts()))
		for _, c := range algo.accepts() {
			values = append(values, components[c])
		}
		return algo.compute(values)
	})
}

// CountryCode returns the country code of the BBAN.
func (b BBAN) CountryCode() string { return b.countryCode }

// String returns the BBAN.
func (b BBAN) String() string { return b.value }

// Spec returns the specification of the country.
func (b BBAN) Spec() (*IBANSpec, error) { return defaultRegistry.ibanSpec(b.countryCode) }

// IsAspirational reports whether the country's IBAN format is reserved but not yet in the
// official IBAN registry. Aspirational IBANs may be rejected by banking systems.
func (b BBAN) IsAspirational() bool {
	spec, err := b.Spec()
	return err == nil && spec.Aspirational
}

// Component returns the value of component c, or "" if it is unknown.
func (b BBAN) Component(c Component) string {
	spec, err := b.Spec()
	if err != nil {
		return ""
	}
	r := spec.Positions[c]
	return slice(b.value, r.Start, r.End)
}

// BankCode returns the country specific bank code.
func (b BBAN) BankCode() string { return b.Component(BankCode) }

// BranchCode returns the branch code of the bank, if available.
func (b BBAN) BranchCode() string { return b.Component(BranchCode) }

// AccountCode returns the domestic account code.
func (b BBAN) AccountCode() string { return b.Component(AccountCode) }

// AccountID returns the holder specific account identification (Brazil only).
func (b BBAN) AccountID() string { return b.Component(AccountID) }

// AccountType returns the account type (Seychelles, Brazil and Bulgaria only).
func (b BBAN) AccountType() string { return b.Component(AccountType) }

// AccountHolderID returns the account holder's national identification (Iceland only).
func (b BBAN) AccountHolderID() string { return b.Component(AccountHolderID) }

// CurrencyCode returns the account's currency code (Mauritania, Seychelles, Guatemala).
func (b BBAN) CurrencyCode() string { return b.Component(CurrencyCode) }

// NationalChecksumDigits returns the national check digits, if available.
func (b BBAN) NationalChecksumDigits() string { return b.Component(NationalChecksumDigits) }

func (b BBAN) bankLookupKey() string {
	spec, err := b.Spec()
	if err != nil {
		return ""
	}
	var key strings.Builder
	for _, c := range spec.bicLookupComponents {
		key.WriteString(b.Component(c))
	}
	return key.String()
}

// Bank returns the bank of the BBAN's bank code, or nil if it is unknown.
func (b BBAN) Bank() *Bank { return getBank(b.countryCode, b.bankLookupKey()) }

func getBank(countryCode, bankCode string) *Bank {
	banks := BanksByCode(countryCode, bankCode)
	if len(banks) == 0 {
		return nil
	}
	return sortByRank(banks)[0]
}

// BankName returns the name of the bank, or "" if it is unknown.
func (b BBAN) BankName() string {
	if bank := b.Bank(); bank != nil {
		return bank.Name
	}
	return ""
}

// BankShortName returns the short name of the bank, or "" if it is unknown.
func (b BBAN) BankShortName() string {
	if bank := b.Bank(); bank != nil {
		return bank.ShortName
	}
	return ""
}

// BIC returns the BIC of the BBAN's bank code and whether it is known.
func (b BBAN) BIC() (BIC, bool) {
	bic, err := BICFromBankCode(b.countryCode, b.bankLookupKey())
	return bic, err == nil
}

// SEPASchemes returns the SEPA schemes of the bank, see BIC.SEPASchemes.
func (b BBAN) SEPASchemes() []SEPAScheme {
	if bic, ok := b.BIC(); ok {
		return bic.SEPASchemes()
	}
	return nil
}

func (b BBAN) checksumAlgorithm() algorithm {
	name := "default"
	if bank := b.Bank(); bank != nil {
		name = bank.ChecksumAlgo
	}
	return lookupAlgorithm(b.countryCode, name)
}

// CanVerifyNationalChecksum reports whether the national check digits of the BBAN can be
// verified, i.e. whether an algorithm is known for its country (and bank).
func (b BBAN) CanVerifyNationalChecksum() bool { return b.checksumAlgorithm() != nil }

// ValidateNationalChecksum validates the national check digits. The error matches
// ErrInvalidBBANChecksum if they are invalid.
//
// Where the country's specification declares national check digits but no algorithm is
// known to verify them, the digits are accepted unchecked. Pass strict=true to get an
// error matching ErrNationalChecksumNotVerified instead.
func (b BBAN) ValidateNationalChecksum(strict bool) error {
	algo := b.checksumAlgorithm()
	if algo == nil {
		if strict {
			spec, err := b.Spec()
			if err == nil && !spec.Positions[NationalChecksumDigits].IsEmpty() {
				return newError(ErrNationalChecksumNotVerified,
					"No national checksum algorithm is registered for %s: the national check digits were not verified", b.countryCode)
			}
		}
		return nil
	}
	ok, err := safely(func() (bool, error) {
		values := make([]string, 0, len(algo.accepts()))
		for _, c := range algo.accepts() {
			values = append(values, b.Component(c))
		}
		return algo.validate(values, b.NationalChecksumDigits())
	})
	if err != nil {
		return err
	}
	if !ok {
		return newError(ErrInvalidBBANChecksum, "Invalid national checksum")
	}
	return nil
}
