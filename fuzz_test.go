package bankdir

import (
	"errors"
	"math/big"
	"strings"
	"testing"
)

// The fuzz tests check invariants that must hold for any input, so that untrusted input can
// never crash a caller or be accepted when it shouldn't be. Run one with e.g.
//
//	go test -run=^$ -fuzz=FuzzParseIBAN -fuzztime=60s
//
// Without -fuzz, `go test` runs them on their seed corpus.

func isUpperAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !(c >= 'A' && c <= 'Z' || c >= '0' && c <= '9') {
			return false
		}
	}
	return true
}

// mod97Oracle checks the IBAN check digits the way ISO 13616 describes it, with arbitrary
// precision arithmetic, independently of the implementation of the package.
func mod97Oracle(iban string) bool {
	rearranged := iban[4:] + iban[:4]
	var digits strings.Builder
	for i := 0; i < len(rearranged); i++ {
		c := rearranged[i]
		if c >= 'A' && c <= 'Z' {
			digits.WriteString(big.NewInt(int64(c-'A') + 10).String())
		} else {
			digits.WriteByte(c)
		}
	}
	n, ok := new(big.Int).SetString(digits.String(), 10)
	return ok && new(big.Int).Mod(n, big.NewInt(97)).Int64() == 1
}

var ibanSeeds = []string{
	"DE89 3704 0044 0532 0130 00", "de89370400440532013000", "GB82WEST12345698765432",
	"FR1420041010050500013M02606", "IT60X0542811101000000123456", "BE68539007547034",
	"NO9386011117947", "IS140159260076545510730339", "CZ6508000000192000145399",
	"DE00370400440532013000", "DE99370400440532013000", "XX89370400440532013000",
	"", " ", "DE", "DE8", "\u0131T60X0542811101000000123456", "DE89\u00a03704004405320130\u200b00",
	"DE89370400440532013000\x00", strings.Repeat("9", 100),
}

func FuzzParseIBAN(f *testing.F) {
	for _, s := range ibanSeeds {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		for _, opts := range [][]Option{nil, {WithBBANValidation()}, {WithStrictNationalChecksum()}} {
			iban, err := ParseIBAN(s, opts...)
			// Every accessor must be safe on any IBAN, valid or not.
			_ = iban.Formatted()
			_ = iban.BankCode() + iban.BranchCode() + iban.AccountCode() + iban.NationalChecksumDigits()
			_ = iban.AccountID() + iban.AccountType() + iban.AccountHolderID() + iban.CurrencyCode()
			_, _ = iban.Numeric()
			_, _ = iban.BIC()
			_ = iban.BankName()
			_ = iban.SEPASchemes()
			_ = iban.InSEPAZone()
			_ = iban.BBAN().CanVerifyNationalChecksum()
			if err != nil {
				if !errors.Is(err, ErrInvalid) {
					t.Fatalf("ParseIBAN(%q): error %v doesn't match ErrInvalid", s, err)
				}
				// Only an IBAN that passes every check independent of the registry is marked.
				if v := iban.String(); errors.Is(err, ErrRegistryMismatch) {
					if len(v) > 34 || !isUpperAlnum(v) || !mod97Oracle(v) || v[2:4] < "02" || v[2:4] > "98" {
						t.Fatalf("ParseIBAN(%q) = %v on %q", s, err, v)
					}
				}
				continue
			}
			v := iban.String()
			if len(v) < 5 || len(v) > 34 || !isUpperAlnum(v) {
				t.Fatalf("ParseIBAN(%q) accepted %q", s, v)
			}
			if !mod97Oracle(v) {
				t.Fatalf("ParseIBAN(%q) accepted %q, whose check digits are wrong", s, v)
			}
			if cd := iban.ChecksumDigits(); cd < "02" || cd > "98" {
				t.Fatalf("ParseIBAN(%q) accepted check digits %s", s, cd)
			}
			spec, err := IBANSpecByCountry(iban.CountryCode())
			if err != nil || spec.IBANLength != len(v) {
				t.Fatalf("ParseIBAN(%q) accepted %q with the wrong length", s, v)
			}
			// The normalized and formatted forms parse to the same IBAN.
			for _, again := range []string{v, iban.Formatted(), strings.ToLower(v)} {
				other, err := ParseIBAN(again, opts...)
				if err != nil || other.String() != v {
					t.Fatalf("ParseIBAN(%q) = %v, %v; want %s", again, other, err, v)
				}
			}
			// Rebuilding the IBAN from its BBAN gives the same check digits.
			rebuilt, err := IBANFromBBAN(iban.CountryCode(), iban.BBAN().String())
			if err != nil || rebuilt.String() != v {
				t.Fatalf("IBANFromBBAN of %s = %v, %v", v, rebuilt, err)
			}
		}
	})
}

// FuzzIBANCheckDigits checks that changing a single character, or swapping two adjacent
// ones, of a valid IBAN is always detected, which ISO 7064 MOD 97-10 guarantees.
func FuzzIBANCheckDigits(f *testing.F) {
	f.Add("DE89370400440532013000", uint8(5), uint8(3), false)
	f.Add("GB82WEST12345698765432", uint8(7), uint8(1), true)
	f.Add("FR1420041010050500013M02606", uint8(22), uint8(20), true)
	f.Fuzz(func(t *testing.T, s string, pos, delta uint8, swap bool) {
		iban, err := ParseIBAN(s)
		if err != nil {
			return
		}
		v := []byte(iban.String())
		i := int(pos) % len(v)
		if swap {
			if i+1 >= len(v) || v[i] == v[i+1] {
				return
			}
			v[i], v[i+1] = v[i+1], v[i]
		} else {
			if !(v[i] >= '0' && v[i] <= '9') {
				return
			}
			d := int(delta)%9 + 1
			v[i] = byte('0' + (int(v[i]-'0')+d)%10)
		}
		if i < 2 {
			return // a different country code is a different specification
		}
		if _, err := ParseIBAN(string(v)); err == nil {
			t.Fatalf("%s accepted after changing %s", v, iban)
		}
	})
}

func FuzzParseBIC(f *testing.F) {
	for _, s := range []string{"GENODEM1GLS", "MARKDEF1100", "deutdeff", "DEUTDEFFXXX", "1234DEFF", "DEUTXXFF",
		"", "DEUT DE FF", "DEUTDEFF1", "\u0131NGBNL2A", "DEUTDEFF\x00\x00\x00"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		bic, err := ParseBIC(s)
		_ = bic.Formatted() + bic.Type() + bic.PartyPrefix() + bic.LocationCode() + bic.BranchCode()
		_ = bic.Canonical()
		_ = bic.Banks()
		_ = bic.SEPASchemes()
		_ = bic.DomesticBankCodes()
		_ = BanksByBIC(s)
		if err != nil {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("ParseBIC(%q): error %v doesn't match ErrInvalid", s, err)
			}
			return
		}
		v := string(bic)
		if (len(v) != 8 && len(v) != 11) || !isUpperAlnum(v) {
			t.Fatalf("ParseBIC(%q) accepted %q", s, v)
		}
		if bic.ValidateSWIFT() == nil && !isUpperAlnum(v[:4]) {
			t.Fatalf("ValidateSWIFT accepted %q", v)
		}
	})
}

func FuzzIBANFromComponents(f *testing.F) {
	f.Add("DE", "37040044", "", "532013000")
	f.Add("FR", "20041", "01005", "0500013M026")
	f.Add("IT", "05428", "11101", "000000123456")
	f.Add("GB", "WEST", "123456", "98765432")
	f.Add("IS", "0159", "26", "007654")
	f.Fuzz(func(t *testing.T, country, bank, branch, account string) {
		iban, err := IBANFromComponents(country, Components{BankCode: bank, BranchCode: branch, AccountCode: account})
		if err != nil {
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("IBANFromComponents: error %v doesn't match ErrInvalid", err)
			}
			return
		}
		if _, err := ParseIBAN(iban.String()); err != nil {
			t.Fatalf("IBANFromComponents(%q, %q, %q, %q) = %s, which is invalid: %v", country, bank, branch, account, iban, err)
		}
	})
}

func FuzzBanksByCode(f *testing.F) {
	f.Add("DE", "37040044")
	f.Add("de", "")
	f.Add("\x00\xff", "x")
	f.Fuzz(func(t *testing.T, country, code string) {
		_ = BanksByCode(country, code)
		_, _ = BICFromBankCode(country, code)
		_ = BanksByCountry(country)
	})
}
