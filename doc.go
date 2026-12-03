// Package schwifty validates and generates IBANs and BICs.
//
// It validates the structure, length and check digits of IBANs for all countries of the
// SWIFT IBAN registry, and optionally the national check digits of the BBAN, including
// all checksum methods of the German banks. It looks up the bank of an IBAN or a BIC in
// the registries of 47 countries and the SEPA schemes a bank takes part in, builds IBANs
// from their national components and generates random valid IBANs for testing.
//
//	iban, err := schwifty.ParseIBAN("DE89 3704 0044 0532 0130 00", schwifty.WithBBANValidation())
//	if err != nil {
//		// errors.Is(err, schwifty.ErrInvalidChecksumDigits), ...
//	}
//	fmt.Println(iban.BankName()) // Commerzbank
//
// The registry data is updated weekly from the official sources by cmd/schwifty-update,
// embedded in the package and loaded lazily per country. Package bicdir adds a worldwide
// directory of BICs from GLEIF. All functions are safe for concurrent use. Bank records
// returned by the lookups are shared and must not be modified.
package schwifty
