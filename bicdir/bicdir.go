// Package bicdir is a worldwide directory of BICs, built from the open BIC-to-LEI mapping
// of the Global Legal Entity Identifier Foundation (GLEIF) and the LEI records of the
// institutions: their legal name, country and city.
//
// It covers the BICs of every country, but only those whose institution has a Legal
// Entity Identifier mapped by GLEIF, so a BIC that is not found may still exist. The
// national registries of the main package go further for the countries they cover: they
// know the domestic bank codes. The data is embedded in this package, so it only adds to
// the size of programs that import it.
//
// Inputs are normalized as in package bankdir: letters are upper-cased and spaces removed.
//
// The data is published by GLEIF under the CC0 license and updated weekly by
// cmd/bankdir-update.
package bicdir

import (
	"bytes"
	"cmp"
	_ "embed"
	"encoding/json"
	"slices"
	"sort"
	"strings"
	"sync"

	"github.com/hector-finance/bankdir/internal/packed"
)

//go:embed data/bics.json
var raw []byte

// Institution is the holder of a BIC.
type Institution struct {
	BIC         string `json:"bic"`
	LEI         string `json:"lei"`
	Name        string `json:"name"`    // legal name
	CountryCode string `json:"country"` // ISO 3166-1 alpha-2 code of the legal address
	City        string `json:"city"`    // city of the legal address
	Status      string `json:"status"`  // status of the LEI record; empty means active
}

// Active reports whether the LEI record of the institution is active.
func (i Institution) Active() bool { return i.Status == "" || i.Status == "ACTIVE" }

// directory holds the institutions in pointer-free form, so that the garbage collector
// doesn't scan it: the strings are ids in a single table (see internal/packed), which
// stores each distinct name, city and country once.
type directory struct {
	strs  packed.Strings
	recs  []record        // in file order
	keys  []packed.BICKey // canonical BICs, sorted
	byBIC []uint32        // the indexes of recs of keys
	byLEI []uint32        // indexes of recs, sorted by LEI, in file order within a LEI
}

type record struct {
	bic, lei, name, country, city, status uint32
}

var (
	once    sync.Once
	dir     *directory
	loadErr error
)

func load() *directory {
	once.Do(func() {
		// The embedded data is checked by the tests (TestEmbeddedData), so it parses. If it
		// didn't, the directory would hold the records read before the error.
		dir, loadErr = loadDirectory(raw)
	})
	return dir
}

// Preload loads the directory and returns the error met parsing it, which is not expected
// with the embedded data.
//
// The directory is otherwise loaded by the first lookup, which then takes tens of
// milliseconds. A service that cares about the latency of its first requests can call
// Preload when it starts.
func Preload() error {
	load()
	return loadErr
}

// loadDirectory builds the directory of data, the JSON array of the embedded file.
func loadDirectory(data []byte) (*directory, error) {
	var strs packed.StringsBuilder
	var recs []record
	err := decode(data, func(inst *Institution) { recs = append(recs, newRecord(&strs, inst)) })
	d := &directory{}
	d.build(strs.Strings(), append(make([]record, 0, len(recs)), recs...))
	return d, err
}

func newRecord(strs *packed.StringsBuilder, inst *Institution) record {
	return record{
		bic:     strs.Add(inst.BIC),
		lei:     strs.Add(inst.LEI),
		name:    strs.Add(inst.Name),
		country: strs.Add(inst.CountryCode),
		city:    strs.Add(inst.City),
		status:  strs.Add(inst.Status),
	}
}

func newDirectory(insts []Institution) *directory {
	d := &directory{}
	var strs packed.StringsBuilder
	recs := make([]record, len(insts))
	for i := range insts {
		recs[i] = newRecord(&strs, &insts[i])
	}
	d.build(strs.Strings(), recs)
	return d
}

func (d *directory) build(strs packed.Strings, recs []record) {
	d.strs, d.recs = strs, recs
	d.byBIC = make([]uint32, 0, len(recs))
	d.byLEI = make([]uint32, len(recs))
	keys := make([]packed.BICKey, len(recs))
	for i := range recs {
		d.byLEI[i] = uint32(i)
		// The tests check that the BICs are valid; anything else can't be found.
		var ok bool
		if keys[i], ok = packed.MakeBICKey(canonical(d.strs.Get(recs[i].bic))); ok {
			d.byBIC = append(d.byBIC, uint32(i))
		}
	}
	// The tests rule out BICs listed twice.
	slices.SortFunc(d.byBIC, func(a, b uint32) int {
		if c := cmp.Compare(keys[a], keys[b]); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
	d.keys = make([]packed.BICKey, len(d.byBIC))
	for i, rec := range d.byBIC {
		d.keys[i] = keys[rec]
	}
	// Ties are broken by index, so that an institution's BICs stay in file order.
	slices.SortFunc(d.byLEI, func(a, b uint32) int {
		if c := strings.Compare(d.lei(a), d.lei(b)); c != 0 {
			return c
		}
		return cmp.Compare(a, b)
	})
}

func (d *directory) lei(i uint32) string { return d.strs.Get(d.recs[i].lei) }

func (d *directory) institution(i uint32) Institution {
	r := &d.recs[i]
	return Institution{
		BIC:         d.strs.Get(r.bic),
		LEI:         d.strs.Get(r.lei),
		Name:        d.strs.Get(r.name),
		CountryCode: d.strs.Get(r.country),
		City:        d.strs.Get(r.city),
		Status:      d.strs.Get(r.status),
	}
}

// find returns the index of the record of a canonical BIC.
func (d *directory) find(bic string) (uint32, bool) {
	key, ok := packed.MakeBICKey(bic)
	if !ok {
		return 0, false
	}
	if i, found := slices.BinarySearch(d.keys, key); found {
		return d.byBIC[i], true
	}
	return 0, false
}

// decode calls f with each institution of data, a JSON array, without holding them all.
func decode(data []byte, f func(*Institution)) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if _, err := dec.Token(); err != nil {
		return err
	}
	for dec.More() {
		var inst Institution
		if err := dec.Decode(&inst); err != nil {
			return err
		}
		f(&inst)
	}
	_, err := dec.Token()
	return err
}

func parse(data []byte) ([]Institution, error) {
	var out []Institution
	err := json.Unmarshal(data, &out)
	return out, err
}

// upperASCII converts the ASCII letters of s to upper case. Unicode case mapping is not
// used, since it turns look-alike characters such as the dotless "ı" into ASCII letters.
func upperASCII(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' {
			return r - 'a' + 'A'
		}
		return r
	}, s)
}

// normalize upper-cases s and removes all its spaces, like package bankdir does with its
// inputs.
func normalize(s string) string { return upperASCII(strings.Join(strings.Fields(s), "")) }

// canonical returns the 8-character form of the BIC of a primary office.
func canonical(bic string) string {
	bic = normalize(bic)
	if len(bic) == 11 && strings.HasSuffix(bic, "XXX") {
		return bic[:8]
	}
	return bic
}

// Lookup returns the institution of a BIC. A BIC without branch code and the same BIC
// with the branch code "XXX" are the same. For a branch BIC that the directory doesn't
// list, the institution of its primary office is returned.
func Lookup(bic string) (Institution, bool) {
	d := load()
	c := canonical(bic)
	if i, ok := d.find(c); ok {
		return d.institution(i), true
	}
	if len(c) == 11 {
		if i, ok := d.find(c[:8]); ok {
			return d.institution(i), true
		}
	}
	return Institution{}, false
}

// ByLEI returns the directory entries, one per BIC, of the institution with the Legal
// Entity Identifier lei.
func ByLEI(lei string) []Institution {
	d := load()
	lei = normalize(lei)
	idx := d.byLEI
	lo := sort.Search(len(idx), func(i int) bool { return d.lei(idx[i]) >= lei })
	var out []Institution
	for i := lo; i < len(idx) && d.lei(idx[i]) == lei; i++ {
		out = append(out, d.institution(idx[i]))
	}
	return out
}

// ByCountry returns the institutions whose BIC has the given country code, sorted by BIC.
// The country code of the BIC can differ from Institution.CountryCode, the country of the
// legal address.
func ByCountry(countryCode string) []Institution {
	d := load()
	country := normalize(countryCode)
	var out []Institution
	for i := range d.recs {
		if bic := d.strs.Get(d.recs[i].bic); len(bic) >= 6 && bic[4:6] == country {
			out = append(out, d.institution(uint32(i)))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BIC < out[j].BIC })
	return out
}

// Len returns the number of BICs in the directory.
func Len() int {
	return len(load().recs)
}
