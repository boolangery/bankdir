package bankdir

import (
	"errors"
	"fmt"
)

// ErrInvalid is matched by every error that this package returns about the caller's
// input: a value that is invalid or unknown, or that the operation doesn't support. Use
// the kinds below to tell them apart.
var ErrInvalid = errors.New("bankdir: invalid input")

// Kinds of errors. Use errors.Is to test for them.
var (
	// ErrInvalidLength means that the length of the input does not match the
	// specification.
	ErrInvalidLength = errors.New("invalid length")
	// ErrInvalidStructure means that the input has a structural error, e.g. invalid
	// characters.
	ErrInvalidStructure = errors.New("invalid structure")
	// ErrInvalidCountryCode means that the country code of the input is unknown.
	ErrInvalidCountryCode = errors.New("invalid country code")
	// ErrInvalidBankCode means that the bank code is invalid or unknown.
	ErrInvalidBankCode = errors.New("invalid bank code")
	// ErrInvalidBranchCode means that the branch code has an invalid structure.
	ErrInvalidBranchCode = errors.New("invalid branch code")
	// ErrInvalidAccountCode means that the account code has an invalid structure.
	ErrInvalidAccountCode = errors.New("invalid account code")
	// ErrInvalidChecksumDigits means that the check digits of the IBAN are invalid.
	ErrInvalidChecksumDigits = errors.New("invalid checksum digits")
	// ErrInvalidBBANChecksum means that the national check digits of the BBAN are
	// invalid.
	ErrInvalidBBANChecksum = errors.New("invalid BBAN checksum")
	// ErrGenerateRandomOverflow means that no valid random value could be generated.
	ErrGenerateRandomOverflow = errors.New("random generation overflow")
	// ErrNationalChecksumNotVerified means that the BBAN specification of the country
	// has national check digits, but no algorithm is known to verify them. It is only
	// returned when strict national checksum validation is requested, see
	// WithStrictNationalChecksum.
	ErrNationalChecksumNotVerified = errors.New("national checksum not verified")
	// ErrUnsupported means that the operation is not supported for the country.
	ErrUnsupported = errors.New("unsupported")
)

// Error is the error type returned by this package. It matches both its Kind and
// ErrInvalid with errors.Is.
type Error struct {
	Kind error
	Msg  string
}

// Error returns the message of the error.
func (e *Error) Error() string { return e.Msg }

// Unwrap returns the kind of the error and ErrInvalid.
func (e *Error) Unwrap() []error { return []error{e.Kind, ErrInvalid} }

func newError(kind error, format string, args ...any) error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}
