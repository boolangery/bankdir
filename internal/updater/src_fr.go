package updater

import (
	"context"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
	"unicode"
)

// France and Monaco: REGAFI, the register of the Autorité de contrôle prudentiel et de
// résolution, lists every authorized institution with its bank codes (codes
// interbancaires) and LEI, but no BICs. The BICs are taken from GLEIF's BIC-to-LEI mapping,
// preferring the ones the SCL directory lists as reachable for SEPA payments.
const regafiURL = "https://www.regafi.fr/api/explore/v2.1/catalog/datasets/prd-banque-entites/exports/json"

func init() { register(&Source{Name: "fr", URL: regafiURL, Run: runFR}) }

// Holding companies have bank codes, but don't keep accounts.
var frHoldings = map[string]bool{"Compagnie financière holding": true, "Compagnie holding d'investissement": true}

type regafiEntity struct {
	ID              string   `json:"id_referentiel"`
	Categorie       []string `json:"categorie"`
	CIB             string   `json:"cib"`
	LEI             string   `json:"lei"`
	Denomination    string   `json:"denomination"`
	NomsCommerciaux string   `json:"nom_commerciaux"`
	Sigle           string   `json:"sigle"`
	Pays            string   `json:"pays"`
}

// UnmarshalJSON tolerates the fields being null, numbers or JSON-encoded strings.
func (e *regafiEntity) UnmarshalJSON(data []byte) error {
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	str := func(k string) string {
		switch v := raw[k].(type) {
		case string:
			return v
		case nil:
			return ""
		default:
			b, _ := json.Marshal(v)
			return string(b)
		}
	}
	e.ID, e.CIB, e.LEI = anyString(raw["id_referentiel"]), str("cib"), str("lei")
	e.Denomination, e.NomsCommerciaux = str("denomination"), str("nom_commerciaux")
	e.Sigle, e.Pays = str("sigle"), str("pays")
	switch v := raw["categorie"].(type) {
	case []any:
		for _, c := range v {
			e.Categorie = append(e.Categorie, anyString(c))
		}
	case string:
		if v != "" {
			e.Categorie = []string{v}
		}
	}
	return nil
}

func (e *regafiEntity) names() []string {
	out := []string{e.Denomination}
	var v any
	if json.Unmarshal([]byte(e.NomsCommerciaux), &v) == nil {
		switch x := v.(type) {
		case map[string]any:
			var keys []string
			for k := range x {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			out = append(out, keys...)
		case []any:
			for _, s := range x {
				out = append(out, anyString(s))
			}
		}
	}
	if e.Sigle != "" {
		out = append(out, e.Sigle)
	}
	return out
}

func frBankCodes(entities []regafiEntity) (map[string]*regafiEntity, error) {
	out := map[string]*regafiEntity{}
	for i := range entities {
		e := &entities[i]
		holding := true
		for _, c := range e.Categorie {
			if !frHoldings[c] {
				holding = false
			}
		}
		if holding {
			continue
		}
		var cibs []struct {
			Code any `json:"code"`
		}
		if e.CIB == "" {
			continue
		}
		if err := json.Unmarshal([]byte(e.CIB), &cibs); err != nil {
			continue
		}
		for _, c := range cibs {
			out[anyString(c.Code)] = e
		}
	}
	return out, MinRecords(len(out), 700, "bank codes")
}

var (
	frFold      = strings.NewReplacer("Œ", "OE", "œ", "OE", "Æ", "AE", "æ", "AE", "ß", "SS")
	frNonAlnum  = regexp.MustCompile(`[^A-Z0-9 ]`)
	frLegalForm = regexp.MustCompile(`\b(SA|S A|SAS|SCA|SE|SOCIETE ANONYME|SOCIETE|COOPERATIVE|BANQUE)\b`)
)

// foldAccents replaces accented Latin letters by their base letter.
func foldAccents(s string) string {
	const from = "ÀÁÂÃÄÅàáâãäåÇçÈÉÊËèéêëÌÍÎÏìíîïÑñÒÓÔÕÖØòóôõöøÙÚÛÜùúûüÝýÿ"
	const to = "AAAAAAaaaaaaCcEEEEeeeeIIIIiiiiNnOOOOOOooooooUUUUuuuuYyy"
	fromR, toR := []rune(from), []rune(to)
	m := make(map[rune]rune, len(fromR))
	for i, r := range fromR {
		m[r] = toR[i]
	}
	var b strings.Builder
	for _, r := range frFold.Replace(s) {
		if t, ok := m[r]; ok {
			r = t
		}
		if r > unicode.MaxASCII {
			continue
		}
		b.WriteRune(r)
	}
	return b.String()
}

func frNormalize(name string) string {
	n := strings.ToUpper(foldAccents(name))
	n = frNonAlnum.ReplaceAllString(n, " ")
	// Matches of the legal forms can overlap ("S A"), so apply until nothing changes.
	for {
		m := frLegalForm.ReplaceAllString(n, " ")
		if m == n {
			break
		}
		n = m
	}
	return strings.Join(strings.Fields(n), " ")
}

// frPreference orders BICs: French before foreign ones, the primary office before branches.
func frPreferenceLess(a, b string) bool {
	fa, fb := slice2(a, 4, 6) != "FR", slice2(b, 4, 6) != "FR"
	if fa != fb {
		return !fa
	}
	if (len(a) != 8) != (len(b) != 8) {
		return len(a) == 8
	}
	return a < b
}

func slice2(s string, i, j int) string {
	if j > len(s) {
		return ""
	}
	return s[i:j]
}

func minBy(items []string, less func(a, b string) bool) string {
	best := items[0]
	for _, it := range items[1:] {
		if less(it, best) {
			best = it
		}
	}
	return best
}

type frSelector struct {
	bicsByLEI map[string][]string
	scl       map[string]sclEntry
	known     map[string]string
	byName    map[string][]string
}

func newFRSelector(entities []regafiEntity, bicsByLEI map[string][]string, scl map[string]sclEntry, known map[string]string) *frSelector {
	s := &frSelector{bicsByLEI: bicsByLEI, scl: scl, known: known, byName: map[string][]string{}}
	claimed := map[string]bool{}
	for _, bics := range bicsByLEI {
		for _, b := range bics {
			claimed[b] = true
		}
	}
	byName := map[string]map[string]bool{}
	for i := range entities {
		for _, n := range entities[i].names() {
			key := frNormalize(n)
			if byName[key] == nil {
				byName[key] = map[string]bool{}
			}
			byName[key][entities[i].ID] = true
		}
	}
	candidates := map[string]map[string]bool{}
	for bic, e := range scl {
		cc := slice2(bic, 4, 6)
		if (cc != "FR" && cc != "MC") || claimed[bic] || claimed[slice2(bic, 0, 8)] {
			continue
		}
		for id := range byName[frNormalize(e.Name)] {
			if candidates[id] == nil {
				candidates[id] = map[string]bool{}
			}
			candidates[id][bic] = true
		}
	}
	// A name match is only trusted if the BIC matches a single entity.
	owners := map[string]int{}
	for _, bics := range candidates {
		for b := range bics {
			owners[b]++
		}
	}
	for id, bics := range candidates {
		var list []string
		for b := range bics {
			if owners[b] == 1 {
				list = append(list, b)
			}
		}
		sort.Strings(list)
		if len(list) > 0 {
			s.byName[id] = list
		}
	}
	return s
}

// select chooses the BIC of a bank code: the entity's own BIC from GLEIF that the SCL
// directory lists as reachable (the previously known one if it is among them), then the
// previously known BIC, then any other BIC of the entity, then a BIC of the SCL directory
// whose name matches the entity.
func (s *frSelector) selectBIC(code string, e *regafiEntity) (string, string) {
	bics := s.bicsByLEI[e.LEI]
	if e.LEI == "" {
		bics = nil
	}
	var reachable []string
	for _, b := range bics {
		if _, ok := s.scl[b]; ok {
			reachable = append(reachable, b)
		} else if _, ok := s.scl[slice2(b, 0, 8)]; ok {
			reachable = append(reachable, b)
		}
	}
	known, isKnown := s.known[code]
	if len(reachable) > 0 {
		for _, b := range reachable {
			if isKnown && b == known {
				return known, "SCL directory"
			}
		}
		return minBy(reachable, func(a, b string) bool {
			_, ina := s.scl[a]
			_, inb := s.scl[b]
			if ina != inb {
				return ina
			}
			return frPreferenceLess(a, b)
		}), "SCL directory"
	}
	if isKnown {
		return known, "previous registry"
	}
	if len(bics) > 0 {
		return minBy(bics, func(a, b string) bool {
			if locationRank(a) != locationRank(b) {
				return locationRank(a) > locationRank(b)
			}
			return frPreferenceLess(a, b)
		}), "GLEIF"
	}
	if m := s.byName[e.ID]; len(m) > 0 {
		return minBy(m, frPreferenceLess), "name"
	}
	return "", "none"
}

// frKnownBICs returns the BIC of the primary record of every bank code of the registries.
func frKnownBICs(registries ...[]Bank) map[string]string {
	known := map[string]string{}
	for _, reg := range registries {
		records := map[string][]Bank{}
		var codes []string
		for _, b := range reg {
			if b.BIC == "" {
				continue
			}
			if _, ok := records[b.Code]; !ok {
				codes = append(codes, b.Code)
			}
			records[b.Code] = append(records[b.Code], b)
		}
		for _, code := range codes {
			if _, ok := known[code]; ok {
				continue
			}
			best := records[code][0]
			for _, b := range records[code][1:] {
				if b.Primary != best.Primary {
					if b.Primary {
						best = b
					}
					continue
				}
				if frPreferenceLess(b.BIC, best.BIC) {
					best = b
				}
			}
			known[code] = canonical(best.BIC)
		}
	}
	return known
}

func runFR(ctx context.Context, r *Run) error {
	var entities []regafiEntity
	if err := r.getJSON(ctx, regafiURL, &entities); err != nil {
		return err
	}
	codes, err := frBankCodes(entities)
	if err != nil {
		return err
	}
	mapping, err := r.gleifMapping(ctx)
	if err != nil {
		return err
	}
	bicsByLEI := map[string][]string{}
	var bics []string
	for bic := range mapping {
		bics = append(bics, bic)
	}
	sort.Strings(bics)
	for _, bic := range bics {
		bicsByLEI[mapping[bic]] = append(bicsByLEI[mapping[bic]], canonical(bic))
	}
	scl, err := r.sclDirectory(ctx)
	if err != nil {
		return err
	}
	previous := map[string][]Bank{"FR": r.Previous("FR"), "MC": r.Previous("MC")}
	known := frKnownBICs(previous["FR"], previous["MC"], r.ManualBanks("FR"), r.ManualBanks("MC"))
	sel := newFRSelector(entities, bicsByLEI, scl, known)

	var sorted []string
	for code := range codes {
		sorted = append(sorted, code)
	}
	sort.Strings(sorted)
	registries := map[string][]Bank{}
	bySource := map[string]int{}
	for _, code := range sorted {
		e := codes[code]
		bic, source := sel.selectBIC(code, e)
		bySource[source]++
		country := "FR"
		if e.Pays == "MONACO" {
			country = "MC"
		}
		registries[country] = append(registries[country], Bank{Code: code, BIC: bic, Name: e.Denomination, Primary: true})
	}
	r.Logf("BICs by source: %v", bySource)
	for _, country := range []string{"FR", "MC"} {
		if err := r.mergeAndWrite(country, "regafi", registries[country], nil); err != nil {
			return err
		}
	}
	return nil
}
