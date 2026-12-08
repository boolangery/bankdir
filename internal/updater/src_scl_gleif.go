package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/csv"
	"fmt"
	"net/url"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hector-finance/bankdir/internal/regdata"
)

// --- SCL directory of the Deutsche Bundesbank ---

const sclURL = "https://www.bundesbank.de/scl-directory"

func init() {
	register(&Source{Name: "scl", URL: sclURL, Run: runSCL})
	register(&Source{Name: "gleif", URL: gleifMappingURL, Run: runGLEIF})
	register(&Source{Name: "gb", URL: gleifMappingURL, Run: runGLEIFCountry("GB", 1000)})
	register(&Source{Name: "ro", URL: gleifMappingURL, Run: runGLEIFCountry("RO", 30)})
}

// sclSchemes maps the columns of the directory to the SEPA schemes. COR1 was merged into
// the core direct debit in 2017.
var sclSchemes = map[string]string{
	"SERVICE SCT": "SCT", "SERVICE COR": "COR", "SERVICE COR1": "COR", "SERVICE B2B": "B2B", "SERVICE SCC": "SCC",
}

// sclEntry is a BIC of the SCL directory.
type sclEntry struct {
	Name    string
	Schemes []string
}

func canonical(bic string) string {
	if len(bic) == 11 && strings.HasSuffix(bic, "XXX") {
		return bic[:8]
	}
	return bic
}

func (r *Run) sclDirectory(ctx context.Context) (map[string]sclEntry, error) {
	v, err := r.Cached("scl", func() (any, error) {
		resp, err := r.Client.Get(ctx, sclURL)
		if err != nil {
			return nil, err
		}
		return parseSCL(Latin1(resp.Body))
	})
	if err != nil {
		return nil, err
	}
	return v.(map[string]sclEntry), nil
}

// parseSCL reads the directory. The first line says from when it is valid, the second
// one holds the header.
func parseSCL(raw string) (map[string]sclEntry, error) {
	lines := strings.SplitN(strings.ReplaceAll(raw, "\r\n", "\n"), "\n", 2)
	if len(lines) < 2 {
		return nil, fmt.Errorf("SCL directory is empty")
	}
	rows, err := parseCSV(lines[1], ';')
	if err != nil {
		return nil, err
	}
	titles := []string{"BIC", "Name"}
	for col := range sclSchemes {
		titles = append(titles, col)
	}
	h, cols, err := headerIndex(rows, titles...)
	if err != nil {
		return nil, err
	}
	dir := map[string]sclEntry{}
	for _, row := range rows[h+1:] {
		bic := canonical(strings.ToUpper(Cell(row, cols["BIC"])))
		if bic == "" {
			continue
		}
		set := map[string]bool{}
		for col, scheme := range sclSchemes {
			if Cell(row, cols[col]) == "1" {
				set[scheme] = true
			}
		}
		// A few BICs are listed both with and without the branch code XXX.
		e, ok := dir[bic]
		if !ok {
			e.Name = Cell(row, cols["Name"])
		}
		for _, s := range e.Schemes {
			set[s] = true
		}
		e.Schemes = e.Schemes[:0:0]
		for s := range set {
			e.Schemes = append(e.Schemes, s)
		}
		sort.Strings(e.Schemes)
		dir[bic] = e
	}
	return dir, MinRecords(len(dir), 4000, "BICs")
}

func locationRank(bic string) int {
	if len(bic) < 8 {
		return 3
	}
	switch bic[7] {
	case '0':
		return 0
	case '1':
		return 1
	case '2':
		return 2
	}
	return 3
}

// sclBankRegistry builds the registry of a country whose IBAN bank code is the
// business party prefix of the BIC (its first four characters).
func sclBankRegistry(dir map[string]sclEntry, country string) []Bank {
	byCode := map[string][]string{}
	for bic := range dir {
		if len(bic) >= 6 && bic[4:6] == country {
			byCode[bic[:4]] = append(byCode[bic[:4]], bic)
		}
	}
	var codes []string
	for c := range byCode {
		codes = append(codes, c)
	}
	sort.Strings(codes)
	var out []Bank
	for _, code := range codes {
		bics := byCode[code]
		sort.Strings(bics)
		// The BIC of the primary office is preferred over branch BICs, then BICs with a
		// better location code.
		primary := bics[0]
		better := func(a, b string) bool {
			if (len(a) != 8) != (len(b) != 8) {
				return len(a) == 8
			}
			if locationRank(a) != locationRank(b) {
				return locationRank(a) > locationRank(b)
			}
			return a < b
		}
		for _, b := range bics[1:] {
			if better(b, primary) {
				primary = b
			}
		}
		for _, bic := range bics {
			out = append(out, Bank{Code: code, BIC: bic, Name: dir[bic].Name, Primary: bic == primary})
		}
	}
	return out
}

func runSCL(ctx context.Context, r *Run) error {
	dir, err := r.sclDirectory(ctx)
	if err != nil {
		return err
	}
	scl := map[string][]string{}
	for bic, e := range dir {
		scl[bic] = e.Schemes
	}
	data, err := regdata.EncodeSCL(scl)
	if err != nil {
		return err
	}
	if err := regdata.WriteFile(filepath.Join(r.DataDir, "scl.json"), data); err != nil {
		return err
	}
	r.Logf("Fetched the SEPA schemes of %d BICs", len(dir))
	// Ireland and Malta use the business party prefix of the BIC as bank code.
	for _, country := range []string{"IE", "MT"} {
		if err := r.mergeAndWrite(country, "bundesbank-scl", sclBankRegistry(dir, country), nil); err != nil {
			return fmt.Errorf("%s: %w", country, err)
		}
	}
	return nil
}

// --- GLEIF: BIC-to-LEI mapping and LEI records ---

const (
	gleifMappingURL = "https://mapping.gleif.org/api/v2/bic-lei"
	gleifRecordsURL = "https://api.gleif.org/api/v1/lei-records"
	gleifBatch      = 200
)

// gleifEntity is the part of an LEI record that the registries use.
type gleifEntity struct {
	LEI          string
	Name         string
	Status       string
	RegisteredAs string
	City         string
	Country      string
}

// gleifMapping returns the LEI of every BIC of GLEIF's latest BIC-to-LEI mapping.
func (r *Run) gleifMapping(ctx context.Context) (map[string]string, error) {
	v, err := r.Cached("gleif-mapping", func() (any, error) {
		var files struct {
			Data []struct {
				Attributes struct {
					UploadedAt   string `json:"uploadedAt"`
					Valid        bool   `json:"valid"`
					DownloadLink string `json:"downloadLink"`
				} `json:"attributes"`
			} `json:"data"`
		}
		if err := r.getJSON(ctx, gleifMappingURL, &files); err != nil {
			return nil, err
		}
		link, latest := "", ""
		for _, f := range files.Data {
			if f.Attributes.Valid && f.Attributes.UploadedAt > latest {
				link, latest = f.Attributes.DownloadLink, f.Attributes.UploadedAt
			}
		}
		if link == "" {
			return nil, fmt.Errorf("no valid BIC-to-LEI mapping found on %s", gleifMappingURL)
		}
		r.Logf("Using %s", link)
		resp, err := r.Client.Get(ctx, link)
		if err != nil {
			return nil, err
		}
		return parseGLEIFMapping(resp.Body)
	})
	if err != nil {
		return nil, err
	}
	return v.(map[string]string), nil
}

func parseGLEIFMapping(zipped []byte) (map[string]string, error) {
	zr, err := zip.NewReader(bytes.NewReader(zipped), int64(len(zipped)))
	if err != nil {
		return nil, err
	}
	for _, f := range zr.File {
		if !strings.HasSuffix(strings.ToLower(f.Name), ".csv") {
			continue
		}
		rc, err := f.Open()
		if err != nil {
			return nil, err
		}
		data, err := ReadLimited(rc, MaxResponseSize)
		rc.Close()
		if err != nil {
			return nil, err
		}
		cr := csv.NewReader(strings.NewReader(UTF8(data)))
		cr.FieldsPerRecord = -1
		rows, err := cr.ReadAll()
		if err != nil {
			return nil, err
		}
		h, cols, err := headerIndex(rows, "BIC", "LEI")
		if err != nil {
			return nil, err
		}
		out := map[string]string{}
		for _, row := range rows[h+1:] {
			if bic := strings.ToUpper(Cell(row, cols["BIC"])); bic != "" {
				out[bic] = Cell(row, cols["LEI"])
			}
		}
		return out, MinRecords(len(out), 1000, "BICs")
	}
	return nil, fmt.Errorf("no CSV file in the BIC-to-LEI mapping")
}

// gleifEntities returns the LEI records of leis, fetching the ones not seen yet. GLEIF's
// API allows 60 requests a minute, so the requests are spaced.
func (r *Run) gleifEntities(ctx context.Context, leis []string) (map[string]gleifEntity, error) {
	v, _ := r.Cached("gleif-entities", func() (any, error) { return map[string]gleifEntity{}, nil })
	cache := v.(map[string]gleifEntity)
	seen := map[string]bool{}
	var missing []string
	for _, lei := range leis {
		if _, ok := cache[lei]; !ok && lei != "" && !seen[lei] {
			seen[lei] = true
			missing = append(missing, lei)
		}
	}
	sort.Strings(missing)
	for start := 0; start < len(missing); start += gleifBatch {
		end := start + gleifBatch
		if end > len(missing) {
			end = len(missing)
		}
		if start > 0 {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(1100 * time.Millisecond):
			}
		}
		q := url.Values{}
		q.Set("filter[lei]", strings.Join(missing[start:end], ","))
		q.Set("page[size]", fmt.Sprint(gleifBatch))
		var resp struct {
			Data []struct {
				ID         string `json:"id"`
				Attributes struct {
					Entity struct {
						LegalName struct {
							Name string `json:"name"`
						} `json:"legalName"`
						Status       string `json:"status"`
						RegisteredAs string `json:"registeredAs"`
						LegalAddress struct {
							City    string `json:"city"`
							Country string `json:"country"`
						} `json:"legalAddress"`
					} `json:"entity"`
				} `json:"attributes"`
			} `json:"data"`
		}
		if err := r.getJSON(ctx, gleifRecordsURL+"?"+q.Encode(), &resp); err != nil {
			return nil, err
		}
		for _, d := range resp.Data {
			e := d.Attributes.Entity
			cache[d.ID] = gleifEntity{
				LEI: d.ID, Name: strings.TrimSpace(e.LegalName.Name), Status: e.Status,
				RegisteredAs: e.RegisteredAs, City: e.LegalAddress.City, Country: e.LegalAddress.Country,
			}
		}
		if (start/gleifBatch)%25 == 24 {
			r.Logf("Fetched %d of %d LEI records", end, len(missing))
		}
	}
	out := make(map[string]gleifEntity, len(leis))
	for _, lei := range leis {
		if e, ok := cache[lei]; ok {
			out[lei] = e
		}
	}
	return out, nil
}

// gleifIsPrimary marks a BIC as primary if it is the single one with the best location
// code, since GLEIF doesn't tell which of several BICs is preferred.
func gleifIsPrimary(bic string, bics []string) bool {
	best := 0
	for _, b := range bics {
		if locationRank(b) > best {
			best = locationRank(b)
		}
	}
	n := 0
	for _, b := range bics {
		if locationRank(b) == best {
			n++
		}
	}
	return locationRank(bic) == best && n == 1
}

// gleifRegistry returns an entry for every head office BIC of the active entities of a
// country whose IBANs use the business party prefix of the BIC as bank code (e.g. GB and RO).
func gleifRegistry(mapping map[string]string, entities map[string]gleifEntity, country string) []Bank {
	var bics []string
	for bic := range mapping {
		if len(bic) == 11 && bic[4:6] == country && strings.HasSuffix(bic, "XXX") {
			bics = append(bics, bic)
		}
	}
	sort.Strings(bics)
	byCode := map[string][]string{}
	var codes []string
	for _, bic := range bics {
		e, ok := entities[mapping[bic]]
		if !ok || e.Status != "ACTIVE" {
			continue
		}
		if _, ok := byCode[bic[:4]]; !ok {
			codes = append(codes, bic[:4])
		}
		byCode[bic[:4]] = append(byCode[bic[:4]], bic)
	}
	var out []Bank
	for _, code := range codes {
		for _, bic := range byCode[code] {
			out = append(out, Bank{Code: code, BIC: bic, Name: entities[mapping[bic]].Name, Primary: gleifIsPrimary(bic, byCode[code])})
		}
	}
	return out
}

func runGLEIFCountry(country string, min int) func(context.Context, *Run) error {
	return func(ctx context.Context, r *Run) error {
		mapping, err := r.gleifMapping(ctx)
		if err != nil {
			return err
		}
		var leis []string
		for bic, lei := range mapping {
			if len(bic) >= 6 && bic[4:6] == country {
				leis = append(leis, lei)
			}
		}
		entities, err := r.gleifEntities(ctx, leis)
		if err != nil {
			return err
		}
		banks := gleifRegistry(mapping, entities, country)
		if err := MinRecords(len(banks), min, "records"); err != nil {
			return err
		}
		// GLEIF drops the BICs of inactive entities, so the previous registry is the only
		// source for their bank codes.
		return r.mergeAndWrite(country, "gleif", banks, nil)
	}
}

// BICDirEntry is a record of the worldwide BIC directory (package bicdir).
type BICDirEntry struct {
	BIC     string `json:"bic"`
	LEI     string `json:"lei"`
	Name    string `json:"name"`
	Country string `json:"country,omitempty"`
	City    string `json:"city,omitempty"`
	Status  string `json:"status,omitempty"`
}

// runGLEIF writes the worldwide BIC directory: every BIC of GLEIF's mapping with the legal
// name and address of its entity.
func runGLEIF(ctx context.Context, r *Run) error {
	mapping, err := r.gleifMapping(ctx)
	if err != nil {
		return err
	}
	var leis []string
	for _, lei := range mapping {
		leis = append(leis, lei)
	}
	entities, err := r.gleifEntities(ctx, leis)
	if err != nil {
		return err
	}
	var entries []BICDirEntry
	for bic, lei := range mapping {
		e, ok := entities[lei]
		if !ok || e.Name == "" {
			continue
		}
		status := e.Status
		if status == "ACTIVE" {
			status = ""
		}
		entries = append(entries, BICDirEntry{BIC: bic, LEI: lei, Name: e.Name, Country: e.Country, City: e.City, Status: status})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].BIC < entries[j].BIC })
	if err := MinRecords(len(entries), 1000, "BICs"); err != nil {
		return err
	}
	data, err := EncodeBICDir(entries)
	if err != nil {
		return err
	}
	r.Logf("Wrote %d BICs of %d entities", len(entries), len(entities))
	return regdata.WriteFile(r.BICDirFile, data)
}

// EncodeBICDir serializes the directory with one BIC per line.
func EncodeBICDir(entries []BICDirEntry) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("[\n")
	for i, e := range entries {
		line, err := regdata.MarshalLine(e)
		if err != nil {
			return nil, err
		}
		b.Write(line)
		if i < len(entries)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]\n")
	return b.Bytes(), nil
}
