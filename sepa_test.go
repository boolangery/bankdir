package bankdir

import (
	"reflect"
	"testing"
	"testing/fstest"
)

// withEPC replaces the EPC data of the default registry for the duration of a test.
func withEPC(t *testing.T, data string) {
	t.Helper()
	table, err := parseEPC([]byte(data))
	if err != nil {
		t.Fatal(err)
	}
	saved := defaultRegistry
	r := newRegistry(saved.fsys)
	r.epcOnce.Do(func() { r.epc = table })
	defaultRegistry = r
	t.Cleanup(func() { defaultRegistry = saved })
}

func TestSEPAReachability(t *testing.T) {
	withEPC(t, `{
"COBADEFF": ["B2B","COR","SCT","SCT_INST"],
"RVSAAT2S029": ["COR","SCT"],
"DEUTDEFF500": ["SCT"]
}`)
	for _, tc := range []struct {
		bic   string
		known bool
		want  SEPAReachability
	}{
		{"COBADEFF", true, SEPAReachability{CreditTransfer: true, InstantCreditTransfer: true, CoreDirectDebit: true, B2BDirectDebit: true}},
		{"cobadeffxxx", true, SEPAReachability{CreditTransfer: true, InstantCreditTransfer: true, CoreDirectDebit: true, B2BDirectDebit: true}},
		{"COBADEFF123", true, SEPAReachability{CreditTransfer: true, InstantCreditTransfer: true, CoreDirectDebit: true, B2BDirectDebit: true}}, // branch → primary office
		{"RVSAAT2S029", true, SEPAReachability{CreditTransfer: true, CoreDirectDebit: true}},
		{"RVSAAT2S", false, SEPAReachability{}}, // a branch doesn't make its primary office reachable
		{"DEUTDEFF500", true, SEPAReachability{CreditTransfer: true}},
		{"DEUTDEFF", false, SEPAReachability{}},
		{"", false, SEPAReachability{}},
		{"X", false, SEPAReachability{}},
		{"COBADEFF1234567", false, SEPAReachability{}},
	} {
		got, ok := BIC(tc.bic).SEPAReachability()
		if ok != tc.known || got != tc.want {
			t.Errorf("%q: got %+v, %v; want %+v, %v", tc.bic, got, ok, tc.want, tc.known)
		}
	}
	got, ok := MustParseIBAN("DE89370400440532013000").SEPAReachability()
	if !ok || !got.InstantCreditTransfer {
		t.Errorf("IBAN of COBADEFF: %+v, %v", got, ok)
	}
	if want := []SEPAScheme{SEPAB2BDirectDebit, SEPACoreDirectDebit, SEPACreditTransfer, SEPAInstantCreditTransfer}; !reflect.DeepEqual(got.Schemes(), want) {
		t.Errorf("Schemes: %v", got.Schemes())
	}
	if s := (SEPAReachability{}).Schemes(); s != nil {
		t.Errorf("no schemes: %v", s)
	}
}

func TestParseEPCRejectsBadData(t *testing.T) {
	for _, data := range []string{`[]`, `{"cobadeff": ["SCT"]}`, `{"COBADE": ["SCT"]}`, `{"COBADEFF": ["XYZ"]}`} {
		if _, err := parseEPC([]byte(data)); err == nil {
			t.Errorf("%s: no error", data)
		}
	}
	r := newRegistry(fstest.MapFS{})
	if _, err := r.loadEPC(); err == nil {
		t.Error("missing epc.json: no error")
	}
}

func TestMask(t *testing.T) {
	for _, tc := range []struct{ in, masked, formatted, bban string }{
		{"DE89 3704 0044 0532 0130 00", "DE89**************3000", "DE89 **** **** **** **30 00", "**************3000"},
		{"NO9386011117947", "NO93*******7947", "NO93 **** ***7 947", "*******7947"},
		{"de89370400440532013000", "DE89**************3000", "DE89 **** **** **** **30 00", "**************3000"},
		{"DE8937040", "DE89*****", "DE89 **** *", "*****"},
		{"DE89", "DE89", "DE89", ""},
		{"", "", "", ""},
		{"DE89ä3704004405320130", "*********************", "**** **** **** **** **** *", "*****************"},
	} {
		iban := NewIBANUnchecked(tc.in)
		if got := iban.Masked(); got != tc.masked {
			t.Errorf("%q: Masked = %q, want %q", tc.in, got, tc.masked)
		}
		if got := MaskIBAN(tc.in); got != tc.masked {
			t.Errorf("%q: MaskIBAN = %q, want %q", tc.in, got, tc.masked)
		}
		if got := iban.MaskedFormatted(); got != tc.formatted {
			t.Errorf("%q: MaskedFormatted = %q, want %q", tc.in, got, tc.formatted)
		}
		if got := iban.BBAN().Masked(); got != tc.bban {
			t.Errorf("%q: BBAN.Masked = %q, want %q", tc.in, got, tc.bban)
		}
	}
}

// TestEmbeddedEPC guards against an empty or truncated data/epc.json.
func TestEmbeddedEPC(t *testing.T) {
	table, err := newRegistry(defaultRegistry.fsys).loadEPC()
	if err != nil {
		t.Fatal(err)
	}
	if n := len(table.keys); n < 2000 {
		t.Errorf("only %d BICs in data/epc.json", n)
	}
	if got, ok := BIC("COBADEFFXXX").SEPAReachability(); !ok || !got.CreditTransfer {
		t.Errorf("COBADEFF: %+v, %v", got, ok)
	}
}
