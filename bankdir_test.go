package bankdir_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/hector-finance/bankdir"
	"github.com/hector-finance/bankdir/internal/hooks"
)

func ExampleParseIBAN() {
	iban, err := bankdir.ParseIBAN("DE89 3704 0044 0532 0130 00")
	if err != nil {
		panic(err)
	}
	bic, _ := iban.BIC()
	fmt.Println(iban.CountryCode(), iban.ChecksumDigits(), iban.BankCode(), iban.AccountCode())
	fmt.Println(iban.Formatted())
	fmt.Println(iban.BankName(), "/", iban.BankShortName(), "/", bic)
	// Output:
	// DE 89 37040044 0532013000
	// DE89 3704 0044 0532 0130 00
	// Commerzbank / Commerzbank Köln / COBADEFF
}

func ExampleIBANFromComponents() {
	iban, err := bankdir.IBANFromComponents("DE", bankdir.Components{
		bankdir.BankCode:    "37040044",
		bankdir.AccountCode: "532013000",
	})
	fmt.Println(iban.Formatted(), err)
	// Output: DE89 3704 0044 0532 0130 00 <nil>
}

func ExampleParseBIC() {
	bic := bankdir.MustParseBIC("GENODEM1GLS")
	fmt.Println(bic.CountryCode(), bic.LocationCode(), bic.PartyPrefix(), bic.Formatted())

	bic = bankdir.MustParseBIC("MARKDEF1100")
	fmt.Println(bic.Type(), bic.DomesticBankCodes(), bic.BankNames(), bic.BankShortNames())
	// Output:
	// DE M1 GENO GENO DE M1 GLS
	// passive [10000000] [Bundesbank] [BBk Berlin]
}

func ExampleBICFromBankCode() {
	bic, _ := bankdir.BICFromBankCode("DE", "20070000")
	fmt.Println(bic.CountryCode(), bic.PartyPrefix(), bic.LocationCode())

	_, err := bankdir.BICFromBankCode("DE", "01010101")
	fmt.Println(err, errors.Is(err, bankdir.ErrInvalidBankCode))
	// Output:
	// DE DEUT HH
	// unknown bank code for country "DE" true
}

func ExampleBIC_SEPASchemes() {
	fmt.Println(bankdir.MustParseBIC("AACSDE33").SEPASchemes())
	fmt.Println(bankdir.NewBICUnchecked("ZZZZDEFFXXX").SEPASchemes())
	// Output:
	// [B2B COR SCC SCT]
	// []
}

func ExampleIBAN_SEPAReachability() {
	sepa, ok := bankdir.MustParseIBAN("DE89370400440532013000").SEPAReachability()
	fmt.Println(ok, sepa.InstantCreditTransfer, sepa.Schemes())
	// Output: true true [B2B COR SCT SCT_INST]
}

func ExampleIBAN_Masked() {
	iban := bankdir.MustParseIBAN("DE89 3704 0044 0532 0130 00")
	fmt.Println(iban.Masked())
	fmt.Println(iban.MaskedFormatted())
	fmt.Println(bankdir.MaskIBAN("not an iban, but sensitive"))
	// Output:
	// DE89**************3000
	// DE89 **** **** **** **30 00
	// NOTA**************TIVE
}

func TestBICCanonical(t *testing.T) {
	for in, want := range map[string]string{"REVOGB21XXX": "REVOGB21", "REVOGB21": "REVOGB21", "DEUTDEDBHAM": "DEUTDEDBHAM"} {
		if got := bankdir.MustParseBIC(in).Canonical(); string(got) != want {
			t.Errorf("%s: want %s, got %s", in, want, got)
		}
	}
	if !reflect.DeepEqual(bankdir.BIC("REVOGB21XXX").Banks(), bankdir.BIC("REVOGB21").Banks()) {
		t.Error("REVOGB21XXX and REVOGB21 must find the same banks")
	}
	if name := bankdir.MustParseBIC("BSABESBB").Bank().Name; name != "BANCO DE SABADELL, S.A." {
		t.Errorf("unexpected bank %q", name)
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]error{
		"DE89370400440532013001":  bankdir.ErrInvalidChecksumDigits,
		"DE8937040044053201300":   bankdir.ErrInvalidLength,
		"XX89370400440532013000":  bankdir.ErrInvalidCountryCode,
		"DE89-370400440532013000": bankdir.ErrInvalidStructure,
		"AB1234567890":            bankdir.ErrInvalidCountryCode,
	}
	for in, kind := range cases {
		_, err := bankdir.ParseIBAN(in)
		if !errors.Is(err, kind) || !errors.Is(err, bankdir.ErrInvalid) {
			t.Errorf("%s: want %v, got %v", in, kind, err)
		}
	}
	if bankdir.NewIBANUnchecked("AB1234567890").IsValid() {
		t.Error("AB1234567890 must be invalid")
	}
	if bankdir.NewBICUnchecked("FOOBARBAZ").IsValid() {
		t.Error("FOOBARBAZ must be invalid")
	}
}

func TestNationalChecksum(t *testing.T) {
	// A valid IBAN check digit over a wrong German account check digit.
	iban, err := bankdir.IBANFromBBAN("DE", "200700001234567890")
	if err != nil {
		t.Fatal(err)
	}
	if err := iban.Validate(bankdir.WithBBANValidation()); !errors.Is(err, bankdir.ErrInvalidBBANChecksum) {
		t.Errorf("want ErrInvalidBBANChecksum, got %v", err)
	}
	// Albania has national check digits but no known algorithm.
	al := bankdir.MustParseIBAN("AL47212110090000000235698741")
	if err := al.Validate(bankdir.WithBBANValidation()); err != nil {
		t.Errorf("unverifiable check digits must be accepted, got %v", err)
	}
	if err := al.Validate(bankdir.WithStrictNationalChecksum()); !errors.Is(err, bankdir.ErrNationalChecksumNotVerified) {
		t.Errorf("want ErrNationalChecksumNotVerified, got %v", err)
	}
}

func TestRegistryMismatch(t *testing.T) {
	// Correct check digits over BBANs that don't match the registry.
	for _, tc := range []struct {
		country, bban string
		kind          error
	}{
		{"FR", "2004101005050001302606", bankdir.ErrInvalidLength},     // one character short
		{"FR", "200410100505000130260X6", bankdir.ErrInvalidStructure}, // letter in the national check digits
		{"ZZ", "20041010050500013M026", bankdir.ErrInvalidCountryCode}, // no IBAN format
	} {
		iban, err := bankdir.IBANFromBBAN(tc.country, tc.bban)
		if !errors.Is(err, tc.kind) || !errors.Is(err, bankdir.ErrRegistryMismatch) || !errors.Is(err, bankdir.ErrInvalid) {
			t.Errorf("%s %s: want %v and ErrRegistryMismatch, got %v", tc.country, tc.bban, tc.kind, err)
		}
		if _, err := bankdir.ParseIBAN(iban.String(), bankdir.WithBBANValidation()); !errors.Is(err, bankdir.ErrRegistryMismatch) {
			t.Errorf("ParseIBAN(%q) with BBAN validation: want ErrRegistryMismatch, got %v", iban, err)
		}
	}

	// Errors that a stale registry can't explain are not marked.
	for _, s := range []string{
		"FR1520041010050500013M02606",              // wrong check digits
		"ZZ0020041010050500013M026",                // wrong check digits, unknown country
		"FR14-2004101005050001",                    // invalid characters
		"FR14" + strings.Repeat("0", 31),           // longer than 34 characters
		"DE89370400440532013000" + "0000000000000", // too long for ISO 13616
	} {
		if _, err := bankdir.ParseIBAN(s); err == nil || errors.Is(err, bankdir.ErrRegistryMismatch) {
			t.Errorf("ParseIBAN(%q): want an error not matching ErrRegistryMismatch, got %v", s, err)
		}
	}

	// A wrong national checksum depends on data too, but is not marked.
	de, err := bankdir.IBANFromBBAN("DE", "200700001234567890")
	if err != nil {
		t.Fatal(err)
	}
	if err := de.Validate(bankdir.WithBBANValidation()); !errors.Is(err, bankdir.ErrInvalidBBANChecksum) || errors.Is(err, bankdir.ErrRegistryMismatch) {
		t.Errorf("want ErrInvalidBBANChecksum without ErrRegistryMismatch, got %v", err)
	}
}

func TestRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, country := range bankdir.IBANCountries() {
		for i := 0; i < 20; i++ {
			iban, err := bankdir.RandomIBAN(bankdir.RandomOptions{CountryCode: country, Rand: r, NoRegistry: i%2 == 1})
			if err != nil {
				t.Fatalf("%s: %v", country, err)
			}
			if err := iban.Validate(bankdir.WithBBANValidation()); err != nil {
				t.Errorf("%s: random IBAN %s is invalid: %v", country, iban, err)
			}
		}
	}
	// Pinned bank code: the check digit is solved with that bank's method.
	for i := 0; i < 50; i++ {
		iban, err := bankdir.RandomIBAN(bankdir.RandomOptions{
			CountryCode: "DE", Rand: r, Values: bankdir.Components{bankdir.BankCode: "37040044"},
		})
		if err != nil || iban.BankCode() != "37040044" || iban.Validate(bankdir.WithBBANValidation()) != nil {
			t.Errorf("pinned bank code: %s %v", iban, err)
		}
	}
	if _, err := bankdir.RandomIBAN(bankdir.RandomOptions{Rand: r}); err != nil {
		t.Error(err)
	}
}

func TestJSON(t *testing.T) {
	type account struct {
		IBAN bankdir.IBAN `json:"iban"`
		BIC  bankdir.BIC  `json:"bic"`
	}
	var a account
	if err := json.Unmarshal([]byte(`{"iban":"de89 3704 0044 0532 0130 00","bic":"cobadeffxxx"}`), &a); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(a)
	if string(out) != `{"iban":"DE89370400440532013000","bic":"COBADEFFXXX"}` {
		t.Errorf("unexpected JSON %s", out)
	}
	if err := json.Unmarshal([]byte(`{"iban":"DE00370400440532013000"}`), &a); !errors.Is(err, bankdir.ErrInvalidChecksumDigits) {
		t.Errorf("want ErrInvalidChecksumDigits, got %v", err)
	}
}

// TestRegistry checks the integrity of the embedded data, e.g. after an update.
func TestRegistry(t *testing.T) {
	if n := len(bankdir.IBANCountries()); n < 100 {
		t.Errorf("only %d IBAN countries", n)
	}
	total := 0
	for _, country := range bankdir.BankCountries() {
		banks := bankdir.BanksByCountry(country)
		if len(banks) == 0 {
			t.Errorf("%s: no banks", country)
		}
		total += len(banks)
		for _, b := range banks {
			if b.BankCode == "" && b.BIC == "" {
				t.Errorf("%s: bank without code and BIC: %+v", country, b)
			}
			if b.ChecksumAlgo != "default" && !hooks.HasNationalChecksum(country, b.ChecksumAlgo) {
				t.Errorf("%s %s: unknown checksum method %s", country, b.BankCode, b.ChecksumAlgo)
			}
		}
	}
	if total < 20000 {
		t.Errorf("only %d banks", total)
	}
	if len(bankdir.BIC("AACSDE33").SEPASchemes()) == 0 {
		t.Error("SCL directory not loaded")
	}
}

func TestConcurrentUse(t *testing.T) {
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for _, s := range []string{"DE89370400440532013000", "FR1420041010050500013M02606", "GB82WEST12345698765432"} {
				iban := bankdir.MustParseIBAN(s, bankdir.WithBBANValidation())
				_ = iban.BankName()
				_, _ = iban.BIC()
			}
		}()
	}
	wg.Wait()
}
