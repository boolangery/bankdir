package bankdir

import (
	"errors"
	"reflect"
	"sort"
	"sync"
	"testing"
	"testing/fstest"
	"time"
)

// The lookups by BIC and by bank code read the order of the records from the registry
// instead of building and sorting every record. The functions below are the plain
// implementations they replace, which the tests compare them with on the whole registry.

// refRankLess reports whether a ranks lower than b: by status, whether they have a BIC,
// whether it is the BIC of the primary office, Primary and finally the canonical BIC.
func refRankLess(a, b *Bank) bool {
	key := func(bank *Bank) ([4]int, string) {
		bic := canonicalBIC(bank.BIC)
		return [4]int{statusRank[bank.Status], b2i(bic != ""), b2i(len(bic) == 8), b2i(bank.Primary)}, bic
	}
	ka, bicA := key(a)
	kb, bicB := key(b)
	for i := range ka {
		if ka[i] != kb[i] {
			return ka[i] < kb[i]
		}
	}
	return bicA < bicB
}

func refSortByRank(banks []*Bank) []*Bank {
	sorted := append([]*Bank(nil), banks...)
	sort.SliceStable(sorted, func(i, j int) bool { return refRankLess(sorted[j], sorted[i]) })
	return sorted
}

func refBanksOfBIC(bic string) []*Bank {
	banks := BanksByBIC(bic)
	sort.SliceStable(banks, func(i, j int) bool {
		if banks[i].Name != banks[j].Name {
			return banks[i].Name < banks[j].Name
		}
		return banks[i].BankCode < banks[j].BankCode
	})
	return refSortByRank(banks)
}

func refRankedBanks(bic BIC) []*Bank {
	banks := refBanksOfBIC(string(bic))
	if len(banks) == 0 && bic.BranchCode() != "" {
		banks = refBanksOfBIC(string(bic)[:8])
	}
	return banks
}

func refValues(banks []*Bank, get func(*Bank) string) []string {
	var out []string
	seen := map[string]bool{}
	for _, bank := range banks {
		if v := get(bank); v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// TestBICLookupsMatchReference checks every lookup by BIC against the plain
// implementation, for every BIC of the registry and a branch of it that isn't listed.
func TestBICLookupsMatchReference(t *testing.T) {
	seen := map[string]bool{}
	check := func(s string) {
		if s == "" || seen[s] {
			return
		}
		seen[s] = true
		bic := BIC(s)
		want := refBanksOfBIC(s)
		if got := bic.Banks(); !reflect.DeepEqual(got, want) {
			t.Fatalf("%s: Banks differ from the reference", s)
		}
		if got := bic.Exists(); got != (len(want) > 0) {
			t.Fatalf("%s: Exists = %v with %d records", s, got, len(want))
		}
		ranked := refRankedBanks(bic)
		var best *Bank
		if len(ranked) > 0 {
			best = ranked[0]
		}
		if got := bic.Bank(); !reflect.DeepEqual(got, best) {
			t.Fatalf("%s: Bank = %+v, want %+v", s, got, best)
		}
		for name, c := range map[string]struct {
			got []string
			get func(*Bank) string
		}{
			"DomesticBankCodes": {bic.DomesticBankCodes(), func(b *Bank) string { return b.BankCode }},
			"BankNames":         {bic.BankNames(), func(b *Bank) string { return b.Name }},
			"BankShortNames":    {bic.BankShortNames(), func(b *Bank) string { return b.ShortName }},
		} {
			if want := refValues(ranked, c.get); !reflect.DeepEqual(c.got, want) {
				t.Fatalf("%s: %s = %q, want %q", s, name, c.got, want)
			}
		}
	}
	for _, bank := range AllBanks() {
		for _, s := range []string{bank.BIC, bank.LegacyBIC} {
			check(s)
			if len(s) == 8 {
				check(s + "XXX")
				check(s + "QQ9") // a branch, which falls back to its institution if not listed
			}
		}
	}
	for _, s := range []string{"", "ABCDZZ", "ABCDZZ22", "ABCDDE", "COBADEFF1", "çççççççç", "cobadeff", " COBA DEFF "} {
		seen[s] = false
		check(s)
	}
	if len(seen) < 10000 {
		t.Fatalf("only %d BICs checked", len(seen))
	}
}

// TestBankCodeLookupsMatchReference checks every lookup by bank code against the plain
// implementation, for every bank code of the registry.
func TestBankCodeLookupsMatchReference(t *testing.T) {
	type code struct{ country, code string }
	seen := map[code]bool{}
	check := func(country, bankCode string) {
		if seen[code{country, bankCode}] {
			return
		}
		seen[code{country, bankCode}] = true
		ranked := refSortByRank(BanksByCode(country, bankCode))

		bank, ok := getBank(country, bankCode)
		if ok != (len(ranked) > 0) || ok && !reflect.DeepEqual(&bank, ranked[0]) {
			t.Fatalf("%s %q: getBank = %+v, %v, want the first of %d", country, bankCode, bank, ok, len(ranked))
		}

		var want []BIC
		for _, s := range refValues(ranked, func(b *Bank) string { return b.BIC }) {
			want = append(want, BIC(s))
		}
		got, err := BICCandidatesFromBankCode(country, bankCode)
		if len(ranked) == 0 {
			if !errors.Is(err, ErrInvalidBankCode) || got != nil {
				t.Fatalf("%s %q: candidates = %v, %v for an unknown bank code", country, bankCode, got, err)
			}
		} else if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("%s %q: candidates = %v, %v, want %v", country, bankCode, got, err, want)
		}

		first, err := BICFromBankCode(country, bankCode)
		if len(want) == 0 {
			if !errors.Is(err, ErrInvalidBankCode) || first != "" {
				t.Fatalf("%s %q: BIC = %q, %v without a BIC", country, bankCode, first, err)
			}
		} else if err != nil || first != want[0] {
			t.Fatalf("%s %q: BIC = %q, %v, want %q", country, bankCode, first, err, want[0])
		}
	}
	for _, bank := range AllBanks() {
		check(bank.CountryCode, bank.BankCode)
	}
	check("DE", "")
	check("DE", "00000000")
	check("ZZ", "1")
	check("", "")
	if len(seen) < 10000 {
		t.Fatalf("only %d bank codes checked", len(seen))
	}
}

// TestRankOf: the rank orders records by status, then having a BIC, then having the BIC
// of a primary office, then Primary.
func TestRankOf(t *testing.T) {
	ascending := []uint8{
		rankOf(StatusClosed, "", false),
		rankOf(StatusDelisted, "", true),
		rankOf(StatusClosed, "COBADEFF100", false),
		rankOf(StatusClosed, "COBADEFF100", true),
		rankOf(StatusDelisted, "COBADEFF", false),
		rankOf(StatusClosed, "COBADEFF", true),
		rankOf(StatusMerged, "", false),
		rankOf(StatusMerged, "COBADEFF", true),
		rankOf(StatusActive, "", false),
		rankOf(StatusActive, "", true),
		rankOf(StatusActive, "COBADEFF100", false),
		rankOf(StatusActive, "COBADEFF", false),
		rankOf(StatusActive, "COBADEFF", true),
	}
	for i := 1; i < len(ascending); i++ {
		if ascending[i-1] >= ascending[i] {
			t.Fatalf("rank %d (%d) is not below rank %d (%d)", i-1, ascending[i-1], i, ascending[i])
		}
	}
	if rankOf(StatusClosed, "", false) != rankOf(StatusDelisted, "", false) {
		t.Fatal("closed and delisted banks must rank the same")
	}
}

func TestPreload(t *testing.T) {
	if err := Preload(); err != nil {
		t.Fatal(err)
	}
	entries, countries := defaultRegistry.bankEntries()
	if len(countries) == 0 {
		t.Fatal("no bank registry")
	}
	for _, c := range countries {
		if entries[c].banks == nil {
			t.Fatalf("the banks of %s are not loaded", c)
		}
	}
	if defaultRegistry.ibanSpecs == nil || defaultRegistry.scl == nil || defaultRegistry.epc == nil {
		t.Fatal("a registry is not loaded")
	}
}

// slowFS delays the reading of one file.
type slowFS struct {
	fstest.MapFS
	slow    string
	started chan struct{}
	release chan struct{}
}

func (f *slowFS) ReadFile(name string) ([]byte, error) {
	if name == f.slow {
		close(f.started)
		<-f.release
	}
	return f.MapFS.ReadFile(name)
}

// TestLoadingACountryDoesNotBlockOthers: while the banks of a country are loading, the
// lookups of the other countries must not wait.
func TestLoadingACountryDoesNotBlockOthers(t *testing.T) {
	file := func(country string) *fstest.MapFile {
		return &fstest.MapFile{Data: []byte(`{"country": "` + country + `", "source": "", "banks": [{"code": "1", "name": "Bank"}]}`)}
	}
	fsys := &slowFS{
		MapFS:   fstest.MapFS{"banks/aa.json": file("AA"), "banks/bb.json": file("BB")},
		slow:    "banks/aa.json",
		started: make(chan struct{}),
		release: make(chan struct{}),
	}
	r := newRegistry(fsys)

	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		if got := len(r.countryBanks("AA").withCode("1")); got != 1 {
			t.Errorf("AA has %d banks of code 1, want 1", got)
		}
	}()
	<-fsys.started // AA is loading, and stays so until released

	done := make(chan int)
	go func() { done <- len(r.countryBanks("BB").withCode("1")) + len(r.countryBanks("ZZ").withCode("1")) }()
	select {
	case got := <-done:
		if got != 1 {
			t.Errorf("BB and ZZ have %d banks of code 1, want 1", got)
		}
	case <-time.After(10 * time.Second):
		t.Error("the lookups of other countries wait for the country that is loading")
	}
	close(fsys.release)
	wg.Wait()
}

// The worst cases of the registry: the BIC with the most records and the bank code with
// the most records.
const (
	benchBusyBIC     = "DABADKKK"
	benchBusyCountry = "UA"
	benchBusyCode    = "305299"
)

func BenchmarkBICExists(b *testing.B) {
	for _, bic := range []BIC{"COBADEFF", benchBusyBIC} {
		b.Run(string(bic), func(b *testing.B) {
			if !bic.Exists() {
				b.Fatal("not found")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				bic.Exists()
			}
		})
	}
}

func BenchmarkBICBank(b *testing.B) {
	for _, bic := range []BIC{"COBADEFF", benchBusyBIC} {
		b.Run(string(bic), func(b *testing.B) {
			if bic.Bank() == nil {
				b.Fatal("not found")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				bic.Bank()
			}
		})
	}
}

func BenchmarkBICDomesticBankCodes(b *testing.B) {
	for _, bic := range []BIC{"COBADEFF", benchBusyBIC} {
		b.Run(string(bic), func(b *testing.B) {
			if len(bic.DomesticBankCodes()) == 0 {
				b.Fatal("not found")
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				bic.DomesticBankCodes()
			}
		})
	}
}

func BenchmarkBICFromBankCode(b *testing.B) {
	for _, c := range [][2]string{{"DE", "37040044"}, {benchBusyCountry, benchBusyCode}} {
		b.Run(c[0], func(b *testing.B) {
			if _, err := BICFromBankCode(c[0], c[1]); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = BICFromBankCode(c[0], c[1])
			}
		})
	}
}

func BenchmarkBICCandidatesFromBankCode(b *testing.B) {
	for _, c := range [][2]string{{"DE", "37040044"}, {benchBusyCountry, benchBusyCode}} {
		b.Run(c[0], func(b *testing.B) {
			if _, err := BICCandidatesFromBankCode(c[0], c[1]); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				_, _ = BICCandidatesFromBankCode(c[0], c[1])
			}
		})
	}
}

func BenchmarkIBANBank(b *testing.B) {
	iban := MustParseIBAN("DE89370400440532013000")
	iban.Bank()
	b.ReportAllocs()
	b.RunParallel(func(pb *testing.PB) {
		for pb.Next() {
			iban.Bank()
		}
	})
}
