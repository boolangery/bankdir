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
// The data is published by GLEIF under the CC0 license and updated weekly by
// cmd/schwifty-update.
package bicdir

import (
	_ "embed"
	"encoding/json"
	"sort"
	"strings"
	"sync"
)

//go:embed data/bics.json
var raw []byte

// Institution is the holder of a BIC.
type Institution struct {
	BIC     string `json:"bic"`
	LEI     string `json:"lei"`
	Name    string `json:"name"`    // legal name
	Country string `json:"country"` // ISO 3166-1 alpha-2 code of the legal address
	City    string `json:"city"`    // city of the legal address
	Status  string `json:"status"`  // status of the LEI record; empty means active
}

// Active reports whether the LEI record of the institution is active.
func (i Institution) Active() bool { return i.Status == "" || i.Status == "ACTIVE" }

var (
	once  sync.Once
	all   []Institution
	byBIC map[string]int
	byLEI map[string][]int
)

func load() {
	once.Do(func() {
		_ = json.Unmarshal(raw, &all)
		byBIC = make(map[string]int, len(all))
		byLEI = make(map[string][]int, len(all))
		for i, inst := range all {
			byBIC[canonical(inst.BIC)] = i
			byLEI[inst.LEI] = append(byLEI[inst.LEI], i)
		}
	})
}

// canonical returns the 8-character form of the BIC of a primary office.
func canonical(bic string) string {
	bic = strings.ToUpper(strings.Join(strings.Fields(bic), ""))
	if len(bic) == 11 && strings.HasSuffix(bic, "XXX") {
		return bic[:8]
	}
	return bic
}

// Lookup returns the institution of a BIC. A BIC without branch code and the same BIC
// with the branch code "XXX" are the same. For a branch BIC that the directory doesn't
// list, the institution of its primary office is returned.
func Lookup(bic string) (Institution, bool) {
	load()
	c := canonical(bic)
	if i, ok := byBIC[c]; ok {
		return all[i], true
	}
	if len(c) == 11 {
		if i, ok := byBIC[c[:8]]; ok {
			return all[i], true
		}
	}
	return Institution{}, false
}

// ByLEI returns the BICs of an institution, identified by its Legal Entity Identifier.
func ByLEI(lei string) []Institution {
	load()
	var out []Institution
	for _, i := range byLEI[strings.ToUpper(strings.TrimSpace(lei))] {
		out = append(out, all[i])
	}
	return out
}

// ByCountry returns the institutions whose BIC has the given country code, sorted by BIC.
func ByCountry(country string) []Institution {
	load()
	country = strings.ToUpper(country)
	var out []Institution
	for _, inst := range all {
		if len(inst.BIC) >= 6 && inst.BIC[4:6] == country {
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].BIC < out[j].BIC })
	return out
}

// Len returns the number of BICs in the directory.
func Len() int {
	load()
	return len(all)
}
