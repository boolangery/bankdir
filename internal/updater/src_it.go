package updater

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Italy: Banca d'Italia's registers of banks, e-money institutions and payment
// institutions. They can be queried as of any date, which yields both the active
// institutions and those that have ceased since itFirstYear. The registers have no BICs;
// they are taken from GLEIF, whose LEI records carry the same Italian tax code.
const (
	giavaURL    = "https://infostat.bancaditalia.it/GIAVAInquiry-public/ng/"
	itFirstYear = 2008
)

func init() { register(&Source{Name: "it", URL: giavaURL, Run: runIT}) }

var itBoards = [][2]string{
	{"001", "ALBO DELLE BANCHE"},
	{"016", "ALBO IMEL ITA EX 114-QUATER"},
	{"012", "ALBO IP ART.114-SEPTIES TUB"},
}

var (
	// The history of an institution that has ceased names the bank it was absorbed into,
	// merged with or sold its business to, e.g. "Incorporazione in 3069 - INTESA SANPAOLO".
	itSuccession = regexp.MustCompile(`^(?:Incorporazione in|Fusione con|Cessione attivita' e passivita' a) (\d+) - `)
	// Causes of cancellation after which the institution has no successor.
	itClosingCauses = map[string]bool{"001": true, "002": true, "003": true, "004": true, "008": true, "012": true}
)

// itSplitBankName splits a registered name into the full name and the short name, if it
// names one (e.g. "... (IN FORMA ABBREVIATA CARIFERMO S.P.A.)").
func itSplitBankName(s string) (string, string) {
	patterns := []string{`IN FORMA ABBREVIATA`, `IN FORMA CONTRATTA`, `IN BREVE`, `IN SIGLA`, `ABBR\.?`, `O IN FORMA ABBREVIATA`, `OVVERO`}
	type match struct {
		start   int
		pattern string
		short   string
	}
	var matches []match
	for _, p := range patterns {
		if p == `OVVERO` {
			re := regexp.MustCompile(p + ` ([^(]*?) O`)
			if loc := re.FindStringSubmatchIndex(s); loc != nil {
				matches = append(matches, match{loc[0], p, s[loc[2]:loc[3]]})
			}
			continue
		}
		// pattern, a space and the shortest text up to "(", "," or the end.
		re := regexp.MustCompile(p + ` `)
		loc := re.FindStringIndex(s)
		if loc == nil {
			continue
		}
		start := loc[1]
		end := len(s)
		for j := start; j <= len(s); j++ {
			rest := strings.TrimLeft(s[j:], " \t\n\r\f\v")
			if rest == "" || rest[0] == '(' || rest[0] == ',' {
				end = j
				break
			}
		}
		matches = append(matches, match{loc[0], p, s[start:end]})
	}
	if len(matches) > 0 {
		// The short name is taken from the pattern that comes first in the list, the full
		// name ends before the first of the patterns in the text.
		short := strings.TrimRight(strings.TrimSpace(matches[0].short), ")")
		first := matches[0]
		for _, m := range matches[1:] {
			if m.start < first.start {
				first = m
			}
		}
		full := s[:first.start]
		for _, end := range []string{"O", first.pattern} {
			// The word boundary keeps a trailing O of the name itself, e.g. of MILANO.
			full = regexp.MustCompile(`\s*\b`+end+`\s*$`).ReplaceAllString(full, "")
			full = strings.TrimRight(full, " (")
		}
		if i := strings.Index(short, "OVVERO"); i >= 0 {
			short = strings.TrimSpace(short[:i])
		}
		return full, short
	}
	if i := strings.Index(s, "("); i >= 0 {
		return strings.TrimSpace(s[:i]), ""
	}
	return s, ""
}

type itRecord map[string]any

func (rec itRecord) code() string    { return zfill(anyString(rec["abiCode"]), 5) }
func (rec itRecord) name() string    { return strings.TrimSpace(anyString(rec["name"])) }
func (rec itRecord) taxCode() string { return strings.TrimLeft(anyString(rec["taxCode"]), "0") }

type itClient struct {
	r      *Run
	header http.Header
}

func (c *itClient) post(ctx context.Context, endpoint string, payload any, out any) error {
	body, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	resp, err := c.r.Client.Post(ctx, giavaURL+"api/"+endpoint, body, c.header)
	if err != nil {
		return err
	}
	return json.Unmarshal(resp.Body, out)
}

func (c *itClient) register(ctx context.Context, day time.Time) (map[string]itRecord, error) {
	var boards []map[string]any
	for _, b := range itBoards {
		boards = append(boards, map[string]any{
			"boardType": map[string]any{
				"code": b[0], "description": b[1], "type": nil, "startDate": "1936-12-31", "endDate": "9999-12-31",
			},
			"inscriptionProtocol": "",
		})
	}
	payload := map[string]any{
		"searchElement": map[string]any{"intermediaryBoards": boards, "establishmentDate": day.Format("2006-01-02")},
		// The paging parameters are required, but the full list is returned.
		"endIndex": 30, "startIndex": 0, "rowCount": 30,
		"searchOrderItems": []any{map[string]any{"columnIndex": 1, "insertedIndexColumn": 1, "dataField": "abiCode", "descending": false}},
	}
	var records []itRecord
	if err := c.post(ctx, "searchAllIntermediaries", payload, &records); err != nil {
		return nil, err
	}
	out := map[string]itRecord{}
	for _, rec := range records {
		if anyString(rec["abiCode"]) != "" {
			out[rec.code()] = rec
		}
	}
	return out, nil
}

// cessation returns the status and the successor of an institution that has ceased.
func (c *itClient) cessation(ctx context.Context, rec itRecord) (string, string, error) {
	var history []struct {
		Description string `json:"description"`
	}
	if err := c.post(ctx, "getIntermediaryHistory", map[string]any{"idIntermediary": rec["idIntermediary"]}, &history); err != nil {
		return "", "", err
	}
	successor := ""
	for _, h := range history {
		if m := itSuccession.FindStringSubmatch(h.Description); m != nil {
			successor = zfill(m[1], 5)
		}
	}
	if successor != "" {
		return Merged, successor, nil
	}
	var details struct {
		Boards []struct {
			Cause *struct {
				Code string `json:"code"`
			} `json:"cancellationCause"`
		} `json:"intermediaryBoards"`
	}
	if err := c.post(ctx, "getLegalPersonDetails", rec, &details); err != nil {
		return "", "", err
	}
	last := ""
	for _, b := range details.Boards {
		if b.Cause != nil {
			last = b.Cause.Code
		}
	}
	if itClosingCauses[last] {
		return Closed, "", nil
	}
	return Delisted, "", nil
}

// itPreferredBIC prefers connected BICs over test and passive ones, and head office BICs
// over branch ones. The branch code XXX is dropped.
func itPreferredBIC(bics []string) string {
	best := bics[0]
	for _, b := range bics[1:] {
		rb, rbest := locationRank(b), locationRank(best)
		if rb > rbest || (rb == rbest && strings.HasSuffix(b, "XXX") && !strings.HasSuffix(best, "XXX")) {
			best = b
		}
	}
	return strings.TrimSuffix(best, "XXX")
}

func itEntry(code, fullName, bic, status string) Bank {
	name, short := itSplitBankName(fullName)
	if short == "" {
		short = name
	}
	b := Bank{Code: code, BIC: bic, Name: name, Short: short, Primary: true}
	if status != Active {
		b.Status = status
	}
	return b
}

type itCeased struct{ name, status, successor string }

func runIT(ctx context.Context, r *Run) error {
	c := &itClient{r: r, header: http.Header{
		"Accept":       {"application/json, text/plain, */*"},
		"Content-Type": {"application/json"},
		"Referer":      {giavaURL},
		"Origin":       {"https://infostat.bancaditalia.it"},
	}}
	// Obtain the token and cookies required by the API.
	if _, err := r.Client.Get(ctx, giavaURL); err != nil {
		return err
	}
	for _, d := range []string{"INQ_INT_ALBI_SUB1", "INQ_INT_ALBI_SUB4"} {
		if _, err := r.Client.Post(ctx, giavaURL+"api/getElements?domainId="+d, nil, c.header); err != nil {
			return err
		}
	}
	today := time.Now().UTC().Truncate(24 * time.Hour)
	var dates []time.Time
	for y := itFirstYear; y <= today.Year(); y++ {
		dates = append(dates, time.Date(y, 1, 1, 0, 0, 0, 0, time.UTC))
	}
	dates = append(dates, today)
	registers := make([]map[string]itRecord, len(dates))
	for i, d := range dates {
		r.Logf("Getting banks as of %s", d.Format("2006-01-02"))
		reg, err := c.register(ctx, d)
		if err != nil {
			return err
		}
		registers[i] = reg
	}
	active := registers[len(registers)-1]
	if err := MinRecords(len(active), 300, "banks"); err != nil {
		return err
	}
	// Banks that have ceased keep the record of the last register that lists them.
	last := map[string]itRecord{}
	for _, reg := range registers[:len(registers)-1] {
		for code, rec := range reg {
			if _, ok := active[code]; !ok {
				last[code] = rec
			}
		}
	}
	r.Logf("Getting the cessations of %d banks", len(last))
	ceased := map[string]itCeased{}
	var ceasedCodes []string
	for code := range last {
		ceasedCodes = append(ceasedCodes, code)
	}
	sort.Strings(ceasedCodes)
	for _, code := range ceasedCodes {
		status, succ, err := c.cessation(ctx, last[code])
		if err != nil {
			return fmt.Errorf("cessation of %s: %w", code, err)
		}
		ceased[code] = itCeased{last[code].name(), status, succ}
	}

	gleifBICs, err := r.itBICsByTaxCode(ctx)
	if err != nil {
		return err
	}
	previous := r.Previous("IT")
	merged, err := Merge(processIT(active, last, ceased, gleifBICs, previous, r.Logf), previous, nil, r.Logf)
	if err != nil {
		return err
	}
	return r.WriteBanks("IT", "bancaditalia", merged)
}

// itBICsByTaxCode returns the BICs of the active Italian entities of GLEIF by tax code.
func (r *Run) itBICsByTaxCode(ctx context.Context) (map[string][]string, error) {
	mapping, err := r.gleifMapping(ctx)
	if err != nil {
		return nil, err
	}
	var bics, leis []string
	for bic, lei := range mapping {
		if slice2(bic, 4, 6) == "IT" {
			bics = append(bics, bic)
			leis = append(leis, lei)
		}
	}
	sort.Strings(bics)
	entities, err := r.gleifEntities(ctx, leis)
	if err != nil {
		return nil, err
	}
	out := map[string][]string{}
	for _, bic := range bics {
		e, ok := entities[mapping[bic]]
		if ok && e.Status == "ACTIVE" && e.RegisteredAs != "" {
			tax := strings.TrimLeft(e.RegisteredAs, "0")
			out[tax] = append(out[tax], bic)
		}
	}
	return out, nil
}

func processIT(active, last map[string]itRecord, ceased map[string]itCeased, gleifBICs map[string][]string, previous []Bank, logf func(string, ...any)) []Bank {
	// Some institutions continued under a new bank code without the history naming it.
	// The tax code identifies the legal entity, so a code that has ceased without a
	// successor is merged into the one active bank that has its tax code.
	activeByTax := map[string][]string{}
	for code, rec := range active {
		if t := rec.taxCode(); t != "" {
			activeByTax[t] = append(activeByTax[t], code)
		}
	}
	for code, c := range ceased {
		cands := activeByTax[last[code].taxCode()]
		if c.status != Merged && len(cands) == 1 {
			ceased[code] = itCeased{c.name, Merged, cands[0]}
		}
	}
	// GLEIF provides the BICs of active banks; the previous registry is the fallback and
	// the only source for the BICs of banks that have ceased.
	previousBICs := map[string]string{}
	for _, b := range previous {
		if b.BIC != "" {
			previousBICs[b.Code] = b.BIC
		}
	}
	var codes []string
	for code := range active {
		codes = append(codes, code)
	}
	sort.Strings(codes)
	var registry []Bank
	byCode := map[string]Bank{}
	sources := map[string]int{}
	for _, code := range codes {
		rec := active[code]
		bic, source := "", "none"
		if bics, ok := gleifBICs[rec.taxCode()]; ok && rec.taxCode() != "" {
			bic, source = itPreferredBIC(bics), "GLEIF"
		} else if b, ok := previousBICs[code]; ok {
			bic, source = b, "previous registry"
		}
		sources[source]++
		e := itEntry(code, rec.name(), bic, Active)
		registry = append(registry, e)
		byCode[code] = e
	}
	logf("BICs of active banks by source: %v", sources)

	resolve := func(code string) (string, bool) {
		seen := map[string]bool{code: true}
		for {
			if _, ok := active[code]; ok {
				return code, true
			}
			c, ok := ceased[code]
			if !ok || c.status != Merged || seen[c.successor] {
				return "", false
			}
			code = c.successor
			seen[code] = true
		}
	}
	var ceasedCodes []string
	for code := range ceased {
		ceasedCodes = append(ceasedCodes, code)
	}
	sort.Strings(ceasedCodes)
	statuses := map[string]int{}
	for _, code := range ceasedCodes {
		c := ceased[code]
		e := itEntry(code, c.name, previousBICs[code], c.status)
		if c.status == Merged {
			e.Successor = c.successor
			if current, ok := resolve(code); ok {
				servicer := byCode[current]
				e.LegacyName = e.Name
				e.Name, e.Short = servicer.Name, servicer.ShortName()
				if servicer.BIC != "" {
					e.BIC = servicer.BIC
				}
			}
		}
		statuses[c.status]++
		registry = append(registry, e)
	}
	logf("Banks that have ceased by status: %v", statuses)
	return registry
}
