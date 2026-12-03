package bicdir

import "testing"

func TestLookup(t *testing.T) {
	// The embedded data is replaced to test the lookups independently of its content.
	once.Do(func() {})
	all = []Institution{
		{BIC: "DEUTDEFFXXX", LEI: "7LTWFZYICNSX8D621K86", Name: "DEUTSCHE BANK AKTIENGESELLSCHAFT", Country: "DE", City: "Frankfurt am Main"},
		{BIC: "DEUTDEDBHAM", LEI: "7LTWFZYICNSX8D621K86", Name: "DEUTSCHE BANK AKTIENGESELLSCHAFT", Country: "DE", City: "Frankfurt am Main"},
		{BIC: "BNPAFRPP", LEI: "R0MUWSFPU8MPRO8K5P83", Name: "BNP PARIBAS", Country: "FR", City: "Paris", Status: "INACTIVE"},
	}
	byBIC, byLEI = map[string]int{}, map[string][]int{}
	for i, inst := range all {
		byBIC[canonical(inst.BIC)] = i
		byLEI[inst.LEI] = append(byLEI[inst.LEI], i)
	}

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
