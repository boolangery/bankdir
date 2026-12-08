package updater

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseEPC(t *testing.T) {
	saved := skipMinRecords
	skipMinRecords = true
	defer func() { skipMinRecords = saved }()
	raw := "\xef\xbb\xbf\"Country\",\"ParticipantName\",\"Address\",\"City\",\"BIC\",\"Readiness Date\",\"Scheme Leaving Date\",\"Scheme Options\"\r\n" +
		"\"ALBANIA\",\"Banka Jet Sh.A.\",\"Sheshi \"\"Italia\"\"\",\"TIRANE\",\"JETLALTRXXX\",\"2026-06-01\",\"\",\"\"\r\n" +
		"\"AUSTRIA\",\"Raiffeisenbank Kuchl\",\"x\",\"Kuchl\",\"RVSAAT2S029\",\"2010-09-06\",\"\",\"\"\r\n" +
		"\"BELGIUM\",\"Future bank\",\"x\",\"Brussels\",\"FUTUBEBB\",\"2027-01-04\",\"\",\"\"\r\n" +
		"\"BELGIUM\",\"Leaving bank\",\"x\",\"Brussels\",\"LEAVBEBB\",\"2015-01-01\",\"2026-12-01\",\"\"\r\n" +
		"\"BELGIUM\",\"Leaving later\",\"x\",\"Brussels\",\"LATEBEBB\",\"2015-01-01\",\"2027-03-01\",\"\"\r\n" +
		"\"BELGIUM\",\"No BIC\",\"x\",\"Brussels\",\"\",\"2015-01-01\",\"\",\"\"\r\n"
	got, err := parseEPC(UTF8([]byte(raw)), "2026-12-04")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"JETLALTR", "LATEBEBB", "RVSAAT2S029"}; !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	bad := strings.Replace(raw, "RVSAAT2S029", "R?SAAT2S029", 1)
	if _, err := parseEPC(bad, "2026-12-04"); err == nil {
		t.Error("1 invalid BIC of 6: no error")
	}
	if _, err := parseEPC(strings.Replace(raw, "2010-09-06", "06/09/2010", 1), "2026-12-04"); err == nil {
		t.Error("invalid date: no error")
	}
	if _, err := parseEPC("a,b\n1,2\n", "2026-12-04"); err == nil {
		t.Error("no header: no error")
	}
}

func TestEPCSource(t *testing.T) {
	saved := skipMinRecords
	skipMinRecords = true
	defer func() { skipMinRecords = saved }()
	now = func() time.Time { return time.Date(2026, 12, 4, 12, 0, 0, 0, time.UTC) }
	defer func() { now = time.Now }()
	header := `"Country","ParticipantName","Address","City","BIC","Readiness Date","Scheme Leaving Date","Scheme Options"` + "\n"
	row := func(bic string) string { return `"GERMANY","Bank","x","y","` + bic + `","2020-01-01","",""` + "\n" }
	net := fakeNet{
		fmt.Sprintf(epcExportURL, "sct"):      {body: []byte(header + row("COBADEFFXXX") + row("MARKDEFF"))},
		fmt.Sprintf(epcExportURL, "sct_inst"): {body: []byte(header + row("COBADEFFXXX"))},
		fmt.Sprintf(epcExportURL, "sdd_core"): {body: []byte(header + row("COBADEFFXXX"))},
		fmt.Sprintf(epcExportURL, "sdd_b2b"):  {body: []byte(header)},
	}
	testTransport = net
	defer func() { testTransport = nil }()
	root := t.TempDir()
	results, err := Update(context.Background(), Options{Root: root, Sources: []string{"epc"}, Logf: t.Logf})
	if err != nil || len(results) != 1 || results[0].Err != nil {
		t.Fatalf("%v %+v", err, results)
	}
	got, err := os.ReadFile(filepath.Join(root, "data", "epc.json"))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n\"COBADEFF\": [\"COR\",\"SCT\",\"SCT_INST\"],\n\"MARKDEFF\": [\"SCT\"]\n}\n"
	if string(got) != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
}
