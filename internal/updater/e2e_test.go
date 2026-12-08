package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/hector-finance/bankdir/internal/regdata"
)

// fakeNet serves fixtures by URL.
type fakeNet map[string]fakeResponse

type fakeResponse struct {
	body        []byte
	contentType string
}

func (f fakeNet) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, ok := f[req.URL.String()]
	status := 200
	if !ok {
		status, resp = 404, fakeResponse{body: []byte("not found: " + req.URL.String())}
	}
	h := http.Header{}
	if resp.contentType != "" {
		h.Set("Content-Type", resp.contentType)
	}
	return &http.Response{StatusCode: status, Header: h, Body: io.NopCloser(bytes.NewReader(resp.body)), Request: req}, nil
}

func page(s string) fakeResponse { return fakeResponse{body: []byte(s), contentType: "text/html"} }

func zipCSV(name, content string) []byte {
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, _ := zw.Create(name)
	fmt.Fprint(w, content)
	zw.Close()
	return buf.Bytes()
}

func TestEndToEnd(t *testing.T) {
	xlsx, err := os.ReadFile("testdata/sample.xlsx")
	if err != nil {
		t.Fatal(err)
	}
	de := deLine("10000000", "1", "Bundesbank", "BBk Berlin", "MARKDEF1100", "09", "0", "00000000") + "\r\n" +
		deLine("37040044", "1", "Commerzbank", "Commerzbank Köln", "COBADEFFXXX", "13", "0", "00000000") + "\r\n"
	latin1 := func(s string) []byte {
		var b []byte
		for _, r := range s {
			b = append(b, byte(r))
		}
		return b
	}
	gleifFiles := `{"data":[{"attributes":{"uploadedAt":"2026-11-27T00:00:00Z","valid":true,"downloadLink":"https://mapping.gleif.org/file.zip"}}]}`
	records := `{"data":[{"id":"LEI00000000000000001","attributes":{"entity":{"legalName":{"name":"Barclays Bank PLC"},"status":"ACTIVE","legalAddress":{"city":"London","country":"GB"}}}}]}`
	net := fakeNet{
		deURL: page(`<a href="/de/download-bankleitzahlen-602592">Download</a>`),
		"https://www.bundesbank.de/de/download-bankleitzahlen-602592":      page(`<a href="/resource/blob/blz-aktuell-txt-data.txt">TXT</a>`),
		"https://www.bundesbank.de/resource/blob/blz-aktuell-txt-data.txt": {body: latin1(de)},
		sclURL: {body: []byte("Gueltig ab 02.11.2026;;;;;;\nBIC;Name;SERVICE SCT;SERVICE COR;SERVICE COR1;SERVICE B2B;SERVICE SCC\n" +
			"AIBKIE2D;AIB;1;1;0;1;0\nBOFIIE2D;BANK OF IRELAND;1;1;0;0;0\nVALLMTMT;BANK OF VALLETTA;1;0;0;0;0\nMARKDEFF;BUNDESBANK;1;1;0;1;1\n")},
		fiURL: page(`<a href="/media/monetary_institution_codes_in_excel_format-26032026.xlsx">Excel</a>`),
		"https://www.finanssiala.fi/media/monetary_institution_codes_in_excel_format-26032026.xlsx": {body: xlsx},
		czURL:                                {body: []byte("KÓD PENĚŽNÍHO ÚSTAVU;NÁZEV PENĚŽNÍHO ÚSTAVU;SWIFT\n0100;Komerční banka, a.s.;KOMBCZPP\n0300;kód užíván pro doběh plateb ve prospěch ČSOB;CEKOCZPP\n")},
		gleifMappingURL:                      {body: []byte(gleifFiles)},
		"https://mapping.gleif.org/file.zip": {body: zipCSV("bic-lei.csv", "LEI,BIC\nLEI00000000000000001,BARCGB22XXX\n")},
		gleifRecordsURL + "?filter%5Blei%5D=LEI00000000000000001&page%5Bsize%5D=200": {body: []byte(records)},
		countriesURL:                           {body: []byte(`{"3166-1":[{"alpha_2":"DE","name":"Germany"},{"alpha_2":"FR","name":"France"}]}`)},
		skURL:                                  page(`<a href="/dokument/abc/stiahnut">PDF</a><a href="/dokument/def/stiahnut">CSV</a>`),
		"https://nbs.sk/dokument/abc/stiahnut": {body: []byte("%PDF"), contentType: "application/pdf"},
		"https://nbs.sk/dokument/def/stiahnut": {body: []byte("Prevodn\xedk\n0200;V\x9aeobecn\xe1 \xfaverov\xe1 banka;SUBASKBX\n"), contentType: "text/csv; charset=windows-1250"},
	}
	testTransport = net
	defer func() { testTransport = nil }()

	root := t.TempDir()
	// The Czech code 0300 is in run-off, so its previous entry is kept as merged.
	prev, _ := regdata.EncodeBankFile(&regdata.BankFile{Country: "CZ", Source: "cnb", Banks: []Bank{{Code: "0300", BIC: "CEKOCZPP", Name: "Československá obchodní banka", Primary: true}}})
	if err := regdata.WriteFile(filepath.Join(root, "data", "banks", "cz.json"), prev); err != nil {
		t.Fatal(err)
	}
	results, err := Update(context.Background(), Options{Root: root, Sources: []string{"de", "scl", "fi", "cz", "gb", "gleif", "countries", "sk"}, Logf: t.Logf})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		// The sample spreadsheet doesn't have the Finnish layout: its header row is read as
		// a bank with the BIC "BIC", which the sanity checks reject.
		if r.Source == "fi" {
			if r.Err == nil || r.Kept {
				t.Errorf("fi: invalid entries not rejected: %+v", r)
			}
			continue
		}
		if r.Err != nil {
			t.Errorf("%s: %v", r.Source, r.Err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "data", "banks", "fi.json")); !os.IsNotExist(err) {
		t.Error("the rejected Finnish registry was written")
	}
	read := func(path string) string {
		data, err := os.ReadFile(filepath.Join(root, path))
		if err != nil {
			t.Errorf("%s: %v", path, err)
		}
		return string(data)
	}
	for path, want := range map[string]string{
		"data/banks/de.json":    `{"code":"37040044","bic":"COBADEFFXXX","name":"Commerzbank","short":"Commerzbank Köln","primary":true,"checksum":"13"}`,
		"data/banks/ie.json":    `{"code":"AIBK","bic":"AIBKIE2D","name":"AIB","primary":true}`,
		"data/banks/mt.json":    `{"code":"VALL","bic":"VALLMTMT","name":"BANK OF VALLETTA","primary":true}`,
		"data/scl.json":         `"MARKDEFF": ["B2B","COR","SCC","SCT"]`,
		"data/banks/cz.json":    `{"code":"0300","bic":"CEKOCZPP","name":"Československá obchodní banka","primary":true,"status":"merged"}`,
		"data/banks/gb.json":    `{"code":"BARC","bic":"BARCGB22XXX","name":"Barclays Bank PLC","primary":true}`,
		"bicdir/data/bics.json": `{"bic":"BARCGB22XXX","lei":"LEI00000000000000001","name":"Barclays Bank PLC","country":"GB","city":"London"}`,
		"data/countries.json":   `"DE": "Germany"`,
		"data/banks/sk.json":    `{"code":"0200","bic":"SUBASKBX","name":"Všeobecná úverová banka","primary":true}`,
	} {
		if got := read(path); !strings.Contains(got, want) {
			t.Errorf("%s: %q not found in\n%s", path, want, got)
		}
	}
	var dir []BICDirEntry
	if err := json.Unmarshal([]byte(read("bicdir/data/bics.json")), &dir); err != nil || len(dir) != 1 {
		t.Errorf("BIC directory: %v %+v", err, dir)
	}

	// A source that fails leaves its data untouched.
	delete(net, deURL)
	before := read("data/banks/de.json")
	results, _ = Update(context.Background(), Options{Root: root, Sources: []string{"de"}})
	if results[0].Err == nil || read("data/banks/de.json") != before {
		t.Errorf("failed source: %+v", results[0])
	}
}
