package schwifty_test

import (
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"reflect"
	"sync"
	"testing"

	schwifty "github.com/boolangery/bankdir"
	"github.com/boolangery/bankdir/internal/hooks"
)

func ExampleParseIBAN() {
	iban, err := schwifty.ParseIBAN("DE89 3704 0044 0532 0130 00")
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

func ExampleGenerateIBAN() {
	iban, err := schwifty.GenerateIBAN("DE", schwifty.Components{
		schwifty.BankCode:    "37040044",
		schwifty.AccountCode: "532013000",
	})
	fmt.Println(iban.Formatted(), err)
	// Output: DE89 3704 0044 0532 0130 00 <nil>
}

func ExampleParseBIC() {
	bic := schwifty.MustParseBIC("GENODEM1GLS")
	fmt.Println(bic.CountryCode(), bic.LocationCode(), bic.BankCode(), bic.Formatted())

	bic = schwifty.MustParseBIC("MARKDEF1100")
	fmt.Println(bic.Type(), bic.DomesticBankCodes(), bic.BankNames(), bic.BankShortNames())
	// Output:
	// DE M1 GENO GENO DE M1 GLS
	// passive [10000000] [Bundesbank] [BBk Berlin]
}

func ExampleBICFromBankCode() {
	bic, _ := schwifty.BICFromBankCode("DE", "20070000")
	fmt.Println(bic.CountryCode(), bic.BankCode(), bic.LocationCode())

	_, err := schwifty.BICFromBankCode("DE", "01010101")
	fmt.Println(err, errors.Is(err, schwifty.ErrInvalidBankCode))
	// Output:
	// DE DEUT HH
	// Unknown bank code '01010101' for country 'DE' true
}

func ExampleBIC_SEPASchemes() {
	fmt.Println(schwifty.MustParseBIC("AACSDE33").SEPASchemes())
	fmt.Println(schwifty.NewBICUnchecked("ZZZZDEFFXXX").SEPASchemes())
	// Output:
	// [B2B COR SCC SCT]
	// []
}

func TestBICCanonical(t *testing.T) {
	for in, want := range map[string]string{"REVOGB21XXX": "REVOGB21", "REVOGB21": "REVOGB21", "DEUTDEDBHAM": "DEUTDEDBHAM"} {
		if got := schwifty.MustParseBIC(in).Canonical(); string(got) != want {
			t.Errorf("%s: want %s, got %s", in, want, got)
		}
	}
	if !reflect.DeepEqual(schwifty.BIC("REVOGB21XXX").Banks(), schwifty.BIC("REVOGB21").Banks()) {
		t.Error("REVOGB21XXX and REVOGB21 must find the same banks")
	}
	if name := schwifty.MustParseBIC("BSABESBB").Bank().Name; name != "BANCO DE SABADELL, S.A." {
		t.Errorf("unexpected bank %q", name)
	}
}

func TestErrors(t *testing.T) {
	cases := map[string]error{
		"DE89370400440532013001":  schwifty.ErrInvalidChecksumDigits,
		"DE8937040044053201300":   schwifty.ErrInvalidLength,
		"XX89370400440532013000":  schwifty.ErrInvalidCountryCode,
		"DE89-370400440532013000": schwifty.ErrInvalidStructure,
		"AB1234567890":            schwifty.ErrInvalidCountryCode,
	}
	for in, kind := range cases {
		_, err := schwifty.ParseIBAN(in)
		if !errors.Is(err, kind) || !errors.Is(err, schwifty.ErrSchwifty) {
			t.Errorf("%s: want %v, got %v", in, kind, err)
		}
	}
	if schwifty.NewIBANUnchecked("AB1234567890").IsValid() {
		t.Error("AB1234567890 must be invalid")
	}
	if schwifty.NewBICUnchecked("FOOBARBAZ").IsValid() {
		t.Error("FOOBARBAZ must be invalid")
	}
}

func TestNationalChecksum(t *testing.T) {
	// A valid IBAN check digit over a wrong German account check digit.
	iban, err := schwifty.IBANFromBBAN("DE", "200700001234567890")
	if err != nil {
		t.Fatal(err)
	}
	if err := iban.Validate(schwifty.WithBBANValidation()); !errors.Is(err, schwifty.ErrInvalidBBANChecksum) {
		t.Errorf("want ErrInvalidBBANChecksum, got %v", err)
	}
	// Albania has national check digits but no known algorithm.
	al := schwifty.MustParseIBAN("AL47212110090000000235698741")
	if err := al.Validate(schwifty.WithBBANValidation()); err != nil {
		t.Errorf("unverifiable check digits must be accepted, got %v", err)
	}
	if err := al.Validate(schwifty.WithStrictNationalChecksum()); !errors.Is(err, schwifty.ErrNationalChecksumNotVerified) {
		t.Errorf("want ErrNationalChecksumNotVerified, got %v", err)
	}
}

func TestRandom(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for _, country := range schwifty.IBANCountries() {
		for i := 0; i < 20; i++ {
			iban, err := schwifty.RandomIBAN(schwifty.RandomOptions{CountryCode: country, Rand: r, NoRegistry: i%2 == 1})
			if err != nil {
				t.Fatalf("%s: %v", country, err)
			}
			if err := iban.Validate(schwifty.WithBBANValidation()); err != nil {
				t.Errorf("%s: random IBAN %s is invalid: %v", country, iban, err)
			}
		}
	}
	// Pinned bank code: the check digit is solved with that bank's method.
	for i := 0; i < 50; i++ {
		iban, err := schwifty.RandomIBAN(schwifty.RandomOptions{
			CountryCode: "DE", Rand: r, Values: schwifty.Components{schwifty.BankCode: "37040044"},
		})
		if err != nil || iban.BankCode() != "37040044" || iban.Validate(schwifty.WithBBANValidation()) != nil {
			t.Errorf("pinned bank code: %s %v", iban, err)
		}
	}
	if _, err := schwifty.RandomIBAN(schwifty.RandomOptions{Rand: r}); err != nil {
		t.Error(err)
	}
}

func TestJSON(t *testing.T) {
	type account struct {
		IBAN schwifty.IBAN `json:"iban"`
		BIC  schwifty.BIC  `json:"bic"`
	}
	var a account
	if err := json.Unmarshal([]byte(`{"iban":"de89 3704 0044 0532 0130 00","bic":"cobadeffxxx"}`), &a); err != nil {
		t.Fatal(err)
	}
	out, _ := json.Marshal(a)
	if string(out) != `{"iban":"DE89370400440532013000","bic":"COBADEFFXXX"}` {
		t.Errorf("unexpected JSON %s", out)
	}
	if err := json.Unmarshal([]byte(`{"iban":"DE00370400440532013000"}`), &a); !errors.Is(err, schwifty.ErrInvalidChecksumDigits) {
		t.Errorf("want ErrInvalidChecksumDigits, got %v", err)
	}
}

// TestRegistry checks the integrity of the embedded data, e.g. after an update.
func TestRegistry(t *testing.T) {
	if n := len(schwifty.IBANCountries()); n < 100 {
		t.Errorf("only %d IBAN countries", n)
	}
	total := 0
	for _, country := range schwifty.BankCountries() {
		banks := schwifty.BanksByCountry(country)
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
	if len(schwifty.BIC("AACSDE33").SEPASchemes()) == 0 {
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
				iban := schwifty.MustParseIBAN(s, schwifty.WithBBANValidation())
				_ = iban.BankName()
				_, _ = iban.BIC()
			}
		}()
	}
	wg.Wait()
}
