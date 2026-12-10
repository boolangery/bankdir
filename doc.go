// Package bankdir validates and generates IBANs and BICs.
//
// It validates the structure, length and check digits of IBANs for all countries of the
// SWIFT IBAN registry, and optionally the national check digits of the BBAN, including
// all checksum methods of the German banks. It looks up the bank of an IBAN or a BIC in
// the registries of 47 countries and the SEPA schemes a bank takes part in, builds IBANs
// from their national components and generates random valid IBANs for testing.
//
//	iban, err := bankdir.ParseIBAN("DE89 3704 0044 0532 0130 00", bankdir.WithBBANValidation())
//	if err != nil {
//		// errors.Is(err, bankdir.ErrInvalidChecksumDigits), ...
//	}
//	fmt.Println(iban.BankName()) // Commerzbank
//
// The registry data is updated weekly from the official sources by cmd/bankdir-update,
// embedded in the package and loaded lazily per country; Preload loads it all at once, for
// services that would rather not load it while serving a request. Package bicdir adds a
// worldwide directory of BICs from GLEIF.
//
// All functions are safe for concurrent use and never panic on untrusted input, except
// the Must* functions. Lookups return copies of the registry records. Inputs are
// normalized by removing whitespace and upper-casing ASCII letters only, and error
// messages never repeat an IBAN. See the README for the full list of guarantees.
package bankdir
