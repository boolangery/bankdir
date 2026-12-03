package schwifty

import (
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"
)

// The test vectors were recorded from the Python library schwifty, of which this package
// started as a port (see testdata/vectors.json.gz, "recorded_from"). They only cover
// behavior that doesn't depend on the registry data, so that updates of the data don't
// invalidate them: the checksum methods, the IBAN formats and the structure of BICs.

type result struct {
	OK  json.RawMessage `json:"ok"`
	Err string          `json:"err"`
}

type golden struct {
	German []struct {
		M           string  `json:"m"`
		B           string  `json:"b"`
		A           string  `json:"a"`
		Validate    result  `json:"validate"`
		Compute     result  `json:"compute"`
		Solve       result  `json:"solve"`
		SolvedValid *result `json:"solved_valid"`
	} `json:"german"`
	IBANs []struct {
		IBAN         string  `json:"iban"`
		Valid        result  `json:"valid"`
		ValidBBAN    *result `json:"valid_bban"`
		Unverified   bool    `json:"unverified"`
		Compact      string  `json:"compact"`
		Formatted    string  `json:"formatted"`
		BankCode     string  `json:"bank_code"`
		BranchCode   string  `json:"branch_code"`
		AccountCode  string  `json:"account_code"`
		National     string  `json:"national"`
		InSEPAZone   bool    `json:"in_sepa_zone"`
		Aspirational bool    `json:"aspirational"`
		Numeric      string  `json:"numeric"`
	} `json:"ibans"`
	Components []struct {
		Country string            `json:"country"`
		Values  map[string]string `json:"values"`
		BBAN    result            `json:"bban"`
	} `json:"components"`
	BICs []struct {
		BIC       string `json:"bic"`
		Valid     result `json:"valid"`
		SWIFT     result `json:"swift"`
		Formatted string `json:"formatted"`
		Canonical string `json:"canonical"`
		Type      string `json:"type"`
	} `json:"bics"`
}

func loadGolden(t *testing.T) *golden {
	t.Helper()
	f, err := os.Open("testdata/vectors.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var g golden
	if err := json.NewDecoder(zr).Decode(&g); err != nil {
		t.Fatal(err)
	}
	return &g
}

var errorKinds = map[string]error{
	"InvalidLength":               ErrInvalidLength,
	"InvalidStructure":            ErrInvalidStructure,
	"InvalidCountryCode":          ErrInvalidCountryCode,
	"InvalidBankCode":             ErrInvalidBankCode,
	"InvalidBranchCode":           ErrInvalidBranchCode,
	"InvalidAccountCode":          ErrInvalidAccountCode,
	"InvalidChecksumDigits":       ErrInvalidChecksumDigits,
	"InvalidBBANChecksum":         ErrInvalidBBANChecksum,
	"GenerateRandomOverflowError": ErrGenerateRandomOverflow,
	"SchwiftyException":           ErrUnsupported,
}

// checkErr compares a Go error with the outcome recorded from Python. Python exceptions
// that are not schwifty's own ("crash") must be some error in Go.
func checkErr(t *testing.T, what string, want result, err error) bool {
	t.Helper()
	switch {
	case want.Err == "" && err != nil:
		t.Errorf("%s: unexpected error %v", what, err)
	case want.Err == "":
		return true
	case err == nil:
		t.Errorf("%s: want error %s, got none", what, want.Err)
	case want.Err == "crash":
		if !errors.Is(err, ErrSchwifty) {
			t.Errorf("%s: want a schwifty error, got %v", what, err)
		}
	case !errors.Is(err, errorKinds[want.Err]):
		t.Errorf("%s: want error %s, got %v", what, want.Err, err)
	}
	return false
}

func checkValue(t *testing.T, what string, want result, got any) {
	t.Helper()
	if want.OK == nil {
		return
	}
	wantJSON := string(want.OK)
	gotJSON, _ := json.Marshal(got)
	var a, b any
	_ = json.Unmarshal([]byte(wantJSON), &a)
	_ = json.Unmarshal(gotJSON, &b)
	if !reflect.DeepEqual(a, b) {
		t.Errorf("%s: want %s, got %s", what, wantJSON, gotJSON)
	}
}

func TestGoldenGermanChecksums(t *testing.T) {
	g := loadGolden(t)
	for _, v := range g.German {
		algo := lookupAlgorithm("DE", v.M)
		if algo == nil {
			t.Errorf("method %s is missing", v.M)
			continue
		}
		comps := []string{v.A}
		if len(algo.accepts()) == 2 {
			comps = []string{v.B, v.A}
		}
		what := "DE:" + v.M + " " + v.B + " " + v.A

		ok, err := safely(func() (bool, error) { return algo.validate(append([]string(nil), comps...), "") })
		if checkErr(t, what+" validate", v.Validate, err) {
			checkValue(t, what+" validate", v.Validate, ok)
		}
		d, err := safely(func() (string, error) { return algo.compute(append([]string(nil), comps...)) })
		if checkErr(t, what+" compute", v.Compute, err) {
			checkValue(t, what+" compute", v.Compute, d)
		}
		solved, err := safely(func() ([]string, error) { return algo.solve(append([]string(nil), comps...)) })
		if checkErr(t, what+" solve", v.Solve, err) {
			checkValue(t, what+" solve", v.Solve, solved)
		}
		if v.SolvedValid != nil && solved != nil {
			ok, err := safely(func() (bool, error) { return algo.validate(solved, "") })
			if checkErr(t, what+" solved validate", *v.SolvedValid, err) {
				checkValue(t, what+" solved validate", *v.SolvedValid, ok)
			}
		}
	}
	t.Logf("%d German vectors", len(g.German))
}

func TestGoldenIBANs(t *testing.T) {
	g := loadGolden(t)
	for _, v := range g.IBANs {
		iban := NewIBANUnchecked(v.IBAN)
		checkErr(t, v.IBAN+" validate", v.Valid, iban.Validate())
		if v.ValidBBAN != nil {
			checkErr(t, v.IBAN+" validate bban", *v.ValidBBAN, iban.Validate(WithBBANValidation()))
			strictErr := iban.Validate(WithStrictNationalChecksum())
			if v.Unverified != errors.Is(strictErr, ErrNationalChecksumNotVerified) {
				t.Errorf("%s: unverified national checksum: want %v, got %v", v.IBAN, v.Unverified, strictErr)
			}
		}
		if v.Valid.Err != "" {
			continue
		}
		num, _ := iban.Numeric()
		got := []any{iban.String(), iban.Formatted(), iban.BankCode(), iban.BranchCode(), iban.AccountCode(),
			iban.NationalChecksumDigits(), iban.InSEPAZone(), iban.IsAspirational(), num.String()}
		want := []any{v.Compact, v.Formatted, v.BankCode, v.BranchCode, v.AccountCode,
			v.National, v.InSEPAZone, v.Aspirational, v.Numeric}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: want %v, got %v", v.IBAN, want, got)
		}
	}
	t.Logf("%d IBAN vectors", len(g.IBANs))
}

func TestGoldenComponents(t *testing.T) {
	g := loadGolden(t)
	for _, v := range g.Components {
		values := Components{}
		for k, val := range v.Values {
			values[Component(k)] = val
		}
		bban, err := BBANFromComponents(v.Country, values)
		what := v.Country + " " + func() string { b, _ := json.Marshal(v.Values); return string(b) }()
		if checkErr(t, what, v.BBAN, err) {
			checkValue(t, what, v.BBAN, bban.String())
		}
	}
	t.Logf("%d component vectors", len(g.Components))
}

func TestGoldenBICs(t *testing.T) {
	g := loadGolden(t)
	for _, v := range g.BICs {
		bic := NewBICUnchecked(v.BIC)
		checkErr(t, v.BIC+" validate", v.Valid, bic.Validate())
		checkErr(t, v.BIC+" swift", v.SWIFT, bic.ValidateSWIFT())
		if v.Valid.Err != "" {
			continue
		}
		got := []string{bic.Formatted(), string(bic.Canonical()), bic.Type()}
		want := []string{v.Formatted, v.Canonical, v.Type}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s: want %q, got %q", v.BIC, want, got)
		}
	}
	t.Logf("%d BIC vectors", len(g.BICs))
}
