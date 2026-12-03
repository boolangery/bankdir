package schwifty

import (
	"errors"
	"fmt"
)

// ErrSchwifty is matched by every error returned by this package, so that
// errors.Is(err, ErrSchwifty) tells whether an error is a validation error.
var ErrSchwifty = errors.New("schwifty")

// Kinds of errors. Use errors.Is to test for them.
var (
	// ErrInvalidLength: the length of the input does not match the specification.
	ErrInvalidLength = errors.New("invalid length")
	// ErrInvalidStructure: the input has a structural error, e.g. invalid characters.
	ErrInvalidStructure = errors.New("invalid structure")
	// ErrInvalidCountryCode: the country code of the input is unknown.
	ErrInvalidCountryCode = errors.New("invalid country code")
	// ErrInvalidBankCode: the bank code is invalid or unknown.
	ErrInvalidBankCode = errors.New("invalid bank code")
	// ErrInvalidBranchCode: the branch code has an invalid structure.
	ErrInvalidBranchCode = errors.New("invalid branch code")
	// ErrInvalidAccountCode: the account code has an invalid structure.
	ErrInvalidAccountCode = errors.New("invalid account code")
	// ErrInvalidChecksumDigits: the check digits of the IBAN are invalid.
	ErrInvalidChecksumDigits = errors.New("invalid checksum digits")
	// ErrInvalidBBANChecksum: the national check digits of the BBAN are invalid.
	ErrInvalidBBANChecksum = errors.New("invalid BBAN checksum")
	// ErrGenerateRandomOverflow: no valid random value could be generated.
	ErrGenerateRandomOverflow = errors.New("random generation overflow")
	// ErrNationalChecksumNotVerified: the BBAN specification of the country has national
	// check digits, but no algorithm is known to verify them. It is only returned when
	// strict national checksum validation is requested, see WithStrictNationalChecksum.
	ErrNationalChecksumNotVerified = errors.New("national checksum not verified")
	// ErrUnsupported: the operation is not supported for the country.
	ErrUnsupported = errors.New("unsupported")
)

// Error is the error type returned by this package. It matches both its Kind and
// ErrSchwifty with errors.Is.
type Error struct {
	Kind error
	Msg  string
}

func (e *Error) Error() string { return e.Msg }

// Unwrap returns the kind of the error and ErrSchwifty.
func (e *Error) Unwrap() []error { return []error{e.Kind, ErrSchwifty} }

func newError(kind error, format string, args ...any) error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}
