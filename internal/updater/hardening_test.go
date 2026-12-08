package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestClientRefusesPlainHTTP(t *testing.T) {
	c := NewClient(time.Second)
	c.Retries = 0
	if _, err := c.Get(context.Background(), "http://example.com/"); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("got %v, want an HTTPS error", err)
	}
}

func TestClientRefusesRedirectToHTTP(t *testing.T) {
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://example.com/", http.StatusFound)
	}))
	defer srv.Close()
	c := NewClient(5 * time.Second)
	c.http.Transport = srv.Client().Transport
	c.Retries = 0
	if _, err := c.Get(context.Background(), srv.URL); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("got %v, want an HTTPS error", err)
	}
}

func TestReadLimited(t *testing.T) {
	if _, err := ReadLimited(strings.NewReader("12345"), 4); err == nil {
		t.Error("a body over the limit was read")
	}
	if b, err := ReadLimited(strings.NewReader("1234"), 4); err != nil || string(b) != "1234" {
		t.Errorf("got %q, %v", b, err)
	}
}

func xlsxWithSheet(t *testing.T, sheet string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("xl/worksheets/sheet1.xml")
	if err != nil {
		t.Fatal(err)
	}
	w.Write([]byte(sheet))
	zw.Close()
	return buf.Bytes()
}

func TestReadXLSXRejectsHugeReferences(t *testing.T) {
	for _, sheet := range []string{
		`<worksheet><sheetData><row r="1"><c r="ZZZZZZZZZZZZZZZZ1" t="str"><v>x</v></c></row></sheetData></worksheet>`,
		`<worksheet><sheetData><row r="999999999"><c t="str"><v>x</v></c></row></sheetData></worksheet>`,
	} {
		if _, err := ReadXLSX(xlsxWithSheet(t, sheet)); err == nil {
			t.Errorf("accepted %s", sheet)
		}
	}
}

func FuzzReadXLSX(f *testing.F) {
	if sample, err := os.ReadFile("testdata/sample.xlsx"); err == nil {
		f.Add(sample)
	}
	f.Add([]byte("PK\x03\x04"))
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = ReadXLSX(data)
	})
}
