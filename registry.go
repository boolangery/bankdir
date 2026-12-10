package bankdir

import (
	"cmp"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"path"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/hector-finance/bankdir/internal/packed"
	"github.com/hector-finance/bankdir/internal/regdata"
)

// The registries, in the formats of internal/regdata, are updated from their official
// sources by cmd/bankdir-update.
//
//go:embed data/banks/*.json data/iban*.json data/scl.json data/epc.json data/countries.json
var dataFS embed.FS

// countryBanks is the bank registry of a country, in pointer-free form so that the garbage
// collector doesn't scan it (see internal/packed). Bank records are built on demand from
// the strings of the table, which they share, so every lookup returns fresh records that
// the caller may modify without affecting the registry.
type countryBanks struct {
	country string
	strs    packed.Strings
	recs    []bankRec
	extras  []bankExtra     // the rare fields, of bankRec.extra
	byCode  []uint32        // indexes of recs, sorted by bank code, in file order within a code
	bicKeys []packed.BICKey // canonical BICs, sorted, in file order within a BIC
	bicRecs []uint32        // the indexes of recs of bicKeys
	// bicRanked holds the same indexes as bicRecs, but the records of a BIC are in the
	// order of BIC.Banks, the best ranked first, so that lookups by BIC never sort.
	bicRanked []uint32
}

// bankRec is a bank record; the strings are ids in the table of the country. The fields
// that few banks have, those of merged banks, are kept apart: extra is 0 or their index
// in extras plus one.
type bankRec struct {
	code, bic, name, short, checksum, status, extra uint32
	primary                                         bool
	rank                                            uint8 // see rankOf
}

type bankExtra struct {
	successor, legacyName, legacyBIC uint32
}

type registry struct {
	fsys fs.FS

	ibanOnce  sync.Once
	ibanSpecs map[string]*IBANSpec
	ibanErr   error

	sclOnce sync.Once
	scl     *sclDirectory
	sclErr  error

	epcOnce sync.Once
	epc     *epcTable
	epcErr  error

	// entries is not modified once filesOnce is done, so lookups read it without a lock,
	// and each country is loaded once, on its own: loading one never delays the lookups
	// of the others.
	filesOnce sync.Once
	entries   map[string]*countryEntry
	countries []string

	errMu   sync.Mutex
	loadErr error // the first error met loading a bank file
}

// countryEntry is the bank registry of a country, loaded on first use.
type countryEntry struct {
	files []string
	once  sync.Once
	banks *countryBanks
}

// noBanks is returned for countries without a bank registry. Nothing is kept per country
// code looked up, so that lookups with arbitrary country codes don't use memory.
var noBanks = &countryBanks{}

var defaultRegistry = newRegistry(mustSub(dataFS, "data"))

func mustSub(fsys fs.FS, dir string) fs.FS {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		panic(err)
	}
	return sub
}

func newRegistry(fsys fs.FS) *registry {
	return &registry{fsys: fsys}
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
		CountryCode: country,
		BBANFormat:  toString(data["bban_spec"]),
		BBANLength:  toInt(data["bban_length"]),
		IBANFormat:  toString(data["iban_spec"]),
		IBANLength:  toInt(data["iban_length"]),
		Positions:   map[Component]Range{},
		defaults:    map[string]string{},
	}
	spec.InSEPAZone, _ = data["in_sepa_zone"].(bool)
	spec.Aspirational, _ = data["aspirational"].(bool)

	positions, _ := data["positions"].(map[string]any)
	for _, c := range allComponents {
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
		for _, c := range allComponents {
			if string(c) == name {
				spec.bicLookupComponents = append(spec.bicLookupComponents, c)
			}
		}
	}

	defaults, _ := data["defaults"].(map[string]any)
	for k, v := range defaults {
		if v != nil {
			spec.defaults[k] = toString(v)
		}
	}

	segments, err := parseBBANSpec(spec.BBANFormat)
	if err != nil {
		return nil, err
	}
	spec.segments = segments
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

// classMatches reports whether c is a character of a BBAN spec class.
func classMatches(class, c byte) bool {
	switch class {
	case 'n':
		return c >= '0' && c <= '9'
	case 'a':
		return c >= 'A' && c <= 'Z'
	case 'c':
		return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z'
	case 'e':
		return c == ' '
	}
	return false
}

// matchSegments reports whether s matches the segments of a BBAN spec, in time linear in
// len(s) times the length of the spec. It replaces a regular expression per country,
// which took most of the memory of the IBAN formats.
func matchSegments(s string, segments []specSegment) bool {
	// reach[p] is set when the segments so far can match s[:p]. BBANs fit in the buffer.
	var buf [2][64]bool
	reach, next := buf[0][:], buf[1][:]
	if len(s)+1 > len(reach) {
		reach, next = make([]bool, len(s)+1), make([]bool, len(s)+1)
	}
	reach, next = reach[:len(s)+1], next[:len(s)+1]
	clear(reach)
	reach[0] = true
	for _, seg := range segments {
		if seg.Count == 0 {
			continue // matches the empty string
		}
		clear(next)
		matched := false
		for p := range reach {
			if !reach[p] {
				continue
			}
			for n := 1; n <= seg.Count && p+n <= len(s) && classMatches(seg.Class, s[p+n-1]); n++ {
				if n == seg.Count || !seg.Exact {
					next[p+n] = true
					matched = true
				}
			}
		}
		if !matched {
			return false
		}
		reach, next = next, reach
	}
	return reach[len(s)]
}

func (r *registry) ibanSpec(countryCode string) (*IBANSpec, error) {
	specs, err := r.loadIBANSpecs()
	if err != nil {
		return nil, err
	}
	spec, ok := specs[countryCode]
	if !ok {
		return nil, newError(ErrInvalidCountryCode, "unknown country code %s", quoteInput(countryCode))
	}
	return spec, nil
}

// bankEntries returns the bank registries by country, loaded or not, and the sorted
// codes of their countries. The caller must not modify them.
func (r *registry) bankEntries() (map[string]*countryEntry, []string) {
	r.filesOnce.Do(func() {
		files, _ := r.listFiles("banks/*.json")
		r.entries = map[string]*countryEntry{}
		for _, file := range files {
			// File names follow the pattern <country>[.manual].json
			country := strings.ToUpper(strings.SplitN(path.Base(file), ".", 2)[0])
			entry, ok := r.entries[country]
			if !ok {
				entry = &countryEntry{}
				r.entries[country] = entry
				r.countries = append(r.countries, country)
			}
			entry.files = append(entry.files, file)
		}
	})
	return r.entries, r.countries
}

// bankBuilder collects the bank records of a country.
type bankBuilder struct {
	strs   packed.StringsBuilder
	recs   []bankRec
	extras []bankExtra
}

func (b *bankBuilder) add(banks []regdata.Bank) {
	for i := range banks {
		raw := &banks[i]
		rec := bankRec{
			code:     b.strs.Add(raw.Code),
			name:     b.strs.Add(raw.Name),
			short:    b.strs.Add(raw.ShortName()),
			primary:  raw.Primary,
			checksum: b.strs.Add(raw.Checksum),
			status:   b.strs.Add(raw.BankStatus()),
		}
		if rec.checksum == 0 {
			rec.checksum = b.strs.Add("default")
		}
		// Registries store the BIC of a primary office with or without the branch code
		// "XXX", which ISO 9362 treats as identical. Banks carry the canonical form.
		bic := canonicalBIC(raw.BIC)
		rec.bic = b.strs.Add(bic)
		rec.rank = rankOf(BankStatus(raw.BankStatus()), bic, raw.Primary)
		extra := bankExtra{
			successor:  b.strs.Add(raw.Successor),
			legacyName: b.strs.Add(raw.LegacyName),
			legacyBIC:  b.strs.Add(canonicalBIC(raw.LegacyBIC)),
		}
		if extra != (bankExtra{}) {
			b.extras = append(b.extras, extra)
			rec.extra = uint32(len(b.extras))
		}
		b.recs = append(b.recs, rec)
	}
}

func (b *bankBuilder) build(country string) *countryBanks {
	cb := &countryBanks{
		country: country,
		strs:    b.strs.Strings(),
		recs:    append([]bankRec(nil), b.recs...),
		extras:  append([]bankExtra(nil), b.extras...),
	}
	type bicEntry struct {
		key packed.BICKey
		rec uint32
	}
	var byBIC []bicEntry
	for i, rec := range cb.recs {
		if rec.code != 0 {
			cb.byCode = append(cb.byCode, uint32(i))
		}
		// The BIC of a merged bank still resolves to its retired bank code. Equal strings
		// have equal ids in the table.
		for j, id := range [2]uint32{rec.bic, cb.extra(&rec).legacyBIC} {
			if id == 0 || j == 1 && id == rec.bic {
				continue
			}
			// The tests check that registry BICs are valid; anything else can't be found.
			if key, ok := packed.MakeBICKey(cb.strs.Get(id)); ok {
				byBIC = append(byBIC, bicEntry{key, uint32(i)})
			}
		}
	}
	// Ties are broken by index, so that the banks of a code or a BIC stay in file order.
	slices.SortFunc(cb.byCode, func(a, b uint32) int {
		if c := strings.Compare(cb.strs.Get(cb.recs[a].code), cb.strs.Get(cb.recs[b].code)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	slices.SortFunc(byBIC, func(a, b bicEntry) int {
		if c := cmp.Compare(a.key, b.key); c != 0 {
			return c
		}
		return cmp.Compare(a.rec, b.rec)
	})
	cb.byCode = append([]uint32(nil), cb.byCode...)
	cb.bicKeys = make([]packed.BICKey, len(byBIC))
	cb.bicRecs = make([]uint32, len(byBIC))
	for i, e := range byBIC {
		cb.bicKeys[i], cb.bicRecs[i] = e.key, e.rec
	}
	// Few BICs have several records, so only their records are sorted. The sort is stable:
	// records that compare equal stay in file order.
	cb.bicRanked = slices.Clone(cb.bicRecs)
	for lo := 0; lo < len(cb.bicKeys); {
		hi := lo + 1
		for hi < len(cb.bicKeys) && cb.bicKeys[hi] == cb.bicKeys[lo] {
			hi++
		}
		if hi-lo > 1 {
			slices.SortStableFunc(cb.bicRanked[lo:hi], cb.compareForBIC)
		}
		lo = hi
	}
	return cb
}

// rankLess reports whether record a ranks lower than record b for lookups: by rank (see
// rankOf), then by canonical BIC as a stable tie-break. Equal strings have equal ids in
// the table.
func (cb *countryBanks) rankLess(a, b uint32) bool {
	ra, rb := &cb.recs[a], &cb.recs[b]
	if ra.rank != rb.rank {
		return ra.rank < rb.rank
	}
	return ra.bic != rb.bic && cb.strs.Get(ra.bic) < cb.strs.Get(rb.bic)
}

// compareForBIC orders the records of a BIC the way BIC.Banks returns them: the best
// ranked first, then by name and bank code.
func (cb *countryBanks) compareForBIC(a, b uint32) int {
	if cb.rankLess(b, a) {
		return -1
	}
	if cb.rankLess(a, b) {
		return 1
	}
	ra, rb := &cb.recs[a], &cb.recs[b]
	if ra.name != rb.name {
		return strings.Compare(cb.strs.Get(ra.name), cb.strs.Get(rb.name))
	}
	if ra.code != rb.code {
		return strings.Compare(cb.strs.Get(ra.code), cb.strs.Get(rb.code))
	}
	return 0
}

// extra returns the rare fields of rec.
func (cb *countryBanks) extra(rec *bankRec) bankExtra {
	if rec.extra == 0 {
		return bankExtra{}
	}
	return cb.extras[rec.extra-1]
}

// bank returns record i.
func (cb *countryBanks) bank(i uint32) Bank {
	rec := &cb.recs[i]
	extra := cb.extra(rec)
	return Bank{
		CountryCode:       cb.country,
		BankCode:          cb.strs.Get(rec.code),
		BIC:               cb.strs.Get(rec.bic),
		Name:              cb.strs.Get(rec.name),
		ShortName:         cb.strs.Get(rec.short),
		Primary:           rec.primary,
		ChecksumAlgo:      cb.strs.Get(rec.checksum),
		Status:            BankStatus(cb.strs.Get(rec.status)),
		SuccessorBankCode: cb.strs.Get(extra.successor),
		LegacyName:        cb.strs.Get(extra.legacyName),
		LegacyBIC:         cb.strs.Get(extra.legacyBIC),
	}
}

// banks returns new records of the indexes, or nil.
func (cb *countryBanks) banks(n int, index func(int) uint32) []*Bank {
	if n == 0 {
		return nil
	}
	records := make([]Bank, n)
	out := make([]*Bank, n)
	for i := range records {
		records[i] = cb.bank(index(i))
		out[i] = &records[i]
	}
	return out
}

// all returns new records of every bank.
func (cb *countryBanks) all() []*Bank {
	return cb.banks(len(cb.recs), func(i int) uint32 { return uint32(i) })
}

// codeRange returns the range of byCode that holds the banks of a bank code.
func (cb *countryBanks) codeRange(code string) (lo, hi int) {
	idx := cb.byCode
	lo = sort.Search(len(idx), func(i int) bool { return cb.strs.Get(cb.recs[idx[i]].code) >= code })
	hi = lo
	for hi < len(idx) && cb.strs.Get(cb.recs[idx[hi]].code) == code {
		hi++
	}
	return lo, hi
}

// withCode returns new records of the banks of a bank code.
func (cb *countryBanks) withCode(code string) []*Bank {
	lo, hi := cb.codeRange(code)
	return cb.banks(hi-lo, func(i int) uint32 { return cb.byCode[lo+i] })
}

// bestWithCode returns the best ranked bank of a bank code, the first of them in file
// order if several rank the same. Only that record is built.
func (cb *countryBanks) bestWithCode(code string) (Bank, bool) {
	lo, hi := cb.codeRange(code)
	if lo == hi {
		return Bank{}, false
	}
	best := cb.byCode[lo]
	for _, i := range cb.byCode[lo+1 : hi] {
		if cb.rankLess(best, i) {
			best = i
		}
	}
	return cb.bank(best), true
}

// bestBICWithCode returns the BIC of the best ranked record of a bank code that has one,
// or "" if none has, and whether the bank code is known. It doesn't allocate.
func (cb *countryBanks) bestBICWithCode(code string) (bic string, known bool) {
	lo, hi := cb.codeRange(code)
	best, found := uint32(0), false
	for _, i := range cb.byCode[lo:hi] {
		if cb.recs[i].bic != 0 && (!found || cb.rankLess(best, i)) {
			best, found = i, true
		}
	}
	if !found {
		return "", lo != hi
	}
	return cb.strs.Get(cb.recs[best].bic), true
}

// bicsWithCode returns the distinct BICs of the records of a bank code, the best ranked
// first, and whether the bank code is known.
func (cb *countryBanks) bicsWithCode(code string) (bics []string, known bool) {
	lo, hi := cb.codeRange(code)
	// A BIC ranks as its best record does. Distinct BICs never rank the same, as the BIC
	// is the last criterion, so the order doesn't depend on the order of the records.
	type ranked struct {
		bic  uint32
		rank uint8
	}
	var found []ranked
	var index map[uint32]int // the index in found of each BIC, once there are many
	for _, i := range cb.byCode[lo:hi] {
		rec := &cb.recs[i]
		if rec.bic == 0 {
			continue
		}
		at := -1
		if index != nil {
			if j, ok := index[rec.bic]; ok {
				at = j
			}
		} else {
			at = slices.IndexFunc(found, func(f ranked) bool { return f.bic == rec.bic })
		}
		if at >= 0 {
			found[at].rank = max(found[at].rank, rec.rank)
			continue
		}
		found = append(found, ranked{rec.bic, rec.rank})
		if index != nil {
			index[rec.bic] = len(found) - 1
		} else if len(found) > 16 {
			index = make(map[uint32]int, len(found))
			for j, f := range found {
				index[f.bic] = j
			}
		}
	}
	if len(found) == 0 {
		return nil, lo != hi
	}
	slices.SortFunc(found, func(a, b ranked) int {
		if a.rank != b.rank {
			return cmp.Compare(b.rank, a.rank)
		}
		return strings.Compare(cb.strs.Get(b.bic), cb.strs.Get(a.bic))
	})
	bics = make([]string, len(found))
	for i, f := range found {
		bics[i] = cb.strs.Get(f.bic)
	}
	return bics, true
}

// bicRange returns the range of bicKeys, bicRecs and bicRanked that holds the records of a
// canonical BIC.
func (cb *countryBanks) bicRange(bic string) (lo, hi int) {
	key, ok := packed.MakeBICKey(bic)
	if !ok {
		return 0, 0
	}
	lo, _ = slices.BinarySearch(cb.bicKeys, key)
	// The end is searched too, as a BIC can have thousands of records.
	n, _ := slices.BinarySearch(cb.bicKeys[lo:], key+1)
	return lo, lo + n
}

// withBIC returns new records of the banks of a canonical BIC, in file order.
func (cb *countryBanks) withBIC(bic string) []*Bank {
	lo, hi := cb.bicRange(bic)
	return cb.banks(hi-lo, func(i int) uint32 { return cb.bicRecs[lo+i] })
}

// rankedWithBIC returns the indexes of the records of a canonical BIC, in the order of
// BIC.Banks. The caller must not modify them.
func (cb *countryBanks) rankedWithBIC(bic string) []uint32 {
	lo, hi := cb.bicRange(bic)
	return cb.bicRanked[lo:hi]
}

// distinct returns the distinct non-empty values of a field of the records, in their
// order. Equal strings have equal ids in the table.
func (cb *countryBanks) distinct(records []uint32, field func(*bankRec) uint32) []string {
	var ids []uint32
	var seen map[uint32]struct{} // the ids, once there are many
	for _, i := range records {
		id := field(&cb.recs[i])
		if id == 0 {
			continue
		}
		if seen != nil {
			if _, ok := seen[id]; ok {
				continue
			}
			seen[id] = struct{}{}
		} else if slices.Contains(ids, id) {
			continue
		} else if len(ids) == 16 {
			seen = make(map[uint32]struct{}, len(records))
			for _, known := range ids {
				seen[known] = struct{}{}
			}
			seen[id] = struct{}{}
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = cb.strs.Get(id)
	}
	return out
}

// countryBanks returns the bank registry of a country, loading it on first use. Lookups
// of a loaded country take no lock, and a country that is loading only makes the lookups
// of that country wait.
func (r *registry) countryBanks(countryCode string) *countryBanks {
	entries, _ := r.bankEntries()
	entry := entries[countryCode]
	if entry == nil {
		return noBanks
	}
	entry.once.Do(func() { entry.banks = r.loadBanks(countryCode, entry.files) })
	return entry.banks
}

func (r *registry) loadBanks(countryCode string, files []string) *countryBanks {
	var b bankBuilder
	for _, file := range files {
		raw, err := fs.ReadFile(r.fsys, file)
		if err == nil {
			var f regdata.BankFile
			if err = json.Unmarshal(raw, &f); err == nil {
				b.add(f.Banks)
				continue
			}
		}
		// The embedded files are checked by the tests, so this is not expected to happen.
		// The country is then served with the banks that could be read.
		r.errMu.Lock()
		if r.loadErr == nil {
			r.loadErr = fmt.Errorf("%s: %w", file, err)
		}
		r.errMu.Unlock()
	}
	return b.build(countryCode)
}

// verify loads every registry file and returns the first error.
func (r *registry) verify() error {
	if _, err := r.loadIBANSpecs(); err != nil {
		return err
	}
	if _, err := r.loadSCL(); err != nil {
		return err
	}
	if _, err := r.loadEPC(); err != nil {
		return err
	}
	_, countries := r.bankEntries()
	for _, c := range countries {
		r.countryBanks(c)
	}
	r.errMu.Lock()
	defer r.errMu.Unlock()
	return r.loadErr
}

// Preload loads every embedded registry of this package: the IBAN formats, the country
// names, the SEPA directories and the banks of every country. It returns the first error
// met, which is not expected with the embedded data.
//
// The registries are otherwise loaded on first use, which makes the first lookup of each
// of them take up to a few milliseconds. A service that cares about the latency of its
// first requests can call Preload when it starts, at the cost of the memory of the
// registries it would not have used. Package bicdir has its own Preload.
func Preload() error {
	countryName("")
	return defaultRegistry.verify()
}

// sclDirectory is the SCL directory: the SEPA schemes of each BIC, as an index into the
// distinct lists of schemes, which few BICs don't share. It holds no pointers but those of
// the few lists.
type sclDirectory struct {
	keys    []packed.BICKey // sorted
	listIDs []uint16        // the index in lists of each key
	lists   [][]SEPAScheme
}

// lookup returns the schemes of a canonical BIC, which the caller must not modify, and
// whether the directory lists it.
func (d *sclDirectory) lookup(bic string) ([]SEPAScheme, bool) {
	key, ok := packed.MakeBICKey(bic)
	if !ok {
		return nil, false
	}
	if i, found := slices.BinarySearch(d.keys, key); found {
		return d.lists[d.listIDs[i]], true
	}
	return nil, false
}

func newSCLDirectory(scl map[string][]SEPAScheme) (*sclDirectory, error) {
	type sclEntry struct {
		key  packed.BICKey
		list uint16
	}
	entries := make([]sclEntry, 0, len(scl))
	d := &sclDirectory{}
	lists := map[string]uint16{}
	for bic, schemes := range scl {
		key, ok := packed.MakeBICKey(bic)
		if !ok {
			return nil, fmt.Errorf("invalid BIC %q", bic)
		}
		var name strings.Builder
		for _, s := range schemes {
			name.WriteString(string(s))
			name.WriteByte(0)
		}
		list, ok := lists[name.String()]
		if !ok {
			if len(d.lists) > math.MaxUint16 {
				return nil, fmt.Errorf("too many distinct scheme lists")
			}
			list = uint16(len(d.lists))
			lists[name.String()] = list
			d.lists = append(d.lists, append([]SEPAScheme(nil), schemes...))
		}
		entries = append(entries, sclEntry{key, list})
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	d.keys = make([]packed.BICKey, len(entries))
	d.listIDs = make([]uint16, len(entries))
	for i, e := range entries {
		d.keys[i], d.listIDs[i] = e.key, e.list
	}
	return d, nil
}

func (r *registry) loadSCL() (*sclDirectory, error) {
	r.sclOnce.Do(func() {
		files, err := r.listFiles("scl.json")
		if err != nil {
			r.sclErr = err
			return
		}
		scl := map[string][]SEPAScheme{}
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
				scl[k] = v
			}
		}
		r.scl, r.sclErr = newSCLDirectory(scl)
	})
	return r.scl, r.sclErr
}

// IBANSpecByCountry returns the IBAN specification of countryCode, or an error
// matching ErrInvalidCountryCode if the country has none. The result is a copy that the
// caller may modify.
func IBANSpecByCountry(countryCode string) (*IBANSpec, error) {
	return cloneSpec(defaultRegistry.ibanSpec(clean(countryCode)))
}

// cloneSpec returns a copy of spec, so that callers can't modify the registry.
func cloneSpec(spec *IBANSpec, err error) (*IBANSpec, error) {
	if err != nil {
		return nil, err
	}
	c := *spec
	c.Positions = make(map[Component]Range, len(spec.Positions))
	for k, v := range spec.Positions {
		c.Positions[k] = v
	}
	return &c, nil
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

// BanksByCountry returns all banks of countryCode, including the retired ones. Like every
// lookup of this package, it returns copies of the records that the caller may modify.
func BanksByCountry(countryCode string) []*Bank {
	return defaultRegistry.countryBanks(clean(countryCode)).all()
}

// BanksByCode returns the banks of bankCode in countryCode, or nil.
func BanksByCode(countryCode, bankCode string) []*Bank {
	return defaultRegistry.countryBanks(clean(countryCode)).withCode(clean(bankCode))
}

// BanksByBIC returns the banks of bic, or nil.
//
// A BIC without branch code and the same BIC with the branch code "XXX" find the same
// banks, and the BIC of a merged bank finds the bank codes it was listed with. Only the
// registry of the BIC's own country is searched.
func BanksByBIC(bic string) []*Bank {
	bic = clean(bic)
	return defaultRegistry.countryBanks(slice(bic, 4, 6)).withBIC(canonicalBIC(bic))
}

// sepaSchemesOf returns the SEPA schemes of bic and whether the SCL directory lists it.
func sepaSchemesOf(bic string) ([]SEPAScheme, bool) {
	scl, err := defaultRegistry.loadSCL()
	if err != nil {
		return nil, false
	}
	return scl.lookup(canonicalBIC(upperASCII(bic)))
}

// BankCountries returns the codes of the countries that have a bank registry.
func BankCountries() []string {
	_, countries := defaultRegistry.bankEntries()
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
