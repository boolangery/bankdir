package packed

import "testing"

func TestStrings(t *testing.T) {
	var b StringsBuilder
	words := []string{"FR", "BNP PARIBAS", "", "FR", "Paris", "BNP PARIBAS", "é"}
	ids := make([]uint32, len(words))
	for i, w := range words {
		ids[i] = b.Add(w)
	}
	if ids[0] != ids[3] || ids[1] != ids[5] {
		t.Errorf("repeated strings got different ids: %v", ids)
	}
	if ids[2] != 0 {
		t.Errorf("empty string got id %d", ids[2])
	}
	tab := b.Strings()
	for i, w := range words {
		if got := tab.Get(ids[i]); got != w {
			t.Errorf("Get(%d) = %q, want %q", ids[i], got, w)
		}
	}
	if tab.Len() != 5 {
		t.Errorf("Len = %d, want 5", tab.Len())
	}

	var empty StringsBuilder
	et := empty.Strings()
	if et.Get(0) != "" || et.Len() != 1 {
		t.Error("empty table")
	}
}

func TestBICKey(t *testing.T) {
	// The keys sort like the BICs.
	bics := []string{"0000AA00", "0000AA00000", "AAAAAA00", "AAAAAA0001Z", "DEUTDEFF", "DEUTDEFF500", "DEUTDEFFZZZ", "DEUTDEFG", "ZZZZZZZZZZZ"}
	var prev BICKey
	for i, bic := range bics {
		k, ok := MakeBICKey(bic)
		if !ok {
			t.Fatalf("%s rejected", bic)
		}
		if i > 0 && k <= prev {
			t.Errorf("%s sorts before %s", bic, bics[i-1])
		}
		if k.String() != bic {
			t.Errorf("String() = %q, want %q", k.String(), bic)
		}
		prev = k
	}
	for _, s := range []string{"", "DEUTDEFF5000", "deutdeff", "DEUT DEFF", "DEUTDEFé"} {
		if _, ok := MakeBICKey(s); ok {
			t.Errorf("%q accepted", s)
		}
	}
}
