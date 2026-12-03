package schwifty

import (
	"embed"
	"encoding/json"
	"fmt"
	"github.com/example/schwifty-go/internal/regdata"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
)

// The registries, in the formats of internal/regdata, are updated from their official
// sources by cmd/schwifty-update.
//
//go:embed data/banks/*.json data/iban*.json data/scl.json data/countries.json
var dataFS embed.FS

type countryBanks struct {
	banks      []*Bank
	byBankCode map[string][]*Bank
	byBIC      map[string][]*Bank
}

type registry struct {
	fsys fs.FS

	ibanOnce  sync.Once
	ibanSpecs map[string]*IBANSpec
	ibanErr   error

	sclOnce sync.Once
	scl     map[string][]SEPAScheme
	sclErr  error

	filesOnce sync.Once
	files     map[string][]string
	countries []string

	mu    sync.Mutex
	banks map[string]*countryBanks
}

var defaultRegistry = newRegistry(mustSub(dataFS, "data"))

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func newRegistry(fsys fs.FS) *registry {
	return &registry{fsys: fsys, banks: map[string]*countryBanks{}}
}

// listFiles returns the sorted JSON files of dir that match pattern.
func (r *registry) listFiles(pattern string) ([]string, error) {
	files, err := fs.Glob(r.fsys, pattern)
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	return files, nil
}

// mergeMaps merges right into left recursively, right winning.
func mergeMaps(left, right map[string]any) map[string]any {
	merged := make(map[string]any, len(left)+len(right))
	for k, v := range left {
		merged[k] = v
	}
	for k, rv := range right {
		lm, lok := merged[k].(map[string]any)
		rm, rok := rv.(map[string]any)
		if lok && rok {
			merged[k] = mergeMaps(lm, rm)
		} else {
			merged[k] = rv
		}
	}
	return merged
}

func (r *registry) loadIBANSpecs() (map[string]*IBANSpec, error) {
	r.ibanOnce.Do(func() {
		files, err := r.listFiles("iban*.json")
		if err != nil {
			r.ibanErr = err
			return
		}
		var data map[string]any
		for _, file := range files {
			raw, err := fs.ReadFile(r.fsys, file)
			if err != nil {
				r.ibanErr = err
				return
			}
			var chunk map[string]any
			if err := json.Unmarshal(raw, &chunk); err != nil {
				r.ibanErr = fmt.Errorf("%s: %w", file, err)
				return
			}
			if data == nil {
				data = chunk
			} else {
				data = mergeMaps(data, chunk)
			}
		}
		specs := make(map[string]*IBANSpec, len(data))
		for country, raw := range data {
			m, ok := raw.(map[string]any)
			if !ok {
				continue
			}
			spec, err := parseIBANSpec(country, m)
			if err != nil {
				r.ibanErr = fmt.Errorf("IBAN spec of %s: %w", country, err)
				return
			}
			specs[country] = spec
		}
		r.ibanSpecs = specs
	})
	return r.ibanSpecs, r.ibanErr
}

func toInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	}
	return 0
}

func toString(v any) string {
	switch s := v.(type) {
	case nil:
		return ""
	case string:
		return s
	case bool:
		if s {
			return "True"
		}
		return "False"
	case float64:
		return strconv.FormatFloat(s, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

func parseIBANSpec(country string, data map[string]any) (*IBANSpec, error) {
	spec := &IBANSpec{
		Country:    country,
		BBANSpec:   toString(data["bban_spec"]),
		BBANLength: toInt(data["bban_length"]),
		IBANSpec:   toString(data["iban_spec"]),
		IBANLength: toInt(data["iban_length"]),
		Positions:  map[Component]Range{},
		Defaults:   map[string]string{},
	}
	spec.InSEPAZone, _ = data["in_sepa_zone"].(bool)
	spec.Aspirational, _ = data["aspirational"].(bool)

	positions, _ := data["positions"].(map[string]any)
	for _, c := range AllComponents {
		if coords, ok := positions[string(c)].([]any); ok && len(coords) == 2 {
			spec.Positions[c] = Range{toInt(coords[0]), toInt(coords[1])}
		} else {
			spec.Positions[c] = Range{}
		}
	}

	lookup, _ := data["bic_lookup_components"].([]any)
	if len(lookup) == 0 {
		lookup = []any{string(BankCode)}
	}
	for _, x := range lookup {
		name := toString(x)
		for _, c := range AllComponents {
			if string(c) == name {
				spec.BICLookupComponents = append(spec.BICLookupComponents, c)
			}
		}
	}

	defaults, _ := data["defaults"].(map[string]any)
	for k, v := range defaults {
		if v != nil {
			spec.Defaults[k] = toString(v)
		}
	}

	segments, err := parseBBANSpec(spec.BBANSpec)
	if err != nil {
		return nil, err
	}
	spec.segments = segments
	spec.Regex = regexp.MustCompile(segmentsRegex(segments))
	return spec, nil
}

// specSegment is one element of a BBAN spec such as "8!n": Count characters of class
// Class ('n' digits, 'a' upper case letters, 'c' alphanumerics, 'e' spaces), exactly
// Count of them if Exact and 1 to Count of them otherwise.
type specSegment struct {
	Count int
	Exact bool
	Class byte
}

var specSegmentRe = regexp.MustCompile(`(\d+)(!)?([nace])`)

func parseBBANSpec(spec string) ([]specSegment, error) {
	var segments []specSegment
	pos := 0
	for _, m := range specSegmentRe.FindAllStringSubmatchIndex(spec, -1) {
		if m[0] != pos {
			return nil, fmt.Errorf("unsupported BBAN spec %q", spec)
		}
		n, _ := strconv.Atoi(spec[m[2]:m[3]])
		segments = append(segments, specSegment{Count: n, Exact: m[4] >= 0, Class: spec[m[6]]})
		pos = m[1]
	}
	if pos != len(spec) {
		return nil, fmt.Errorf("unsupported BBAN spec %q", spec)
	}
	return segments, nil
}

var classRegex = map[byte]string{'n': `\d`, 'a': `[A-Z]`, 'c': `[A-Za-z0-9]`, 'e': ` `}

func segmentsRegex(segments []specSegment) string {
	var b strings.Builder
	b.WriteString("^")
	for _, s := range segments {
		b.WriteString(classRegex[s.Class])
		if s.Exact {
			fmt.Fprintf(&b, "{%d}", s.Count)
		} else {
			fmt.Fprintf(&b, "{1,%d}", s.Count)
		}
	}
	b.WriteString("$")
	return b.String()
}

func (r *registry) ibanSpec(countryCode string) (*IBANSpec, error) {
	specs, err := r.loadIBANSpecs()
	if err != nil {
		return nil, err
	}
	spec, ok := specs[countryCode]
	if !ok {
		return nil, newError(ErrInvalidCountryCode, "Unknown country-code '%s'", countryCode)
	}
	return spec, nil
}

func (r *registry) bankFiles() (map[string][]string, []string) {
	r.filesOnce.Do(func() {
		files, _ := r.listFiles("banks/*.json")
		r.files = map[string][]string{}
		for _, file := range files {
			// File names follow the pattern <country>[.manual].json
			country := strings.ToUpper(strings.SplitN(path.Base(file), ".", 2)[0])
			if _, ok := r.files[country]; !ok {
				r.countries = append(r.countries, country)
			}
			r.files[country] = append(r.files[country], file)
		}
	})
	return r.files, r.countries
}

func newBank(country string, raw *regdata.Bank) *Bank {
	b := &Bank{
		CountryCode:       country,
		BankCode:          raw.Code,
		Name:              raw.Name,
		ShortName:         raw.ShortName(),
		Primary:           raw.Primary,
		ChecksumAlgo:      raw.Checksum,
		Status:            BankStatus(raw.BankStatus()),
		SuccessorBankCode: raw.Successor,
		LegacyName:        raw.LegacyName,
	}
	// Registries store the BIC of a primary office with or without the branch code "XXX",
	// which ISO 9362 treats as identical. Banks carry the canonical 8-character form.
	if raw.BIC != "" {
		b.BIC = canonicalBIC(raw.BIC)
	}
	if raw.LegacyBIC != "" {
		b.LegacyBIC = canonicalBIC(raw.LegacyBIC)
	}
	if b.ChecksumAlgo == "" {
		b.ChecksumAlgo = "default"
	}
	return b
}

func (r *registry) countryBanks(countryCode string) *countryBanks {
	r.mu.Lock()
	defer r.mu.Unlock()
	if banks, ok := r.banks[countryCode]; ok {
		return banks
	}
	files, _ := r.bankFiles()
	cb := &countryBanks{byBankCode: map[string][]*Bank{}, byBIC: map[string][]*Bank{}}
	for _, file := range files[countryCode] {
		raw, err := fs.ReadFile(r.fsys, file)
		if err != nil {
			continue
		}
		var f regdata.BankFile
		if err := json.Unmarshal(raw, &f); err != nil {
			continue
		}
		for i := range f.Banks {
			bank := newBank(countryCode, &f.Banks[i])
			cb.banks = append(cb.banks, bank)
			if bank.BankCode != "" {
				cb.byBankCode[bank.BankCode] = append(cb.byBankCode[bank.BankCode], bank)
			}
			if bank.BIC != "" {
				cb.byBIC[bank.BIC] = append(cb.byBIC[bank.BIC], bank)
			}
			if bank.LegacyBIC != "" && bank.LegacyBIC != bank.BIC {
				// The BIC of a merged bank still resolves to its retired bank code.
				cb.byBIC[bank.LegacyBIC] = append(cb.byBIC[bank.LegacyBIC], bank)
			}
		}
	}
	r.banks[countryCode] = cb
	return cb
}

func (r *registry) loadSCL() (map[string][]SEPAScheme, error) {
	r.sclOnce.Do(func() {
		files, err := r.listFiles("scl.json")
		if err != nil {
			r.sclErr = err
			return
		}
		r.scl = map[string][]SEPAScheme{}
		for _, file := range files {
			raw, err := fs.ReadFile(r.fsys, file)
			if err != nil {
				r.sclErr = err
				return
			}
			var chunk map[string][]SEPAScheme
			if err := json.Unmarshal(raw, &chunk); err != nil {
				r.sclErr = fmt.Errorf("%s: %w", file, err)
				return
			}
			for k, v := range chunk {
				r.scl[k] = v
			}
		}
	})
	return r.scl, r.sclErr
}

// GetIBANSpec returns the IBAN specification of countryCode, or an error matching
// ErrInvalidCountryCode if the country has none.
func GetIBANSpec(countryCode string) (*IBANSpec, error) {
	return defaultRegistry.ibanSpec(countryCode)
}

// IBANCountries returns the codes of the countries that have an IBAN specification.
func IBANCountries() []string {
	specs, _ := defaultRegistry.loadIBANSpecs()
	out := make([]string, 0, len(specs))
	for c := range specs {
		out = append(out, c)
	}
	sort.Strings(out)
	return out
}

// BanksByCountry returns all banks of countryCode, including the retired ones.
func BanksByCountry(countryCode string) []*Bank {
	return defaultRegistry.countryBanks(Clean(countryCode)).banks
}

// BanksByCode returns the banks of bankCode in countryCode, or nil.
func BanksByCode(countryCode, bankCode string) []*Bank {
	return defaultRegistry.countryBanks(Clean(countryCode)).byBankCode[Clean(bankCode)]
}

// BanksByBIC returns the banks of bic, or nil.
//
// A BIC without branch code and the same BIC with the branch code "XXX" find the same
// banks, and the BIC of a merged bank finds the bank codes it was listed with. Only the
// registry of the BIC's own country is searched.
func BanksByBIC(bic string) []*Bank {
	bic = strings.ToUpper(bic)
	return defaultRegistry.countryBanks(slice(bic, 4, 6)).byBIC[canonicalBIC(bic)]
}

// SEPASchemesOf returns the SEPA schemes of bic and whether the SCL directory lists it.
func SEPASchemesOf(bic string) ([]SEPAScheme, bool) {
	scl, err := defaultRegistry.loadSCL()
	if err != nil {
		return nil, false
	}
	schemes, ok := scl[canonicalBIC(strings.ToUpper(bic))]
	return schemes, ok
}

// BankCountries returns the codes of the countries that have a bank registry.
func BankCountries() []string {
	_, countries := defaultRegistry.bankFiles()
	return append([]string(nil), countries...)
}

// AllBanks returns the banks of all countries.
func AllBanks() []*Bank {
	var out []*Bank
	for _, c := range BankCountries() {
		out = append(out, BanksByCountry(c)...)
	}
	return out
}

var (
	countriesOnce sync.Once
	countries     map[string]string
)

// countryName returns the ISO 3166-1 name of an alpha-2 country code.
func countryName(code string) (string, bool) {
	countriesOnce.Do(func() {
		raw, err := fs.ReadFile(defaultRegistry.fsys, "countries.json")
		if err == nil {
			_ = json.Unmarshal(raw, &countries)
		}
	})
	name, ok := countries[code]
	return name, ok
}
