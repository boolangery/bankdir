package bicdir

import (
	"regexp"
	"testing"
)

func TestLookup(t *testing.T) {
	// The embedded data is replaced to test the lookups independently of its content.
	once.Do(func() {})
	dir = newDirectory([]Institution{
		{BIC: "DEUTDEFFXXX", LEI: "7LTWFZYICNSX8D621K86", Name: "DEUTSCHE BANK AKTIENGESELLSCHAFT", CountryCode: "DE", City: "Frankfurt am Main"},
		{BIC: "DEUTDEDBHAM", LEI: "7LTWFZYICNSX8D621K86", Name: "DEUTSCHE BANK AKTIENGESELLSCHAFT", CountryCode: "DE", City: "Frankfurt am Main"},
		{BIC: "BNPAFRPP", LEI: "R0MUWSFPU8MPRO8K5P83", Name: "BNP PARIBAS", CountryCode: "FR", City: "Paris", Status: "INACTIVE"},
	})

	for _, bic := range []string{"DEUTDEFF", "deutdeffxxx", "DEUT DE FF", "DEUTDEFF500"} {
		if inst, ok := Lookup(bic); !ok || inst.BIC != "DEUTDEFFXXX" {
			t.Errorf("%s: got %+v %v", bic, inst, ok)
		}
	}
	if inst, ok := Lookup("DEUTDEDBHAM"); !ok || inst.BIC != "DEUTDEDBHAM" {
		t.Errorf("branch BIC: got %+v", inst)
	}
	if _, ok := Lookup("ZZZZDEFF"); ok {
		t.Error("unknown BIC found")
	}
	if n := len(ByLEI("7ltwfzyicnsx8d621k86")); n != 2 {
		t.Errorf("ByLEI: got %d", n)
	}
	if inst, _ := Lookup("BNPAFRPPXXX"); inst.Active() {
		t.Error("inactive record reported as active")
	}
	if got := ByCountry("de"); len(got) != 2 || got[0].BIC != "DEUTDEDBHAM" {
		t.Errorf("ByCountry: %+v", got)
	}
	if Len() != 3 {
		t.Errorf("Len: %d", Len())
	}
}

var bicRe = regexp.MustCompile(`^[A-Z0-9]{4}[A-Z]{2}[A-Z0-9]{2}([A-Z0-9]{3})?$`)

// TestEmbeddedData checks the embedded directory, which load doesn't report errors for.
func TestEmbeddedData(t *testing.T) {
	insts, err := parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	// load ignores the errors of loadDirectory, which must read the same records.
	d, err := loadDirectory(raw)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.recs) != len(insts) {
		t.Fatalf("loadDirectory read %d records, want %d", len(d.recs), len(insts))
	}
	for i := range insts {
		if got := d.institution(uint32(i)); got != insts[i] {
			t.Fatalf("record %d: got %+v, want %+v", i, got, insts[i])
		}
	}
	// The GLEIF mapping has tens of thousands of BICs; a much smaller file means a broken update.
	if len(insts) < 10000 {
		t.Errorf("only %d BICs in the embedded directory", len(insts))
	}
	seen := map[string]bool{}
	for _, inst := range insts {
		if !bicRe.MatchString(inst.BIC) {
			t.Errorf("invalid BIC %q", inst.BIC)
		}
		if c := canonical(inst.BIC); seen[c] {
			t.Errorf("duplicate BIC %q", inst.BIC)
		} else {
			seen[c] = true
		}
		if len(inst.LEI) != 20 {
			t.Errorf("%s: invalid LEI %q", inst.BIC, inst.LEI)
		}
	}
}

func TestLookAlikeCharacters(t *testing.T) {
	if canonical("deutdeſſ") == "DEUTDESS" {
		t.Error("the long s was case-folded to S")
	}
}

func TestPreload(t *testing.T) {
	if err := Preload(); err != nil {
		t.Fatal(err)
	}
	if dir == nil || len(dir.recs) == 0 {
		t.Fatal("the directory is not loaded")
	}
}
