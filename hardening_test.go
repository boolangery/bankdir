package bankdir

import (
	"errors"
	"math/rand/v2"
	"strings"
	"sync"
	"testing"
)

// TestEmbeddedDataLoads makes sure that every embedded registry file parses, since a file
// that doesn't would otherwise only show as banks missing from the lookups.
func TestEmbeddedDataLoads(t *testing.T) {
	if err := defaultRegistry.verify(); err != nil {
		t.Fatal(err)
	}
	if n := len(BankCountries()); n < 40 {
		t.Fatalf("only %d countries have a bank registry", n)
	}
	if n := len(IBANCountries()); n < 80 {
		t.Fatalf("only %d countries have an IBAN specification", n)
	}
}

// TestIBANSpecsConsistent checks the IBAN specifications against each other: the lengths,
// the BBAN formats and the positions of the components must agree.
func TestIBANSpecsConsistent(t *testing.T) {
	for _, cc := range IBANCountries() {
		spec, err := defaultRegistry.ibanSpec(cc)
		if err != nil {
			t.Fatal(err)
		}
		if len(cc) != 2 || !isUpperAlnum(cc) {
			t.Errorf("%s: invalid country code", cc)
		}
		if spec.IBANLength != spec.BBANLength+4 {
			t.Errorf("%s: IBAN length %d, BBAN length %d", cc, spec.IBANLength, spec.BBANLength)
		}
		if spec.IBANLength < 5 || spec.IBANLength > 34 {
			t.Errorf("%s: IBAN length %d out of the ISO 13616 range", cc, spec.IBANLength)
		}
		max, exact := 0, true
		for _, s := range spec.segments {
			max += s.Count
			exact = exact && s.Exact
			if s.Class == 'e' {
				t.Errorf("%s: the BBAN spec %s allows spaces", cc, spec.BBANFormat)
			}
		}
		if exact && max != spec.BBANLength || max < spec.BBANLength {
			t.Errorf("%s: BBAN spec %s doesn't give length %d", cc, spec.BBANFormat, spec.BBANLength)
		}
		for c, r := range spec.Positions {
			if r.IsEmpty() {
				continue
			}
			if r.Start < 0 || r.Start >= r.End || r.End > spec.BBANLength {
				t.Errorf("%s: position %v of %s out of the BBAN", cc, r, c)
			}
		}
	}
}

// TestBankRecordsConsistent checks every bank record of the registry.
func TestBankRecordsConsistent(t *testing.T) {
	statuses := map[BankStatus]bool{StatusActive: true, StatusMerged: true, StatusClosed: true, StatusDelisted: true}
	for _, cc := range BankCountries() {
		banks := BanksByCountry(cc)
		if len(banks) == 0 {
			t.Errorf("%s: no banks", cc)
		}
		for _, b := range banks {
			if b.CountryCode != cc {
				t.Errorf("%s: bank %s has country %s", cc, b.BankCode, b.CountryCode)
			}
			if !statuses[b.Status] {
				t.Errorf("%s %s: unknown status %q", cc, b.BankCode, b.Status)
			}
			for _, bic := range []string{b.BIC, b.LegacyBIC} {
				if bic == "" {
					continue
				}
				if err := BIC(bic).Validate(); err != nil {
					t.Errorf("%s %s: invalid BIC %q: %v", cc, b.BankCode, bic, err)
				}
			}
			if strings.TrimSpace(b.Name) == "" {
				t.Errorf("%s %s: no name", cc, b.BankCode)
			}
			if b.ChecksumAlgo != "default" && lookupAlgorithm(cc, b.ChecksumAlgo) == nil {
				t.Errorf("%s %s: unknown checksum method %q", cc, b.BankCode, b.ChecksumAlgo)
			}
		}
	}
}

// TestLookAlikeCharactersRejected: Unicode case mapping must not turn look-alike
// characters into a valid IBAN or BIC.
func TestLookAlikeCharactersRejected(t *testing.T) {
	for _, s := range []string{
		"\u0131T60X0542811101000000123456", // dotless i
		"GB82WE\u017fT12345698765432",      // long s
		"DE89370400440532013000\u212a",     // Kelvin sign
		"DE89\uff13\uff17040044053201300",  // full width digits
		"DE89370400440532013000\u200b",     // zero width space
	} {
		if _, err := ParseIBAN(s); !errors.Is(err, ErrInvalidStructure) {
			t.Errorf("ParseIBAN(%q): got %v, want ErrInvalidStructure", s, err)
		}
	}
	for _, s := range []string{"DEUTDE\u017f\u017f", "\u0131NGBNL2A"} {
		if _, err := ParseBIC(s); err == nil {
			t.Errorf("ParseBIC(%q) accepted", s)
		}
	}
	// Whitespace, including the no-break space of copy-pasted text, is still ignored.
	if _, err := ParseIBAN("de89 3704\u00a00044\t0532 0130 00"); err != nil {
		t.Error(err)
	}
}

// TestErrorMessagesSafe: error messages must not repeat an IBAN, which is personal data,
// and may repeat other untrusted input only quoted and escaped.
func TestErrorMessagesSafe(t *testing.T) {
	for _, s := range []string{"DE89370400440532013001", "DE8937040044053201300!", "DE8937040044053201300A"} {
		_, err := ParseIBAN(s)
		if err == nil {
			t.Fatalf("ParseIBAN(%q) accepted", s)
		}
		if strings.Contains(err.Error(), "3704004405320130") {
			t.Errorf("error %q repeats the IBAN", err)
		}
	}
	_, err := BICFromBankCode("DE", "1\n2"+strings.Repeat("x", 1000))
	if msg := err.Error(); strings.ContainsAny(msg, "\n") || len(msg) > 200 {
		t.Errorf("error message not sanitized: %q", msg)
	}
}

// TestRegistryIsolation: modifying the result of a lookup doesn't modify the registry.
func TestRegistryIsolation(t *testing.T) {
	spec, err := IBANSpecByCountry("DE")
	if err != nil {
		t.Fatal(err)
	}
	spec.IBANLength = 99
	spec.Positions[BankCode] = Range{0, 1}
	iban := MustParseIBAN("DE89370400440532013000")
	if iban.BankCode() != "37040044" {
		t.Fatal("modifying a spec changed the registry")
	}
	for _, banks := range [][]*Bank{BanksByCode("DE", "37040044"), BanksByBIC("COBADEFF"), BanksByCountry("DE")} {
		for _, b := range banks {
			b.Name, b.BIC = "Mallory", "MALLDEFF"
		}
		_ = append(banks, &Bank{})
	}
	b := iban.Bank()
	b.Name = "Mallory"
	if iban.BankName() != "Commerzbank" {
		t.Fatalf("modifying a bank changed the registry: %q", iban.BankName())
	}
	if bic, _ := iban.BIC(); bic != "COBADEFF" {
		t.Fatalf("modifying a bank changed the registry: %s", bic)
	}
}

// TestUnknownCountriesNotCached: lookups with arbitrary country codes must not grow the
// cache, or untrusted input could exhaust the memory.
func TestUnknownCountriesNotCached(t *testing.T) {
	before := func() int {
		defaultRegistry.mu.RLock()
		defer defaultRegistry.mu.RUnlock()
		return len(defaultRegistry.banks)
	}()
	for i := 0; i < 1000; i++ {
		BanksByCode("Z"+strings.Repeat("Q", i%50)+string(rune('A'+i%26)), "1")
		BanksByBIC("ABCD" + string(rune('0'+i%10)) + "QFF")
	}
	defaultRegistry.mu.RLock()
	after := len(defaultRegistry.banks)
	defaultRegistry.mu.RUnlock()
	if after != before {
		t.Fatalf("the cache grew from %d to %d countries", before, after)
	}
}

// TestConcurrentLookups is meant for the race detector: the lazily loaded registries must
// be safe for concurrent use.
func TestConcurrentLookups(t *testing.T) {
	r := newRegistry(defaultRegistry.fsys)
	var wg sync.WaitGroup
	for g := 0; g < 16; g++ {
		wg.Add(1)
		go func(g int) {
			defer wg.Done()
			for _, cc := range []string{"DE", "FR", "AT", "NL", "BE", "XX"} {
				if _, err := r.ibanSpec(cc); err != nil && cc != "XX" {
					t.Error(err)
				}
				_ = r.countryBanks(cc)
			}
			_, _ = r.loadSCL()
			if _, err := ParseIBAN("DE89370400440532013000", WithBBANValidation()); err != nil {
				t.Error(err)
			}
			_ = MustParseBIC("COBADEFF").Banks()
		}(g)
	}
	wg.Wait()
}

// TestChecksumErrorsDontRepeatAccount: a national checksum error must not repeat the
// account number, which is personal data.
func TestChecksumErrorsDontRepeatAccount(t *testing.T) {
	err := NewBBAN("DE", "37040044"+"98765X4321").ValidateNationalChecksum(false)
	if err == nil {
		t.Fatal("expected an error")
	}
	if strings.Contains(err.Error(), "98765") {
		t.Errorf("error %q repeats the account number", err)
	}
}

// TestRandomKeepsCallerValues: RandomBBAN must not cut or hide an invalid value of the
// caller.
func TestRandomKeepsCallerValues(t *testing.T) {
	for _, tc := range []struct {
		country string
		values  Components
		kind    error
	}{
		{"DE", Components{BankCode: "3704004499999", AccountCode: "0532013000"}, ErrInvalidBankCode},
		{"IT", Components{AccountCode: "a-b"}, ErrInvalidStructure},
	} {
		_, err := RandomBBAN(RandomOptions{CountryCode: tc.country, Values: tc.values})
		if !errors.Is(err, tc.kind) {
			t.Errorf("%s %v: got %v, want %v", tc.country, tc.values, err, tc.kind)
		}
	}
}

// TestRandomWithAccountCode: with only the account code given, a bank whose checksum
// method rejects it must not make the generation fail.
func TestRandomWithAccountCode(t *testing.T) {
	for _, tc := range []struct{ country, account string }{{"DE", "0532013000"}, {"NO", "123456"}} {
		for seed := uint64(0); seed < 200; seed++ {
			r := rand.New(rand.NewPCG(seed, seed))
			_, err := RandomIBAN(RandomOptions{CountryCode: tc.country, Rand: r, Values: Components{AccountCode: tc.account}})
			if err != nil {
				t.Fatalf("%s seed %d: %v", tc.country, seed, err)
			}
		}
	}
}

// TestErrorsDontRepeatIBAN: an IBAN passed where a code is expected must not show up in
// the error, not even in part.
func TestErrorsDontRepeatIBAN(t *testing.T) {
	const iban = "DE89 3704 0044 0532 0130 00"
	errs := []error{}
	_, err := IBANSpecByCountry(iban)
	errs = append(errs, err)
	_, err = BICFromBankCode("DE", iban)
	errs = append(errs, err)
	_, err = BBANFromComponents(iban, nil)
	errs = append(errs, err)
	for i, err := range errs {
		if err == nil {
			t.Fatalf("%d: expected an error", i)
		}
		if strings.Contains(err.Error(), "3704") || strings.Contains(err.Error(), "0532") {
			t.Errorf("%d: error %q repeats the IBAN", i, err)
		}
	}
}

// TestRandomReportsFailingChecksum: values that alone fail the national checksum are
// the caller's error, not bad luck.
func TestRandomReportsFailingChecksum(t *testing.T) {
	_, err := RandomBBAN(RandomOptions{CountryCode: "DE", Values: Components{BankCode: "37040044", AccountCode: "9999999999"}})
	if err == nil || errors.Is(err, ErrGenerateRandomOverflow) {
		t.Errorf("got %v, want a checksum error", err)
	}
}

// TestErrorsDontRepeatAccountNumber: an account number passed where a BIC, bank code or
// country code is expected must not show up in the error.
func TestErrorsDontRepeatAccountNumber(t *testing.T) {
	const account = "86011117947"
	_, err1 := ParseBIC(account)
	_, err2 := BICFromBankCode("DE", account[:10])
	_, err3 := IBANSpecByCountry(account)
	for i, err := range []error{err1, err2, err3} {
		if err == nil {
			t.Fatalf("%d: expected an error", i)
		}
		if strings.Contains(err.Error(), "0111") {
			t.Errorf("%d: error %q repeats the account number", i, err)
		}
	}
}
