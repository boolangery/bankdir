package updater

import (
	"context"
	"fmt"
	"regexp"
	"strings"
)

// Germany: Deutsche Bundesbank, bank sort codes ("Bankleitzahlen") with their checksum
// methods. The fixed-width file is linked from a download page.
const deURL = "https://www.bundesbank.de/de/aufgaben/unbarer-zahlungsverkehr/serviceangebot/bankleitzahlen"

func init() { register(&Source{Name: "de", URL: deURL, Run: runDE}) }

var deFields = []struct {
	name   string
	length int
}{
	{"bank_code", 8}, {"feature", 1}, {"name", 58}, {"postal_code", 5}, {"place", 35},
	{"short_name", 27}, {"pan", 5}, {"bic", 11}, {"check_digit_method", 2}, {"record_number", 6},
	{"mod_number", 1}, {"deletion_flag", 1}, {"successor_bank_code", 8},
}

var (
	deDownloadPage = regexp.MustCompile(`download-bankleitzahlen`)
	deDataFile     = regexp.MustCompile(`blz-aktuell-txt-data\.txt`)
	// The Bundesbank marks the names of bank codes that a merger made obsolete with the
	// suffix "-alt-" ("old"). The status of a retired code says as much.
	deOldSuffix = regexp.MustCompile(`\s*-alt-?\s*$`)
)

type deRecord map[string]string

func runDE(ctx context.Context, r *Run) error {
	download, err := r.link(ctx, deURL, deDownloadPage)
	if err != nil {
		return err
	}
	url, err := r.link(ctx, download, deDataFile)
	if err != nil {
		return err
	}
	r.Logf("Using %s", url)
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return err
	}
	records := parseDE(Latin1(resp.Body))
	if err := MinRecords(len(records), 3000, "records"); err != nil {
		return err
	}
	return r.WriteBanks("DE", "bundesbank", processDE(records, r.Previous("DE"), r.Logf))
}

// parseDE splits the fixed-width records. The widths count characters, not bytes.
func parseDE(raw string) []deRecord {
	var out []deRecord
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		runes := []rune(line)
		rec := deRecord{}
		offset := 0
		for _, f := range deFields {
			end := offset + f.length
			if offset > len(runes) {
				offset = len(runes)
			}
			if end > len(runes) {
				end = len(runes)
			}
			rec[f.name] = strings.TrimSpace(string(runes[offset:end]))
			offset += f.length
		}
		out = append(out, rec)
	}
	return out
}

func deEntry(rec deRecord) Bank {
	return Bank{
		Code:     rec["bank_code"],
		Name:     rec["name"],
		Short:    rec["short_name"],
		BIC:      rec["bic"],
		Primary:  rec["feature"] == "1",
		Checksum: rec["check_digit_method"],
	}
}

// deAlias returns old as a merged bank code that resolves to the head office successor.
// Account codes issued under the retired code were computed with that bank's checksum
// method, so it is kept, while name and BIC are taken from the successor.
func deAlias(old, successor Bank) Bank {
	e := successor
	e.Code = old.Code
	e.Primary = false
	e.Checksum = old.Checksum
	e.Status = Merged
	e.Successor = old.Successor
	e.LegacyName, e.LegacyBIC = "", ""
	// A previous alias already carries the successor's name and BIC, and its own ones as
	// legacy name and BIC.
	isAlias := old.BankStatus() == Merged || old.LegacyName != "" || old.LegacyBIC != ""
	name, bic := old.Name, old.BIC
	if isAlias {
		name, bic = old.LegacyName, old.LegacyBIC
	}
	if name != "" && name != successor.Name {
		e.LegacyName = name
	}
	if bic != "" && bic != successor.BIC {
		e.LegacyBIC = bic
	}
	return e
}

func deDropOldSuffix(e Bank) Bank {
	if e.BankStatus() == Active {
		return e
	}
	// A merged code carries the successor's names, which are left as they are.
	if e.LegacyName != "" {
		e.LegacyName = deOldSuffix.ReplaceAllString(e.LegacyName, "")
	} else {
		e.Name = deOldSuffix.ReplaceAllString(e.Name, "")
		if e.Short != "" {
			e.Short = deOldSuffix.ReplaceAllString(e.Short, "")
		}
	}
	return e
}

func deResolve(code string, successors map[string]string, heads map[string]Bank) (Bank, bool) {
	seen := map[string]bool{}
	for {
		next, ok := successors[code]
		if !ok || seen[code] {
			break
		}
		seen[code] = true
		code = next
	}
	b, ok := heads[code]
	return b, ok
}

// processDE builds the registry from the Bundesbank records and the previous registry.
//
// A bank code that is announced for deletion together with a successor becomes an alias
// of the successor's head office. The Bundesbank only lists the successor until the code is
// deleted, so the aliases are carried over from the previous registry afterwards. Deleted
// codes without a successor are kept as delisted banks, but only the head office and only
// if its checksum method is known.
func processDE(all []deRecord, previous []Bank, logf func(string, ...any)) []Bank {
	var records []deRecord
	for _, rec := range all {
		if rec["bank_code"] != "" && rec["bic"] != "" {
			records = append(records, rec)
		}
	}
	successors := map[string]string{}
	for _, rec := range records {
		if s := rec["successor_bank_code"]; rec["deletion_flag"] == "1" && s != "" && s != "00000000" {
			successors[rec["bank_code"]] = s
		}
	}
	heads := map[string]Bank{}
	for _, rec := range records {
		if _, merged := successors[rec["bank_code"]]; rec["feature"] == "1" && !merged {
			heads[rec["bank_code"]] = deEntry(rec)
		}
	}
	var registry []Bank
	for _, rec := range records {
		code := rec["bank_code"]
		succ, merged := successors[code]
		switch {
		case !merged:
			registry = append(registry, deEntry(rec))
		case rec["feature"] == "1":
			e := deEntry(rec)
			e.Successor = succ
			if head, ok := deResolve(code, successors, heads); ok {
				registry = append(registry, deAlias(e, head))
			} else {
				logf("Successor of %s not found, keeping %s", code, rec["name"])
				registry = append(registry, Retire(e, Merged))
			}
		}
	}
	logf("Fetched %d bank records, %d merged bank codes", len(registry), len(successors))

	current := map[string]bool{}
	for _, e := range registry {
		current[e.Code] = true
	}
	carried := 0
	for _, old := range previous {
		if current[old.Code] {
			continue
		}
		switch {
		case old.Successor != "":
			// Refresh the alias in case its successor has been renamed or merged itself.
			if head, ok := deResolve(old.Successor, successors, heads); ok {
				registry = append(registry, deAlias(old, head))
			} else {
				registry = append(registry, old)
			}
		case old.Primary && old.Checksum != "":
			// Deleted banks are only kept if their account codes can still be validated.
			registry = append(registry, Retire(old, Delisted))
		default:
			continue
		}
		carried++
	}
	logf("Kept %d retired bank codes", carried)
	for i := range registry {
		registry[i] = deDropOldSuffix(registry[i])
	}
	sortBanks(registry)
	return registry
}

// --- Switzerland and Liechtenstein: SIX bank master ---

const sixURL = "https://api.six-group.com/api/epcd/bankmaster/v3/bankmaster.json"

func init() {
	register(&Source{Name: "ch", URL: sixURL, Run: runCH})
	register(&Source{Name: "li", URL: sixURL, Run: runLI})
}

type sixEntry struct {
	EntryType string `json:"entryType"`
	Country   string `json:"country"`
	Name      string `json:"bankOrInstitutionName"`
	Town      string `json:"townName"`
	IID       any    `json:"iid"`
	IIDType   string `json:"iidType"`
	BIC       string `json:"bic"`
	NewIID    any    `json:"newIid"`
}

func (r *Run) sixEntries(ctx context.Context) ([]sixEntry, error) {
	v, err := r.Cached("six", func() (any, error) {
		var doc struct {
			Entries []sixEntry `json:"entries"`
		}
		err := r.getJSON(ctx, sixURL, &doc)
		return doc.Entries, err
	})
	if err != nil {
		return nil, err
	}
	return v.([]sixEntry), nil
}

func runCH(ctx context.Context, r *Run) error {
	entries, err := r.sixEntries(ctx)
	if err != nil {
		return err
	}
	previous := r.Previous("CH")
	banks, err := processCH(entries, previous)
	if err != nil {
		return err
	}
	merged, err := Merge(banks, previous, nil, r.Logf)
	if err != nil {
		return err
	}
	return r.WriteBanks("CH", "six", merged)
}

func processCH(entries []sixEntry, previous []Bank) ([]Bank, error) {
	var out []Bank
	byIID := map[string]Bank{}
	for _, e := range entries {
		// Every participant in Swiss payments, including foreign-based banks, except the
		// Liechtenstein banks, which have their own registry.
		if e.EntryType != "BankMaster" || e.Country == "LI" {
			continue
		}
		name := e.Name
		if name == "UBS Switzerland AG" {
			name += " - " + e.Town
		}
		b := Bank{Code: zfill(anyString(e.IID), 5), BIC: cleanBIC(e.BIC), Name: name, Short: e.Name, Primary: e.IIDType == "HEADQUARTERS"}
		byIID[anyString(e.IID)] = b
		out = append(out, b)
	}
	// Merged institutes are listed as BankMasterConcatenated records that only carry the
	// retired IID and its successor; keep them as aliases of the successor.
	known := map[string]Bank{}
	for _, p := range previous {
		known[p.Code] = p
	}
	for _, e := range entries {
		if e.EntryType != "BankMasterConcatenated" {
			continue
		}
		succ, ok := byIID[anyString(e.NewIID)]
		if !ok {
			continue
		}
		code := zfill(anyString(e.IID), 5)
		var prev *Bank
		if p, ok := known[code]; ok {
			prev = &p
		}
		out = append(out, Alias(succ, code, prev))
	}
	return out, MinRecords(len(out), 500, "records")
}

func runLI(ctx context.Context, r *Run) error {
	entries, err := r.sixEntries(ctx)
	if err != nil {
		return err
	}
	var out []Bank
	for _, e := range entries {
		if e.EntryType != "BankMaster" || e.Country != "LI" {
			continue
		}
		out = append(out, Bank{Code: zfill(anyString(e.IID), 5), BIC: cleanBIC(e.BIC), Name: e.Name, Primary: e.IIDType == "HEADQUARTERS"})
	}
	if err := MinRecords(len(out), 10, "records"); err != nil {
		return err
	}
	return r.mergeAndWrite("LI", "six", out, nil)
}

// --- Slovenia: Banka Slovenije, national identifiers of payment service providers ---

const siURL = "https://www.bsi.si/sl/d/seznam-identifikacijskih-oznak-pps"

func init() { register(&Source{Name: "si", URL: siURL, Run: runSI}) }

// Bank code prefix of a merged institute -> prefix of its successor: SKB banka (03),
// Abanka (05, 06) merged into Nova KBM, which became OTP banka (04) in August 2024. The
// legacy BICs are kept here, as neither the list nor the registry has them anymore.
var (
	siRetiredPrefixes = map[string]string{"03": "04", "05": "04", "06": "04"}
	siLegacyBICs      = map[string]string{"03": "SKBASI2X", "05": "ABANSI2X", "06": "ABANSI2X"}
)

func runSI(ctx context.Context, r *Run) error {
	resp, err := r.Client.Get(ctx, siURL)
	if err != nil {
		return err
	}
	rows, err := parseCSV(CP1250(resp.Body), ';')
	if err != nil {
		return err
	}
	previous := r.Previous("SI")
	banks, err := processSI(rows, previous)
	if err != nil {
		return err
	}
	merged, err := Merge(banks, previous, nil, r.Logf)
	if err != nil {
		return err
	}
	return r.WriteBanks("SI", "bsi", merged)
}

func processSI(rows [][]string, previous []Bank) ([]Bank, error) {
	var out []Bank
	for i, row := range rows {
		if i == 0 || !nonEmpty(row) {
			continue
		}
		out = append(out, bank(Cell(row, 0), Cell(row, 5), Cell(row, 1)))
	}
	if err := MinRecords(len(out), 500, "records"); err != nil {
		return nil, err
	}
	// Codes of merged institutes disappear from the list, but IBANs carrying them stay in
	// circulation: keep them as merged aliases of the successor.
	current := map[string]bool{}
	for _, b := range out {
		current[b.Code] = true
	}
	successors := map[string]Bank{}
	for prefix, succ := range siRetiredPrefixes {
		for _, b := range out {
			if strings.HasPrefix(b.Code, succ) {
				successors[prefix] = b
				break
			}
		}
		if _, ok := successors[prefix]; !ok {
			return nil, fmt.Errorf("successor %s of the bank codes %s not found", succ, prefix)
		}
	}
	for _, p := range previous {
		if len(p.Code) < 2 || current[p.Code] {
			continue
		}
		prefix := p.Code[:2]
		succ, ok := successors[prefix]
		if !ok {
			continue
		}
		prev := p
		a := Alias(succ, p.Code, &prev)
		if a.LegacyBIC == "" {
			a.LegacyBIC = siLegacyBICs[prefix]
		}
		out = append(out, a)
	}
	return out, nil
}
