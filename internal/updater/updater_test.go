package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/hector-finance/bankdir/internal/regdata"
)

func init() { skipMinRecords = true }

func TestReadXLSX(t *testing.T) {
	data, err := os.ReadFile("testdata/sample.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	rows, err := ReadXLSX(data)
	if err != nil {
		t.Fatal(err)
	}
	want := map[[2]int]string{
		{0, 0}: "Title row", {2, 0}: "Bank code", {3, 0}: "001", {3, 1}: "GKCCBEBB", {3, 2}: "Belfius Bank",
		{4, 0}: "12345", {4, 2}: "ING België", {5, 0}: "1.5", {5, 1}: "", {5, 2}: "Rich text",
		{6, 4}: "TRUE", {7, 27}: "far",
	}
	for pos, v := range want {
		if got := Cell(rows[pos[0]], pos[1]); got != v {
			t.Errorf("cell %v: want %q, got %q", pos, v, got)
		}
	}
	if len(rows[1]) != 0 {
		t.Errorf("blank row: %q", rows[1])
	}
	if _, err := ReadXLSX([]byte{0xD0, 0xCF, 0x11, 0xE0, 0, 0}); !errors.Is(err, ErrLegacyExcel) {
		t.Errorf("legacy Excel: %v", err)
	}
}

func TestCharsets(t *testing.T) {
	if got := Latin1([]byte("M\xfcnchen")); got != "München" {
		t.Error(got)
	}
	// "Spółka" in CP852 and "Ljubljana d.d. – š" in CP1250.
	if got := CP852([]byte("Sp\xa2\x88ka")); got != "Spółka" {
		t.Error(got)
	}
	if got := CP1250([]byte("\x9a\x9e\x8a")); got != "šžŠ" {
		t.Error(got)
	}
	if got := UTF8([]byte("\xef\xbb\xbfAktör")); got != "Aktör" {
		t.Error(got)
	}
}

func TestHTML(t *testing.T) {
	page := `<html><body><!-- <a href="/hidden.xlsx">x</a> -->
	<a class="x" href="/files/BIC-lijst-NL.xlsx">BIC <b>list</b></a>
	<a href='https://other.example/a.csv' data-tracking-title="IBAN Registry (TXT)">TXT</a>
	<table><tr><th>Name</th><th>BIC</th><th>Code</th></tr>
	<tr><td>AS SEB Pank</td><td>EEUHEE2X</td><td>10</td></tr>
	<tr><td>Swedbank &amp; Co</td><td> HABAEE2X </td><td>22 / 17</td></tr></table></body></html>`
	links := Links(page, "https://www.betaalvereniging.nl/kennisbank/")
	if len(links) != 2 || links[0].Href != "https://www.betaalvereniging.nl/files/BIC-lijst-NL.xlsx" || links[0].Text != "BIC list" {
		t.Fatalf("links: %+v", links)
	}
	if !ibanTXTLink.MatchString(links[1].Tag) {
		t.Error("tag attributes not kept")
	}
	banks, err := parseEE(page)
	if err != nil {
		t.Fatal(err)
	}
	want := []Bank{bank("10", "EEUHEE2X", "AS SEB Pank"), bank("22", "HABAEE2X", "Swedbank & Co"), bank("17", "HABAEE2X", "Swedbank & Co")}
	if !reflect.DeepEqual(banks, want) {
		t.Errorf("EE: %+v", banks)
	}
}

func TestMerge(t *testing.T) {
	previous := []Bank{
		{Code: "001", BIC: "AAAABEBB", Name: "Old name", Primary: true},
		{Code: "002", BIC: "BBBBBEBB", Name: "Gone", Primary: true},
		{Code: "003", Name: "Closed earlier", Primary: true, Status: Closed},
		{Code: "004", BIC: "DDDDBEBB", Name: "Merged bank", Primary: true},
	}
	current := []Bank{
		{Code: "001", BIC: "AAAABEBB", Name: "New name", Primary: true},
		{Code: "004", BIC: "DDDDBEBB", Name: "kód užíván pro doběh plateb", Primary: true},
	}
	got, err := Merge(current, previous, czRunOff, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []Bank{
		{Code: "001", BIC: "AAAABEBB", Name: "New name", Primary: true},
		{Code: "004", BIC: "DDDDBEBB", Name: "Merged bank", Primary: true, Status: Merged},
		{Code: "002", BIC: "BBBBBEBB", Name: "Gone", Primary: true, Status: Delisted},
		{Code: "003", Name: "Closed earlier", Primary: true, Status: Closed},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Merge:\n got %+v\nwant %+v", got, want)
	}
	if _, err := Merge(nil, previous, nil, nil); err == nil {
		t.Error("an empty source must not retire the whole registry")
	}
	succ := Bank{Code: "100", BIC: "SUCCCHZZ", Name: "Successor", Primary: true}
	a := Alias(succ, "200", &Bank{Code: "200", BIC: "OLDBCHZZ", Name: "Old bank"})
	if a.Status != Merged || a.Successor != "100" || a.LegacyName != "Old bank" || a.LegacyBIC != "OLDBCHZZ" || a.Name != "Successor" {
		t.Errorf("Alias: %+v", a)
	}
}

func deLine(code, feature, name, short, bic, method, deletion, successor string) string {
	pad := func(s string, n int) string { return string([]rune(s + strings.Repeat(" ", n))[:n]) }
	return pad(code, 8) + feature + pad(name, 58) + pad("10115", 5) + pad("Berlin", 35) + pad(short, 27) +
		pad("", 5) + pad(bic, 11) + pad(method, 2) + pad("000001", 6) + "U" + deletion + pad(successor, 8)
}

func TestDE(t *testing.T) {
	raw := strings.Join([]string{
		deLine("10000001", "1", "Volksbank", "Volksbank", "GENODEF1AAA", "32", "0", "00000000"),
		deLine("10000002", "1", "Volksbank Alt -alt-", "Volksbank Alt", "GENODEF1BBB", "06", "1", "10000001"),
		deLine("10000002", "2", "Volksbank Alt -alt- Gf", "Volksbank Alt", "GENODEF1BBC", "06", "1", "10000001"),
		deLine("10000005", "1", "Raiffeisenbank -alt-", "Raiffeisenbank", "GENODEF1EEE", "06", "0", "00000000"),
		deLine("10000006", "2", "Filiale ohne BIC", "Filiale", "", "06", "0", "00000000"),
		deLine("10000007", "1", "Münchner Bank", "Münchner", "GENODEF1M01", "00", "0", "00000000"),
	}, "\r\n") + "\r\n"
	records := parseDE(raw)
	if len(records) != 6 || records[5]["name"] != "Münchner Bank" || records[5]["bic"] != "GENODEF1M01" {
		t.Fatalf("parse: %v", records[5])
	}
	previous := []Bank{
		{Code: "10000003", Name: "Sparkasse  -alt-", Short: "Sparkasse-alt", BIC: "SPKADEFFXXX", Primary: true, Checksum: "09"},
		{Code: "10000004", Name: "Old Bank", BIC: "OLDBDEFFXXX", Primary: true},
		{Code: "10000008", Name: "Volksbank", BIC: "GENODEF1AAA", Checksum: "32", Status: Merged, Successor: "10000001", LegacyName: "Volksbank Mitte", LegacyBIC: "GENODEF1MMM"},
	}
	got := map[string]Bank{}
	for _, b := range processDE(records, previous, t.Logf) {
		got[b.Code] = b
	}
	// A code announced for deletion with a successor becomes an alias of its head office.
	want := Bank{Code: "10000002", Name: "Volksbank", Short: "Volksbank", BIC: "GENODEF1AAA", Checksum: "06",
		Status: Merged, Successor: "10000001", LegacyName: "Volksbank Alt", LegacyBIC: "GENODEF1BBB"}
	if got["10000002"] != want {
		t.Errorf("alias:\n got %+v\nwant %+v", got["10000002"], want)
	}
	// Active codes keep the name the Bundesbank lists them with.
	if got["10000005"].Name != "Raiffeisenbank -alt-" {
		t.Errorf("active name changed: %+v", got["10000005"])
	}
	// Deleted codes are kept if their checksum method is known, without the "-alt-" suffix.
	if b := got["10000003"]; b.Status != Delisted || b.Name != "Sparkasse" || b.Short != "Sparkasse" {
		t.Errorf("retired: %+v", b)
	}
	if _, ok := got["10000004"]; ok {
		t.Error("a deleted code without checksum method must be dropped")
	}
	if _, ok := got["10000006"]; ok {
		t.Error("records without BIC must be skipped")
	}
	// Aliases of the previous registry keep their legacy data.
	if b := got["10000008"]; b.LegacyName != "Volksbank Mitte" || b.Checksum != "32" || b.Status != Merged {
		t.Errorf("carried alias: %+v", b)
	}
}

// TestDERoundTrip rebuilds a Bundesbank file from the current German registry and checks
// that the updater reproduces the registry.
func TestDERoundTrip(t *testing.T) {
	var f regdata.BankFile
	if err := ReadJSON("../../data/banks/de.json", &f); err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, b := range f.Banks {
		if b.BankStatus() != Active {
			continue
		}
		feature := "2"
		if b.Primary {
			feature = "1"
		}
		lines = append(lines, deLine(b.Code, feature, b.Name, b.ShortName(), b.BIC, b.Checksum, "0", "00000000"))
	}
	got := processDE(parseDE(strings.Join(lines, "\n")), f.Banks, func(string, ...any) {})
	want := append([]Bank(nil), f.Banks...)
	for i := range want {
		// A legacy name that is the same as the successor's current name is redundant and
		// dropped when the alias is refreshed.
		if want[i].LegacyName == want[i].Name {
			want[i].LegacyName = ""
		}
	}
	for i := range got {
		got[i].Normalize()
	}
	sortBanks(want)
	if len(got) != len(want) {
		t.Fatalf("want %d banks, got %d", len(want), len(got))
	}
	diffs := 0
	for i := range want {
		if got[i] != want[i] {
			diffs++
			if diffs <= 5 {
				t.Errorf("bank %d:\n got %+v\nwant %+v", i, got[i], want[i])
			}
		}
	}
	if diffs > 0 {
		t.Errorf("%d of %d banks differ", diffs, len(want))
	}
}

func TestSCL(t *testing.T) {
	raw := "Gueltig ab / valid from 02.11.2026;;;;;;\r\n" +
		"BIC;Name;SERVICE SCT;SERVICE COR;SERVICE COR1;SERVICE B2B;SERVICE SCC\r\n" +
		"AABAFI22;BANK OF ALAND PLC;1;0;1;0;0\r\n" +
		"ABRNIE21;PEOPLE FIRST CREDIT UNION;1;1;0;0;0\r\n" +
		"ABRNIE21XYZ;PEOPLE FIRST CREDIT UNION BRANCH;1;0;0;0;0\r\n" +
		"ABRNIE20;PEOPLE FIRST TEST;1;0;0;0;0\r\n" +
		"SPBAATWWXXX;SPARDA-BANK AUSTRIA;1;0;0;0;0\r\n" +
		"SPBAATWW;SPARDA-BANK AUSTRIA;1;1;0;1;0\r\n"
	dir, err := parseSCL(raw)
	if err != nil {
		t.Fatal(err)
	}
	// COR1 was merged into COR; both forms of a BIC are the same BIC.
	if e := dir["AABAFI22"]; !reflect.DeepEqual(e.Schemes, []string{"COR", "SCT"}) {
		t.Errorf("AABAFI22: %+v", e)
	}
	if e := dir["SPBAATWW"]; !reflect.DeepEqual(e.Schemes, []string{"B2B", "COR", "SCT"}) {
		t.Errorf("SPBAATWW: %+v", e)
	}
	if _, ok := dir["SPBAATWWXXX"]; ok {
		t.Error("XXX form kept")
	}
	ie := sclBankRegistry(dir, "IE")
	want := []Bank{
		{Code: "ABRN", BIC: "ABRNIE20", Name: "PEOPLE FIRST TEST"},
		{Code: "ABRN", BIC: "ABRNIE21", Name: "PEOPLE FIRST CREDIT UNION", Primary: true},
		{Code: "ABRN", BIC: "ABRNIE21XYZ", Name: "PEOPLE FIRST CREDIT UNION BRANCH"},
	}
	if !reflect.DeepEqual(ie, want) {
		t.Errorf("IE: %+v", ie)
	}
}

func TestGLEIF(t *testing.T) {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create("bic-lei-20261127.csv")
	fmt.Fprint(w, "\ufeffLEI,BIC\r\n213800AAAAAAAAAAAA01,PAYRGB21XXX\r\n213800AAAAAAAAAAAA01,PAYRGB2LXXX\r\n"+
		"213800BBBBBBBBBBBB02,BARCGB22XXX\r\n213800BBBBBBBBBBBB02,BARCGB22ABC\r\n213800CCCCCCCCCCCC03,OLDBGB21XXX\r\n")
	zw.Close()
	mapping, err := parseGLEIFMapping(buf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	entities := map[string]gleifEntity{
		"213800AAAAAAAAAAAA01": {Name: "Payrnet Ltd", Status: "ACTIVE"},
		"213800BBBBBBBBBBBB02": {Name: "Barclays Bank PLC", Status: "ACTIVE"},
		"213800CCCCCCCCCCCC03": {Name: "Old Bank", Status: "INACTIVE"},
	}
	got := gleifRegistry(mapping, entities, "GB")
	want := []Bank{
		{Code: "BARC", BIC: "BARCGB22XXX", Name: "Barclays Bank PLC", Primary: true},
		// Of several BICs, the single one with the best location code is the primary one.
		{Code: "PAYR", BIC: "PAYRGB21XXX", Name: "Payrnet Ltd"},
		{Code: "PAYR", BIC: "PAYRGB2LXXX", Name: "Payrnet Ltd", Primary: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GB:\n got %+v\nwant %+v", got, want)
	}
}

func TestIBANRegistry(t *testing.T) {
	rows := [][]string{
		{"Name of country", "Germany", "Finland"},
		{"IBAN prefix country code (ISO 3166)", "DE", "FI"},
		{"Country code includes other countries/territories", "N/A", "AX"},
		{"SEPA country", "Yes", "Yes"},
		{"BBAN structure", "8!n10!n", "3!n11!n"},
		{"BBAN length", "18", "14"},
		{"Bank identifier position within the BBAN", "1-8", "1-3"},
		{"Branch identifier position within the BBAN", "N/A", ""},
		{"IBAN structure", "DE2!n8!n10!n", "FI2!n3!n11!n"},
		{"IBAN length", "22", "18"},
	}
	var lines []string
	for _, r := range rows {
		lines = append(lines, strings.Join(r, "\t"))
	}
	_, err := ParseIBANRegistry(strings.Join(lines, "\r\n"))
	if err == nil {
		t.Fatal("a registry with 2 countries must be rejected")
	}
	skipCountries := func() {
		for i := 0; i < 60; i++ {
			for j := range rows {
				rows[j] = append(rows[j], rows[j][1])
			}
		}
	}
	skipCountries()
	lines = nil
	for _, r := range rows {
		lines = append(lines, strings.Join(r, "\t"))
	}
	specs, err := ParseIBANRegistry(strings.Join(lines, "\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	var existing map[string]regdata.IBANSpec
	if err := ReadJSON("../../data/iban.json", &existing); err != nil {
		t.Fatal(err)
	}
	for _, c := range []string{"DE", "FI", "AX"} {
		got, _ := json.Marshal(specs[c])
		want, _ := json.Marshal(existing[c])
		if string(got) != string(want) {
			t.Errorf("%s:\n got %s\nwant %s", c, got, want)
		}
	}
}

func TestParsers(t *testing.T) {
	at := [][]string{{"Stand"}, {}, {"Kennzeichen", "Bankleitzahl", "Institutsart", "Bankenname", "SWIFT-Code"},
		{"x", "100", "KI", "Oesterreichische Nationalbank", "NABAATWWXXX"},
		{"x", "12000", "ZW", "UniCredit Filiale", "BKAUATWW"}, {"x", "15000", "KI", "Ohne BIC", ""}}
	if got, _ := checkedAT(at); len(got) != 2 || got[0].Code != "00100" || !got[0].Primary || got[1].Primary {
		t.Errorf("AT: %+v", got)
	}
	be := [][]string{{"title"}, {"T_Identification_Number", "Biccode", "T_Institutions_Dutch", "T_Institutions_French"},
		{"000", "BPOTBEB1", "bpost bank", ""}, {"001", "GKCC BE BB", "", "Belfius Banque"},
		{"002", "VRIJ", "VRIJ", ""}, {"7", "NAV", "x", ""}, {"102", "N/A", "U.C.V.", ""}}
	if got, _ := parseBE(be); len(got) != 3 || got[1].Name != "Belfius Banque" || got[1].BIC != "GKCCBEBB" ||
		got[2].Code != "102" || got[2].BIC != "" {
		t.Errorf("BE: %+v", got)
	}
	ge := `<script id="__NEXT_DATA__" type="application/json">{"props":{"initialProps":{"pageProps":{"dataset":[["Name","BIC","Code"],["TBC Bank","TBCBGE22","tb"],["X","",""]]}}}}</script>`
	if got, _ := parseGE(ge); len(got) != 1 || got[0].Code != "TB" || got[0].BIC != "TBCBGE22" {
		t.Errorf("GE: %+v", got)
	}
	hu := [][]string{{"Kód", "BIC", "Név"}, {"1170000", "OTPVHUHB", "OTP Bank"}, {"1170013", "OTPVHUHB", "OTP Bank fiók"}, {"1040000", "OKHBHUHB", "K&H"}}
	if got, _ := parseHU(hu); len(got) != 2 || got[0].Code != "117" || got[1].Code != "104" {
		t.Errorf("HU: %+v", got)
	}
	nl := [][]string{{"BIC-lijst"}, {"BIC", "Identifier", "Naam"}, {"ABNANL2A", "ABNA", "ABN AMRO"}, {"note", "", ""}}
	if got, _ := parseNL(nl); len(got) != 1 || got[0].Code != "ABNA" {
		t.Errorf("NL: %+v", got)
	}
	lv := [][]string{{"", "Name", "", "BIC"}, {"1", "Swedbank", "", "HABALV22"}}
	if got, _ := parseLV(lv); len(got) != 1 || got[0].Code != "HABA" {
		t.Errorf("LV: %+v", got)
	}
	if _, err := parseLV([][]string{{"1", "x", "", "HABAEE22"}}); err == nil {
		t.Error("LV: foreign BIC accepted")
	}
	pl := make([]string, 20)
	pl[1], pl[4], pl[19] = "Narodowy Bank Polski", "10100000", "nbpl pl pw"
	plBad := append([]string(nil), pl...)
	plBad[19] = "POLUPLPR"
	if got, _ := parsePL([][]string{pl, plBad}); len(got) != 2 || got[0].BIC != "NBPLPLPW" || got[1].BIC != "POLUPLPRXXX" {
		t.Errorf("PL: %+v", got)
	}
	se, _ := seCSVRows([]byte("\ufeffClearing;Aktör;BIC;IBAN ID\n1100;Nordea;NDEASESS;300\n1200;Nordea;NDEASESS;300\n9020;SEB;ESSESESS;902\n9021;SEB Pension;ESSESESX;902\n"))
	if got, _ := parseSE(se); len(got) != 3 || !got[0].Primary || got[1].Code != "902" || !got[1].Primary || got[2].Primary {
		t.Errorf("SE: %+v", got)
	}
	sk := [][]string{{"Prevodník"}, {"Kód", "Názov", "BIC"}, {"200", "Všeobecná úverová banka", "SUBASKBX"}, {"0900", "Slovenská sporiteľňa", "GIBASKBX"}, {"9999", "Invalid", "BAD"}}
	if got, _ := parseSK(sk); len(got) != 2 || got[0].Code != "0200" {
		t.Errorf("SK: %+v", got)
	}
	ua := []uaBranch{
		{MFO: float64(300001), GLMFO: float64(300001), TYP: float64(0), FullName: "Національний банк", ShortName: "НБУ", NStanGol: uaNormal, NStan: uaNormal},
		{MFO: float64(322001), GLMFO: float64(322001), TYP: float64(1), FullName: "Відділення", ShortName: "Відд", NStanGol: uaNormal, NStan: uaNormal},
		{MFO: float64(380000), GLMFO: float64(380000), TYP: float64(0), FullName: "Банк у ліквідації", ShortName: "БЛ", NStanGol: uaLiquidate},
	}
	parents := []uaBranch{{GLMFO: float64(322001), NameE: "JSC Universal Bank (скорочена назва - Universal Bank)"}}
	if got, _ := parseUA(parents, ua); len(got) != 3 || got[1].Short != "Universal Bank" || got[2].Status != Closed || !got[0].Primary || got[1].Primary {
		t.Errorf("UA: %+v", got)
	}
	lt := []byte(`<?xml version="1.0" encoding="utf-8"?><participants><participant><BIC>CBVILT2X</BIC><NAME>Lietuvos bankas</NAME>
		<branches><branch><FICODE>10100</FICODE><NAME>Lietuvos bankas</NAME></branch><branch><FICODE>10101</FICODE><NAME>Filialas</NAME></branch></branches></participant></participants>`)
	if got, err := parseLT(lt); err != nil || len(got) != 2 || !got[0].Primary || got[1].Primary || got[1].Short != "Lietuvos bankas" {
		t.Errorf("LT: %+v %v", got, err)
	}
	six := []sixEntry{
		{EntryType: "BankMaster", Country: "CH", Name: "UBS Switzerland AG", Town: "Zürich", IID: float64(230), IIDType: "HEADQUARTERS", BIC: "UBSWCHZH80A"},
		{EntryType: "BankMaster", Country: "LI", Name: "LGT Bank", IID: float64(8800), IIDType: "HEADQUARTERS", BIC: "BLFLLI2X"},
		{EntryType: "BankMasterConcatenated", IID: float64(8440), NewIID: float64(230)},
	}
	got, _ := processCH(six, []Bank{{Code: "08440", Name: "Credit Suisse", BIC: "CRESCHZZ80A"}})
	if len(got) != 2 || got[0].Code != "00230" || got[0].Name != "UBS Switzerland AG - Zürich" || got[1].Status != Merged ||
		got[1].Successor != "00230" || got[1].LegacyName != "Credit Suisse" {
		t.Errorf("CH: %+v", got)
	}
}

func TestSI(t *testing.T) {
	rows := [][]string{{"Oznaka", "Naziv", "", "", "", "BIC"}, {"04001", "OTP banka d.d.", "", "", "", "KBMASI2X"}, {"19100", "Delavska hranilnica", "", "", "", "HDELSI22"}}
	previous := []Bank{{Code: "03100", Name: "SKB banka", BIC: ""}, {Code: "18000", Name: "Other"}}
	got, err := processSI(rows, previous)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 3 || got[2].Code != "03100" || got[2].Status != Merged || got[2].LegacyBIC != "SKBASI2X" || got[2].Name != "OTP banka d.d." {
		t.Errorf("SI: %+v", got)
	}
}

func TestHRSeveralBICs(t *testing.T) {
	rows := make([][]string, 4)
	for i := 0; i < 15; i++ {
		rows = append(rows, []string{"", fmt.Sprintf("Bank %d", i), fmt.Sprintf("24%05d", i), "AAAAHR2X"})
	}
	rows = append(rows, []string{"", "HRVATSKA POŠTANSKA BANKA d.d. Zagreb", "2390001", "HPBZ HR 2X\r\nCROA HR 2X"})
	got, err := parseHR(rows)
	if err != nil {
		t.Fatal(err)
	}
	if last := got[len(got)-1]; last.Code != "2390001" || last.BIC != "HPBZHR2X" {
		t.Errorf("HR: %+v", last)
	}
}

func TestITSplitBankName(t *testing.T) {
	cases := []struct{ in, name, short string }{
		{"CASSA DI RISPARMIO DI FERMO S.P.A. (IN FORMA ABBREVIATA CARIFERMO S.P.A.)", "CASSA DI RISPARMIO DI FERMO S.P.A.", "CARIFERMO S.P.A."},
		{"CAIXABANK S.A", "CAIXABANK S.A", ""},
		{"BANCA NAZIONALE DEL LAVORO S.P.A. (IN FORMA CONTRATTA BNL S.P.A.)", "BANCA NAZIONALE DEL LAVORO S.P.A.", "BNL S.P.A."},
		{"IBL ISTITUTO BANCARIO DEL LAVORO S.P.A. (IN FORMA ABBREVIATA IBL BANCA)", "IBL ISTITUTO BANCARIO DEL LAVORO S.P.A.", "IBL BANCA"},
		{"BANCA VALSABBINA SOCIETA' COOPERATIVA PER AZIONI (IN BREVE LA VALSABBINA)", "BANCA VALSABBINA SOCIETA' COOPERATIVA PER AZIONI", "LA VALSABBINA"},
		{"BANCO DI BRESCIA SAN PAOLO CAB SOCIETA' PER AZIONI (ABBR. BANCO DI BRESCIA S.P.A.)", "BANCO DI BRESCIA SAN PAOLO CAB SOCIETA' PER AZIONI", "BANCO DI BRESCIA S.P.A."},
		{"BANCA DI CIVIDALE SOCIETA' PER AZIONI O IN FORMA ABBREVIATA CIVIBANK S.P.A.", "BANCA DI CIVIDALE SOCIETA' PER AZIONI", "CIVIBANK S.P.A."},
		{"MEDIOCREDITO TRENTINO-ALTO ADIGE - S.P.A. (IN LINGUA TEDESCAINVESTITIONSBANK TRENTINO-SUDTIROL - A.G.)", "MEDIOCREDITO TRENTINO-ALTO ADIGE - S.P.A.", ""},
		{"BANCA POPOLARE DELL'ETRURIA E DEL LAZIO - SOCIETA' COOPERATIVA (IN BREVE BANCAETRURIA SOCIETA' COOPERATIVA)", "BANCA POPOLARE DELL'ETRURIA E DEL LAZIO - SOCIETA' COOPERATIVA", "BANCAETRURIA SOCIETA' COOPERATIVA"},
		{"CASSA DI RISPARMIO DI ASTI S.P.A. (IN FORMA ABBREVIATA BANCA C.R. ASTI S.P.A.), Filiale di Treviso", "CASSA DI RISPARMIO DI ASTI S.P.A.", "BANCA C.R. ASTI S.P.A."},
		{"BANCA PICCOLO CREDITO VALTELLINESE, SOCIETA' COOPERATIVA (OVVERO CREDITO VALTELLINESE S.C. O SOLO CREDITO VALTELLINESE)", "BANCA PICCOLO CREDITO VALTELLINESE, SOCIETA' COOPERATIVA", "CREDITO VALTELLINESE S.C."},
		{"BANK OF CHINA LIMITED - FILIALE DI MILANO O IN FORMA ABBREVIATA BANK OF CHINA", "BANK OF CHINA LIMITED - FILIALE DI MILANO", "BANK OF CHINA"},
		{"BANCA IFIS S.P.A. (OVVERO IFIS BANCA S.P.A. O IN FORMA ABBREVIATA IFIS S.P.A.)", "BANCA IFIS S.P.A.", "IFIS S.P.A."},
		{"BANCA DI CREDITO COOPERATIVO - BANCA DI SIRACUSA IN SIGLA BCC BANCA DI SIRACUSA - SOCIETA' COOPERATIVA", "BANCA DI CREDITO COOPERATIVO - BANCA DI SIRACUSA", "BCC BANCA DI SIRACUSA - SOCIETA' COOPERATIVA"},
	}
	for _, c := range cases {
		name, short := itSplitBankName(c.in)
		if name != c.name || short != c.short {
			t.Errorf("%s:\n got %q / %q\nwant %q / %q", c.in, name, short, c.name, c.short)
		}
	}
}

func TestIT(t *testing.T) {
	active := map[string]itRecord{
		"03069": {"abiCode": float64(3069), "name": "INTESA SANPAOLO S.P.A.", "taxCode": "00799960158"},
		"02008": {"abiCode": float64(2008), "name": "UNICREDIT S.P.A.", "taxCode": "00348170101"},
	}
	last := map[string]itRecord{
		"05696": {"abiCode": float64(5696), "name": "BANCA POPOLARE DI SONDRIO", "taxCode": "1"},
		"03135": {"abiCode": float64(3135), "name": "UNICREDITO ITALIANO", "taxCode": "00348170101"},
		"09999": {"abiCode": float64(9999), "name": "CLOSED BANK", "taxCode": "2"},
	}
	ceased := map[string]itCeased{
		"05696": {"BANCA POPOLARE DI SONDRIO", Merged, "03069"},
		"03135": {"UNICREDITO ITALIANO", Delisted, ""},
		"09999": {"CLOSED BANK", Closed, ""},
	}
	got := processIT(active, last, ceased, map[string][]string{"799960158": {"BCITITMMXXX", "BCITITM1"}},
		[]Bank{{Code: "09999", BIC: "CLOSITMM"}}, t.Logf)
	by := map[string]Bank{}
	for _, b := range got {
		by[b.Code] = b
	}
	if b := by["03069"]; b.BIC != "BCITITMM" {
		t.Errorf("GLEIF BIC: %+v", b)
	}
	if b := by["05696"]; b.Status != Merged || b.Name != "INTESA SANPAOLO S.P.A." || b.LegacyName != "BANCA POPOLARE DI SONDRIO" || b.BIC != "BCITITMM" {
		t.Errorf("merged: %+v", b)
	}
	// The tax code identifies the legal entity that continued under a new code.
	if b := by["03135"]; b.Status != Merged || b.Successor != "02008" {
		t.Errorf("tax code: %+v", b)
	}
	if b := by["09999"]; b.Status != Closed || b.BIC != "CLOSITMM" {
		t.Errorf("closed: %+v", b)
	}
}

func TestES(t *testing.T) {
	if got := esBankCodes("BAJA POR FUSION POR ABSORCION POR 2100 EL 19/07/2010 (12345) 2038."); !reflect.DeepEqual(got, []string{"2100"}) {
		t.Errorf("codes: %v", got)
	}
	cases := []struct {
		rec            map[string]string
		status, succes string
	}{
		{map[string]string{"bank_code": "2038", "change": "BAJA POR FUSION POR ABSORCION", "description": "ABSORBIDA POR 2100"}, Merged, "2100"},
		{map[string]string{"bank_code": "2100", "change": "BAJA DE 2038 POR FUSION", "description": "ABSORCION DE 2038 Y 2100"}, Active, ""},
		{map[string]string{"bank_code": "0001", "change": "BAJA POR VARIOS MOTIVOS"}, Delisted, ""},
		{map[string]string{"bank_code": "0002", "change": "BAJA POR RENUNCIA"}, Closed, ""},
	}
	for _, c := range cases {
		if s, succ := esDeregistration(c.rec); s != c.status || succ != c.succes {
			t.Errorf("%v: got %s %s", c.rec, s, succ)
		}
	}
	page := `<div class="about-content-text"><table><tr><td>Código de entidad (código de banco)</td><td>2038</td></tr>
		<tr><td>Código BIC Banco (Codigo SWIFT)</td><td>CAHMESMMXXX</td></tr><tr><td>Denominación legal del Banco</td><td>BANKIA, S.A.</td></tr>
		<tr><td>Descripción de Cambio</td><td>BAJA POR FUSION</td></tr><tr><td>Descripción</td><td>ABSORBIDA POR 2100</td></tr></table></div>`
	e := esEntry(esRecord(page))
	entries := esResolveSuccessors(esCorrect([]Bank{e, {Code: "2100", Name: "CAIXABANK, S.A.", BIC: "CAIXESBBXXX", Primary: true}}, t.Logf))
	if b := entries[0]; b.Status != Merged || b.Name != "CAIXABANK, S.A." || b.LegacyName != "BANKIA, S.A." || b.BIC != "CAIXESBBXXX" {
		t.Errorf("resolved: %+v", b)
	}
}

func TestFR(t *testing.T) {
	if got := frNormalize("Société Générale S.A."); got != "GENERALE" {
		t.Errorf("normalize: %q", got)
	}
	if got := frNormalize("BNP Paribas SA"); got != "BNP PARIBAS" {
		t.Errorf("normalize: %q", got)
	}
	var entities []regafiEntity
	err := json.Unmarshal([]byte(`[
		{"id_referentiel": 1, "categorie": ["Banque"], "cib": "[{\"code\": \"30004\"}]", "lei": "R0MUWSFPU8MPRO8K5P83", "denomination": "BNP PARIBAS", "nom_commerciaux": null, "sigle": null, "pays": "FRANCE"},
		{"id_referentiel": 2, "categorie": ["Compagnie financière holding"], "cib": "[{\"code\": \"11111\"}]", "lei": null, "denomination": "HOLDING", "pays": "FRANCE"},
		{"id_referentiel": 3, "categorie": ["Banque"], "cib": "[{\"code\": \"12739\"}]", "lei": null, "denomination": "Banque Populaire Méditerranée", "nom_commerciaux": "{\"BPMED\": 1}", "sigle": "", "pays": "MONACO"}
	]`), &entities)
	if err != nil {
		t.Fatal(err)
	}
	codes, _ := frBankCodes(entities)
	if len(codes) != 2 || codes["11111"] != nil {
		t.Fatalf("holdings must be skipped: %v", codes)
	}
	scl := map[string]sclEntry{"BNPAFRPP": {Name: "BNP PARIBAS"}, "CCBPFRPPNCE": {Name: "BANQUE POPULAIRE MEDITERRANEE"}}
	sel := newFRSelector(entities, map[string][]string{"R0MUWSFPU8MPRO8K5P83": {"BNPAFRPP", "BNPAFRPPPXV", "BNPAGB22"}}, scl, map[string]string{})
	if bic, src := sel.selectBIC("30004", codes["30004"]); bic != "BNPAFRPP" || src != "SCL directory" {
		t.Errorf("reachable: %s %s", bic, src)
	}
	// Matched by name, since the entity has no LEI.
	if bic, src := sel.selectBIC("12739", codes["12739"]); bic != "CCBPFRPPNCE" || src != "name" {
		t.Errorf("by name: %s %s", bic, src)
	}
}

// TestUpdateRevertsProblems checks that a source whose changes fail the sanity checks is
// reverted, and kept with Force.
func TestUpdateRevertsProblems(t *testing.T) {
	root := t.TempDir()
	var old []Bank
	for i := 0; i < 100; i++ {
		old = append(old, Bank{Code: fmt.Sprintf("%03d", i), Name: "Bank", Primary: true})
	}
	write := func(banks []Bank) {
		data, _ := regdata.EncodeBankFile(&regdata.BankFile{Country: "ZZ", Source: "test", Banks: banks})
		if err := regdata.WriteFile(filepath.Join(root, "data", "banks", "zz.json"), data); err != nil {
			t.Fatal(err)
		}
	}
	write(old)
	before, _ := os.ReadFile(filepath.Join(root, "data", "banks", "zz.json"))
	register(&Source{Name: "test-incomplete", Run: func(ctx context.Context, r *Run) error {
		// A source that suddenly lists only half of the banks.
		return r.mergeAndWrite("ZZ", "test", old[:50], nil)
	}})
	defer delete(sources, "test-incomplete")

	results, err := Update(context.Background(), Options{Root: root, Sources: []string{"test-incomplete"}})
	if err != nil {
		t.Fatal(err)
	}
	if results[0].Err == nil || results[0].Kept {
		t.Fatalf("problems not detected: %+v", results[0])
	}
	if after, _ := os.ReadFile(filepath.Join(root, "data", "banks", "zz.json")); !bytes.Equal(before, after) {
		t.Error("file not restored")
	}
	if md := Markdown(results); !strings.Contains(md, "50 of 100 active bank codes were retired") {
		t.Errorf("markdown: %s", md)
	}
	results, _ = Update(context.Background(), Options{Root: root, Sources: []string{"test-incomplete"}, Force: true})
	if !results[0].Kept {
		t.Errorf("not kept with Force: %+v", results[0])
	}
	if _, err := Update(context.Background(), Options{Root: root, Sources: []string{"nope"}}); err == nil {
		t.Error("unknown source accepted")
	}
}

// TestCheck checks that Options.Check reports the changes of a source without writing
// them.
func TestCheck(t *testing.T) {
	root := t.TempDir()
	banks := []Bank{{Code: "001", Name: "Bank", Primary: true}}
	data, _ := regdata.EncodeBankFile(&regdata.BankFile{Country: "ZZ", Source: "test", Banks: banks})
	path := filepath.Join(root, "data", "banks", "zz.json")
	if err := regdata.WriteFile(path, data); err != nil {
		t.Fatal(err)
	}
	var next []Bank
	register(&Source{Name: "test-check", Run: func(ctx context.Context, r *Run) error {
		return r.mergeAndWrite("ZZ", "test", next, nil)
	}})
	defer delete(sources, "test-check")

	check := func() Result {
		t.Helper()
		results, err := Update(context.Background(), Options{Root: root, Sources: []string{"test-check"}, Check: true})
		if err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); !bytes.Equal(got, data) {
			t.Fatal("Check changed the data")
		}
		return results[0]
	}

	next = banks
	if r := check(); r.Err != nil || r.Changed() {
		t.Errorf("in sync reported as %+v", r)
	}
	next = append(append([]Bank(nil), banks...), Bank{Code: "002", Name: "New bank", Primary: true})
	r := check()
	if r.Err != nil || !r.Changed() {
		t.Errorf("out of sync reported as %+v", r)
	}
	if md := CheckMarkdown([]Result{r}); !strings.Contains(md, "out of sync") || !strings.Contains(md, "002") {
		t.Errorf("markdown: %s", md)
	}
}
