package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/hector-finance/bankdir/internal/regdata"
)

// The SWIFT IBAN registry. swift.com usually rejects automated downloads, so the registry
// is normally updated from the "IBAN Registry (TXT)" file downloaded in a browser:
//
//	go run ./cmd/bankdir-update -input iban-registry.txt iban
const ibanURL = "https://www.swift.com/standards/data-standards/iban-international-bank-account-number"

func init() {
	register(&Source{Name: "iban", URL: ibanURL, Manual: true, Run: runIBAN})
	register(&Source{Name: "countries", URL: countriesURL, Run: runCountries})
}

var (
	ibanCountryRe = regexp.MustCompile(`[A-Z]{2}`)
	ibanRangeRe   = regexp.MustCompile(`(\d+)\s*-\s*(\d+)`)
	ibanIntRe     = regexp.MustCompile(`\d+`)
	ibanTXTLink   = regexp.MustCompile(`(?i)data-tracking-title\s*=\s*"IBAN Registry \(TXT\)"`)
)

func runIBAN(ctx context.Context, r *Run) error {
	var raw string
	if r.Input != "" {
		data, err := readInput(r.Input)
		if err != nil {
			return err
		}
		raw = Latin1(data)
	} else {
		page, err := r.page(ctx, ibanURL)
		if err != nil {
			return fmt.Errorf("%w (swift.com blocks automated downloads: download the IBAN Registry (TXT) in a browser and pass it with -input)", err)
		}
		var url string
		for _, l := range Links(page, ibanURL) {
			if ibanTXTLink.MatchString(l.Tag) {
				url = l.Href
			}
		}
		if url == "" {
			return fmt.Errorf("IBAN Registry download link not found on %s", ibanURL)
		}
		resp, err := r.Client.Get(ctx, url)
		if err != nil {
			return err
		}
		raw = Latin1(resp.Body)
	}
	specs, err := ParseIBANRegistry(raw)
	if err != nil {
		return err
	}
	data, err := regdata.EncodeIBANSpecs(specs)
	if err != nil {
		return err
	}
	return regdata.WriteFile(filepath.Join(r.DataDir, "iban.json"), data)
}

func ibanRange(s string) [2]int {
	m := ibanRangeRe.FindStringSubmatch(s)
	if m == nil {
		return [2]int{}
	}
	from, _ := strconv.Atoi(m[1])
	to, _ := strconv.Atoi(m[2])
	return [2]int{from - 1, to}
}

func ibanInt(s string) int {
	n, _ := strconv.Atoi(ibanIntRe.FindString(s))
	return n
}

// ParseIBANRegistry reads the tab-separated IBAN registry of SWIFT, in which every line
// is a field and every column a country.
func ParseIBANRegistry(raw string) (map[string]regdata.IBANSpec, error) {
	columns := map[string][]string{}
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		cells := strings.Split(line, "\t")
		columns[strings.TrimSpace(cells[0])] = cells[1:]
	}
	countries := columns["IBAN prefix country code (ISO 3166)"]
	if len(countries) < 50 {
		return nil, fmt.Errorf("only %d countries found, the format may have changed", len(countries))
	}
	get := func(field string, i int) string {
		if col := columns[field]; i < len(col) {
			return strings.TrimSpace(col[i])
		}
		return ""
	}
	specs := map[string]regdata.IBANSpec{}
	for i, c := range countries {
		country := ibanCountryRe.FindString(c)
		if country == "" {
			continue
		}
		bban := ibanInt(get("BBAN length", i))
		bank := ibanRange(get("Bank identifier position within the BBAN", i))
		branch := ibanRange(get("Branch identifier position within the BBAN", i))
		sepa := strings.EqualFold(get("SEPA country", i), "yes")
		account := bank[1]
		if branch[1] > account {
			account = branch[1]
		}
		positions := map[string][2]int{"bank_code": bank, "account_code": {account, bban}}
		if branch != [2]int{} {
			positions["branch_code"] = branch
		}
		spec := regdata.IBANSpec{
			BBANSpec:   get("BBAN structure", i),
			BBANLength: bban,
			IBANSpec:   get("IBAN structure", i),
			IBANLength: ibanInt(get("IBAN length", i)),
			InSEPAZone: &sepa,
			Positions:  positions,
		}
		// The registry lists territories that use the IBAN format of another country.
		codes := append([]string{country}, ibanCountryRe.FindAllString(get("Country code includes other countries/territories", i), -1)...)
		for _, code := range codes {
			s := spec
			s.Country = code
			specs[code] = s
		}
	}
	return specs, nil
}

// --- ISO 3166-1 country names, from Debian's iso-codes ---

const countriesURL = "https://salsa.debian.org/iso-codes-team/iso-codes/-/raw/main/data/iso_3166-1.json"

func runCountries(ctx context.Context, r *Run) error {
	var doc struct {
		Countries []struct {
			Alpha2 string `json:"alpha_2"`
			Name   string `json:"name"`
		} `json:"3166-1"`
	}
	if err := r.getJSON(ctx, countriesURL, &doc); err != nil {
		return err
	}
	if err := MinRecords(len(doc.Countries), 240, "countries"); err != nil {
		return err
	}
	names := map[string]string{}
	for _, c := range doc.Countries {
		names[c.Alpha2] = c.Name
	}
	data, err := EncodeCountries(names)
	if err != nil {
		return err
	}
	return regdata.WriteFile(filepath.Join(r.DataDir, "countries.json"), data)
}

// EncodeCountries serializes the country names with one country per line.
func EncodeCountries(names map[string]string) ([]byte, error) {
	var lines []string
	for code, name := range names {
		k, _ := regdata.MarshalLine(code)
		v, err := regdata.MarshalLine(name)
		if err != nil {
			return nil, err
		}
		lines = append(lines, string(k)+": "+string(v))
	}
	sort.Strings(lines)
	return []byte("{\n" + strings.Join(lines, ",\n") + "\n}\n"), nil
}

// ReadJSON reads a JSON file into v.
func ReadJSON(path string, v any) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	return json.Unmarshal(data, v)
}
