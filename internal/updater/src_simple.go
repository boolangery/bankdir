package updater

// Sources that publish a single file or table of bank codes.

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
)

func init() {
	register(&Source{Name: "at", URL: "https://www.oenb.at/docroot/downloads_observ/sepa-zv-vz_gesamt.csv", Run: runAT})
	register(&Source{Name: "be", URL: "https://www.nbb.be/doc/be/be/protocol/full_list_current.xlsx", Run: runBE})
	register(&Source{Name: "cz", URL: czURL, Run: runCZ})
	register(&Source{Name: "ee", URL: eeURL, Run: runEE})
	register(&Source{Name: "fi", URL: fiURL, Run: runFI})
	register(&Source{Name: "ge", URL: geURL, Run: runGE})
	register(&Source{Name: "hr", URL: hrURL, Run: runHR})
	register(&Source{Name: "hu", URL: "https://www.mnb.hu/letoltes/sht.xlsx", Run: runHU})
	register(&Source{Name: "lt", URL: ltURL, Manual: true, Run: runLT})
	register(&Source{Name: "lv", URL: lvURL, Run: runLV})
	register(&Source{Name: "nl", URL: nlURL, Run: runNL})
	register(&Source{Name: "no", URL: "https://www.bits.no/document/iban/", Run: runNO})
	register(&Source{Name: "pl", URL: plURL, Run: runPL})
	register(&Source{Name: "se", URL: seURL, Run: runSE})
	register(&Source{Name: "sk", URL: skURL, Run: runSK})
	register(&Source{Name: "ua", URL: uaBranchURL, Run: runUA})
}

// Austria: Oesterreichische Nationalbank, SEPA payment directory.
func runAT(ctx context.Context, r *Run) error {
	resp, err := r.Client.Get(ctx, sources["at"].URL)
	if err != nil {
		return err
	}
	rows, err := parseCSV(Latin1(resp.Body), ';')
	if err != nil {
		return err
	}
	banks, err := checkedAT(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("AT", "oenb", banks, nil)
}

func parseAT(rows [][]string) []Bank {
	h, cols, err := headerIndex(rows, "Bankleitzahl", "SWIFT-Code", "Bankenname", "Institutsart")
	if err != nil {
		return nil
	}
	var out []Bank
	for _, row := range rows[h+1:] {
		bic := Cell(row, cols["SWIFT-Code"])
		if bic == "" {
			continue
		}
		b := bank(zfill(Cell(row, cols["Bankleitzahl"]), 5), bic, Cell(row, cols["Bankenname"]))
		b.Primary = Cell(row, cols["Institutsart"]) == "KI"
		out = append(out, b)
	}
	return out
}

func checkedAT(rows [][]string) ([]Bank, error) {
	out := parseAT(rows)
	return out, MinRecords(len(out), 500, "records")
}

// Belgium: National Bank of Belgium, list of bank identification codes.
func runBE(ctx context.Context, r *Run) error {
	rows, err := r.xlsx(ctx, sources["be"].URL)
	if err != nil {
		return err
	}
	banks, err := parseBE(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("BE", "nbb", banks, nil)
}

func parseBE(rows [][]string) ([]Bank, error) {
	skip := map[string]bool{"NAV": true, "VRIJ": true, "NAP": true, "NYA": true, "VRIJ - LIBRE": true, "-": true}
	unassigned := map[string]bool{"VRIJ": true, "ONBESCHIKBAAR": true}
	// Institutions without a BIC (clearing houses and the like) are listed with "N/A".
	noBIC := map[string]bool{"N/A": true, "NA": true}
	var out []Bank
	// The first row is a title, the second the header.
	for i, row := range rows {
		if i < 2 || !nonEmpty(row) {
			continue
		}
		code, bic, name, second := Cell(row, 0), Cell(row, 1), Cell(row, 2), Cell(row, 3)
		if skip[strings.ToUpper(bic)] || unassigned[strings.ToUpper(name)] {
			continue
		}
		if noBIC[strings.ToUpper(strings.TrimSpace(bic))] {
			bic = ""
		}
		if name == "" {
			name = second
		}
		if isDigits(code) {
			code = zfill(code, 3)
		}
		out = append(out, bank(code, bic, name))
	}
	return out, MinRecords(len(out), 500, "records")
}

// Run off: during the run-off period after a merger the name is replaced by a note.
func czRunOff(b Bank) bool { return strings.Contains(strings.ToLower(b.Name), "doběh plateb") }

// Czech Republic: Česká národní banka, bank codes.
const czURL = "https://www.cnb.cz/cs/platebni-styk/.galleries/ucty_kody_bank/download/kody_bank_CR.csv"

func runCZ(ctx context.Context, r *Run) error {
	resp, err := r.Client.Get(ctx, czURL)
	if err != nil {
		return err
	}
	rows, err := parseCSV(UTF8(resp.Body), ';')
	if err != nil {
		return err
	}
	banks, err := parseCZ(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("CZ", "cnb", banks, czRunOff)
}

func parseCZ(rows [][]string) ([]Bank, error) {
	var out []Bank
	for i, row := range rows {
		if i == 0 || !nonEmpty(row) {
			continue
		}
		out = append(out, bank(Cell(row, 0), Cell(row, 2), Cell(row, 1)))
	}
	return out, MinRecords(len(out), 30, "records")
}

// Estonia: Eesti Pangaliit, the BIC and IBAN code of every bank.
const eeURL = "https://www.pangaliit.ee/arveldused/pankade-tunnuskoodid"

func runEE(ctx context.Context, r *Run) error {
	page, err := r.page(ctx, eeURL)
	if err != nil {
		return err
	}
	banks, err := parseEE(page)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("EE", "pangaliit", banks, nil)
}

func parseEE(page string) ([]Bank, error) {
	tables := Tables(page)
	if len(tables) == 0 {
		return nil, fmt.Errorf("bank code table not found")
	}
	var out []Bank
	for _, cells := range Rows(tables[0]) {
		// Skip the header and the payment service providers without a numeric IBAN code.
		if len(cells) < 3 || cells[2] == "" || cells[2][0] < '0' || cells[2][0] > '9' {
			continue
		}
		// Some banks have several codes, e.g. "96 / 17".
		for _, code := range strings.Split(cells[2], "/") {
			out = append(out, bank(zfill(strings.TrimSpace(code), 2), cells[1], cells[0]))
		}
	}
	return out, MinRecords(len(out), 10, "records")
}

// Finland: Finance Finland, monetary financial institution identifiers. The spreadsheet is
// renamed with every update, so it is looked up on the page.
const fiURL = "https://www.finanssiala.fi/en/topics/finnish-monetary-financial-institution-identifiers-and-bics/"

var fiLink = regexp.MustCompile(`monetary_institution_codes.*\.xlsx$`)

func runFI(ctx context.Context, r *Run) error {
	url, err := r.link(ctx, fiURL, fiLink)
	if err != nil {
		return err
	}
	r.Logf("Using %s", url)
	rows, err := r.xlsx(ctx, url)
	if err != nil {
		return err
	}
	banks, err := parseFI(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("FI", "finanssiala", banks, nil)
}

func parseFI(rows [][]string) ([]Bank, error) {
	var out []Bank
	for i, row := range rows {
		if i < 2 || Cell(row, 0) == "" {
			continue
		}
		out = append(out, bank(Cell(row, 0), Cell(row, 1), Cell(row, 2)))
	}
	return out, MinRecords(len(out), 300, "records")
}

// Georgia: National Bank of Georgia, IBAN bank codes, from the page data in __NEXT_DATA__.
const geURL = "https://nbg.gov.ge/en/payment-system/iban"

var nextDataRe = regexp.MustCompile(`(?s)<script[^>]*id="__NEXT_DATA__"[^>]*>(.*?)</script>`)

func runGE(ctx context.Context, r *Run) error {
	page, err := r.page(ctx, geURL)
	if err != nil {
		return err
	}
	banks, err := parseGE(page)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("GE", "nbg", banks, nil)
}

func parseGE(page string) ([]Bank, error) {
	m := nextDataRe.FindStringSubmatch(page)
	if m == nil {
		return nil, fmt.Errorf("page data not found")
	}
	var data struct {
		Props struct {
			InitialProps struct {
				PageProps struct {
					Dataset [][]any `json:"dataset"`
				} `json:"pageProps"`
			} `json:"initialProps"`
		} `json:"props"`
	}
	if err := jsonUnmarshal(m[1], &data); err != nil {
		return nil, err
	}
	var out []Bank
	for i, row := range data.Props.InitialProps.PageProps.Dataset {
		if i == 0 || len(row) < 3 {
			continue // header
		}
		name, bic, code := anyString(row[0]), anyString(row[1]), anyString(row[2])
		if code == "" {
			continue
		}
		out = append(out, bank(strings.ToUpper(code), bic, name))
	}
	return out, MinRecords(len(out), 10, "records")
}

// Croatia: Hrvatska narodna banka, codes of payment service providers.
const hrURL = "https://www.hnb.hr/en/core-functions/payment-system/bank-codes"

var hrLink = regexp.MustCompile(`/documents/.*payment-service-provider-codes`)

func runHR(ctx context.Context, r *Run) error {
	url, err := r.link(ctx, hrURL, hrLink)
	if err != nil {
		return err
	}
	r.Logf("Using %s", url)
	rows, err := r.xlsx(ctx, url)
	if err != nil {
		return err
	}
	banks, err := parseHR(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("HR", "hnb", banks, nil)
}

func parseHR(rows [][]string) ([]Bank, error) {
	var out []Bank
	// Three title rows and a header precede the data.
	for i, row := range rows {
		if i < 4 || !nonEmpty(row) {
			continue
		}
		// A bank that took over another one may list the BIC of the absorbed bank after its
		// own, on another line of the same cell: keep the first one.
		bic, _, _ := strings.Cut(strings.TrimSpace(Cell(row, 3)), "\n")
		out = append(out, bank(Cell(row, 2), bic, Cell(row, 1)))
	}
	return out, MinRecords(len(out), 15, "records")
}

// Hungary: Magyar Nemzeti Bank, directory of bank branch codes; the bank code is the first
// three digits of the branch code.
func runHU(ctx context.Context, r *Run) error {
	rows, err := r.xlsx(ctx, sources["hu"].URL)
	if err != nil {
		return err
	}
	banks, err := parseHU(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("HU", "mnb", banks, nil)
}

func parseHU(rows [][]string) ([]Bank, error) {
	seen := map[string]bool{}
	var out []Bank
	for i, row := range rows {
		code := Cell(row, 0)
		if i == 0 || len(code) < 3 {
			continue
		}
		code = code[:3]
		if seen[code] {
			continue
		}
		seen[code] = true
		out = append(out, bank(code, Cell(row, 1), Cell(row, 2)))
	}
	return out, MinRecords(len(out), 100, "records")
}

// Lithuania: Lietuvos bankas, branches. lb.lt rejects automated downloads, so the XML file
// is downloaded in a browser and passed with -input.
const ltURL = "https://www.lb.lt/zinynai/branches.aspx"

func runLT(ctx context.Context, r *Run) error {
	var raw []byte
	if r.Input != "" {
		data, err := readInput(r.Input)
		if err != nil {
			return err
		}
		raw = data
	} else {
		resp, err := r.Client.Get(ctx, ltURL)
		if err != nil {
			return fmt.Errorf("%w (lb.lt blocks automated downloads: download %s in a browser and pass it with -input)", err, ltURL)
		}
		raw = resp.Body
	}
	banks, err := parseLT(raw)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("LT", "lb", banks, nil)
}

// Latvia: Latvijas Banka, identification of BIC by IBAN. The bank code of a Latvian IBAN is
// the business party prefix of the BIC.
const lvURL = "https://www.bank.lv/en/operational-areas/payment-systems/identification-of-bic-by-iban"

var lvBIC = regexp.MustCompile(`^[A-Z]{4}LV[A-Z0-9]{2}([A-Z0-9]{3})?$`)

func runLV(ctx context.Context, r *Run) error {
	page, err := r.page(ctx, lvURL)
	if err != nil {
		return err
	}
	var url string
	for _, l := range Links(page, lvURL) {
		if !strings.Contains(l.Href, "bic_saraksts") {
			continue
		}
		// Prefer the link labelled "BIC list"; the page also keeps older versions.
		if strings.EqualFold(l.Text, "bic list") {
			url = l.Href
			break
		}
		if l.Href > url {
			url = l.Href
		}
	}
	if url == "" {
		return fmt.Errorf("BIC list link not found on %s", lvURL)
	}
	r.Logf("Using %s", url)
	rows, err := r.xlsx(ctx, url)
	if errors.Is(err, ErrLegacyExcel) {
		// The bank code of a Latvian IBAN is the business party prefix of the BIC, so the SCL
		// directory can stand in for a list in the old Excel format.
		r.Logf("%v; using the BICs of the SCL directory instead", err)
		dir, err := r.sclDirectory(ctx)
		if err != nil {
			return err
		}
		banks := sclBankRegistry(dir, "LV")
		if err := MinRecords(len(banks), 10, "records"); err != nil {
			return err
		}
		return r.mergeAndWrite("LV", "bank.lv", banks, nil)
	}
	if err != nil {
		return err
	}
	banks, err := parseLV(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("LV", "bank.lv", banks, nil)
}

func parseLV(rows [][]string) ([]Bank, error) {
	var out []Bank
	for _, row := range rows {
		bic := strings.ToUpper(Cell(row, 3))
		if !nonEmpty(row) || bic == "BIC" || bic == "" {
			continue
		}
		if !lvBIC.MatchString(bic) {
			return nil, fmt.Errorf("unexpected BIC %q in row %q", bic, row)
		}
		out = append(out, bank(bic[:4], bic, Cell(row, 1)))
	}
	return out, MinRecords(len(out), 10, "records")
}

// Netherlands: Betaalvereniging Nederland, BIC list. The spreadsheet is uploaded to a dated
// path with every update, so it is looked up on the page.
const nlURL = "https://www.betaalvereniging.nl/kennisbank/iban-en-bic/"

var (
	nlLink = regexp.MustCompile(`BIC-lijst-NL\.xlsx$`)
	nlBIC  = regexp.MustCompile(`^[A-Z]{4}NL[A-Z0-9]{2}([A-Z0-9]{3})?$`)
)

func runNL(ctx context.Context, r *Run) error {
	url, err := r.link(ctx, nlURL, nlLink)
	if err != nil {
		return err
	}
	r.Logf("Using %s", url)
	rows, err := r.xlsx(ctx, url)
	if err != nil {
		return err
	}
	banks, err := parseNL(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("NL", "betaalvereniging", banks, nil)
}

func parseNL(rows [][]string) ([]Bank, error) {
	header := -1
	for i, row := range rows {
		if strings.EqualFold(Cell(row, 0), "BIC") {
			header = i
			break
		}
	}
	if header < 0 {
		return nil, fmt.Errorf("header row not found in BIC list")
	}
	var out []Bank
	for _, row := range rows[header+1:] {
		bic := strings.ToUpper(Cell(row, 0))
		if !nlBIC.MatchString(bic) {
			continue
		}
		out = append(out, bank(Cell(row, 1), bic, Cell(row, 2)))
	}
	return out, MinRecords(len(out), 10, "records")
}

// Norway: Bits, IBAN bank codes.
func runNO(ctx context.Context, r *Run) error {
	rows, err := r.xlsx(ctx, sources["no"].URL)
	if err != nil {
		return err
	}
	banks, err := parseNO(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("NO", "bits", banks, nil)
}

func parseNO(rows [][]string) ([]Bank, error) {
	var out []Bank
	for i, row := range rows {
		if i == 0 || Cell(row, 0) == "" {
			continue
		}
		out = append(out, bank(Cell(row, 0), Cell(row, 1), Cell(row, 2)))
	}
	return out, MinRecords(len(out), 1000, "records")
}

// Poland: Narodowy Bank Polski, register of settlement numbers.
const plURL = "https://ewib.nbp.pl/plewibnra?dokNazwa=plewibnra.txt"

var (
	plWoundUp  = regexp.MustCompile(`(?i)\bw (likwidacji|upadłości)$`)
	plRemapBIC = map[string]string{"PLUPLPRXXX": "POLUPLPRXXX", "POLUPLPRXX": "POLUPLPRXXX", "POLUPLPR": "POLUPLPRXXX"}
)

func runPL(ctx context.Context, r *Run) error {
	resp, err := r.Client.Get(ctx, plURL)
	if err != nil {
		return err
	}
	rows, err := parseCSV(CP852(resp.Body), '\t')
	if err != nil {
		return err
	}
	banks, err := parsePL(rows)
	if err != nil {
		return err
	}
	merged, err := Merge(banks, r.Previous("PL"), nil, r.Logf)
	if err != nil {
		return err
	}
	// Banks in liquidation or bankruptcy keep a suffix to their name until their
	// settlement numbers are removed; such removed numbers are closed, not just delisted.
	for i := range merged {
		if merged[i].Status == Delisted && plWoundUp.MatchString(merged[i].Name) {
			r.Logf("Closed %s: %s", merged[i].Code, merged[i].Name)
			merged[i].Status = Closed
		}
	}
	return r.WriteBanks("PL", "nbp", merged)
}

func parsePL(rows [][]string) ([]Bank, error) {
	var out []Bank
	for _, row := range rows {
		if !nonEmpty(row) || len(row) < 20 {
			continue
		}
		bic := strings.ToUpper(Cell(row, 19))
		if m, ok := plRemapBIC[bic]; ok {
			bic = m
		}
		out = append(out, bank(Cell(row, 4), bic, Cell(row, 1)))
	}
	return out, MinRecords(len(out), 2000, "records")
}

// Sweden: Bankinfrastruktur i Sverige, IBAN ID and BIC of every clearing number range.
const seURL = "https://www.bankinfrastruktur.se/framtidens-betalningsinfrastruktur/iban-och-svenskt-nationellt-kontonummer"

var seLink = regexp.MustCompile(`\.(csv|xlsx)$`)

func runSE(ctx context.Context, r *Run) error {
	url, err := r.link(ctx, seURL, seLink)
	if err != nil {
		return err
	}
	r.Logf("Using %s", url)
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return err
	}
	var rows [][]string
	if strings.HasSuffix(url, ".xlsx") {
		rows, err = seExcelRows(resp.Body)
	} else {
		rows, err = seCSVRows(resp.Body)
	}
	if err != nil {
		return err
	}
	banks, err := parseSE(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("SE", "bankinfrastruktur", banks, nil)
}

// seCSVRows returns the name, BIC and IBAN ID of every row of the CSV table.
func seCSVRows(data []byte) ([][]string, error) {
	rows, err := parseCSV(UTF8(data), ';')
	if err != nil {
		return nil, err
	}
	var out [][]string
	for i, row := range rows {
		if i > 0 && len(row) >= 4 {
			out = append(out, row[1:4])
		}
	}
	return out, nil
}

// seExcelRows returns the name, BIC and IBAN ID of the rows of the clearing number master
// table that have an IBAN conversion method.
func seExcelRows(data []byte) ([][]string, error) {
	rows, err := ReadXLSX(data)
	if err != nil {
		return nil, err
	}
	h, cols, err := headerIndex(rows, "Aktör", "BIC", "IBAN ID", "Metod IBAN konvertering")
	if err != nil {
		return nil, err
	}
	var out [][]string
	for _, row := range rows[h+1:] {
		if Cell(row, cols["Metod IBAN konvertering"]) == "" {
			continue
		}
		out = append(out, []string{Cell(row, cols["Aktör"]), Cell(row, cols["BIC"]), Cell(row, cols["IBAN ID"])})
	}
	return out, nil
}

func parseSE(rows [][]string) ([]Bank, error) {
	type key struct{ code, bic string }
	seen := map[key]bool{}
	primary := map[string]bool{}
	var out []Bank
	for _, row := range rows {
		name, bic, code := Cell(row, 0), cleanBIC(Cell(row, 1)), Cell(row, 2)
		if code == "" || seen[key{code, bic}] {
			continue
		}
		seen[key{code, bic}] = true
		// An IBAN ID covers several clearing number ranges, which can have different BICs.
		// The one listed first is the bank's main BIC.
		b := bank(code, bic, name)
		b.Primary = !primary[code]
		primary[code] = true
		out = append(out, b)
	}
	sortBanks(out)
	return out, MinRecords(len(out), 30, "records")
}

// Slovakia: Národná banka Slovenska, conversion table of identification codes. The page
// links the list under generated document IDs, so the CSV is looked up on the page.
const skURL = "https://nbs.sk/platby/vseobecne-informacie/ciselniky-a-registre/prevodnik-sk/"

var skLink = regexp.MustCompile(`/dokument/.*/stiahnut`)

func skRunOff(b Bank) bool {
	name := strings.ToLower(b.Name)
	return strings.Contains(name, "dobeh platieb") || strings.Contains(name, "running payments")
}

func runSK(ctx context.Context, r *Run) error {
	page, err := r.page(ctx, skURL)
	if err != nil {
		return err
	}
	var content string
	for _, l := range Links(page, skURL) {
		if !skLink.MatchString(l.Href) {
			continue
		}
		resp, err := r.Client.Get(ctx, l.Href)
		if err == nil && strings.HasPrefix(resp.ContentType, "text/csv") {
			r.Logf("Using %s", resp.URL)
			content = CP1250(resp.Body)
			break
		}
	}
	if content == "" {
		return fmt.Errorf("CSV file not found on %s", skURL)
	}
	rows, err := parseCSV(content, ';')
	if err != nil {
		return err
	}
	banks, err := parseSK(rows)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("SK", "nbs", banks, skRunOff)
}

func parseSK(rows [][]string) ([]Bank, error) {
	var out []Bank
	for _, row := range rows {
		// The list starts with a title and a header row, which have no numeric code.
		if len(row) < 3 || !isDigits(strings.TrimSpace(row[0])) {
			continue
		}
		b := bank(zfill(Cell(row, 0), 4), Cell(row, 2), Cell(row, 1))
		if b.BIC != "" && !validBIC(b.BIC) {
			continue
		}
		out = append(out, b)
	}
	return out, MinRecords(len(out), 20, "records")
}

// Ukraine: National Bank of Ukraine, directory of banks and branches.
const (
	uaBranchURL = "https://bank.gov.ua/NBU_BankInfo/get_data_branch?json"
	uaParentURL = "https://bank.gov.ua/NBU_BankInfo/get_data_branch_glbank?json"
	uaNormal    = "Нормальний"
	uaLiquidate = "Ліквідація"
)

type uaBranch struct {
	MFO       any    `json:"MFO"`
	GLMFO     any    `json:"GLMFO"`
	TYP       any    `json:"TYP"`
	FullName  string `json:"FULLNAME"`
	ShortName string `json:"SHORTNAME"`
	NStanGol  string `json:"NSTAN_GOL"`
	NStan     string `json:"N_STAN"`
	NameE     string `json:"NAME_E"`
}

// uaSplitNames splits the NAME_E field into a name and a short name.
func uaSplitNames(s string) (string, string) {
	const sep = " (скорочена назва - "
	if !strings.Contains(s, sep) {
		return strings.TrimSpace(s), strings.TrimSpace(s)
	}
	parts := strings.SplitN(strings.TrimRight(s, ")"), sep, 2)
	return strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
}

func runUA(ctx context.Context, r *Run) error {
	var parents, branches []uaBranch
	if err := r.getJSON(ctx, uaParentURL, &parents); err != nil {
		return err
	}
	if err := r.getJSON(ctx, uaBranchURL, &branches); err != nil {
		return err
	}
	banks, err := parseUA(parents, branches)
	if err != nil {
		return err
	}
	return r.mergeAndWrite("UA", "nbu", banks, nil)
}

func parseUA(parents, branches []uaBranch) ([]Bank, error) {
	// English names exist for the active banks but not for their branches, which get the
	// English short name of their bank instead.
	short := map[string]string{}
	for _, p := range parents {
		if p.NameE != "" {
			_, s := uaSplitNames(p.NameE)
			short[anyString(p.GLMFO)] = s
		}
	}
	var out []Bank
	for _, b := range branches {
		head := anyString(b.TYP) == "0"
		switch {
		case b.NStanGol == uaNormal && b.NStan == uaNormal:
			s, ok := short[anyString(b.GLMFO)]
			if !ok {
				s = b.ShortName
			}
			out = append(out, Bank{Code: anyString(b.MFO), Name: b.FullName, Short: s, Primary: head})
		case b.NStanGol == uaLiquidate && head:
			// Banks in liquidation keep their codes in IBANs, but are closed.
			out = append(out, Bank{Code: anyString(b.MFO), Name: b.FullName, Short: b.ShortName, Primary: true, Status: Closed})
		}
	}
	return out, MinRecords(len(out), 1000, "records")
}

// parseLT reads the participants and branches of the Lietuvos bankas XML file.
func parseLT(data []byte) ([]Bank, error) {
	root, err := parseXML(data)
	if err != nil {
		return nil, err
	}
	var out []Bank
	for _, p := range root.findAll("participant") {
		bic, pname := p.find("BIC"), p.find("NAME")
		for i, br := range p.findAll("branch") {
			code, name := br.find("FICODE"), br.find("NAME")
			if bic == nil || pname == nil || code == nil || name == nil {
				continue
			}
			out = append(out, Bank{Code: code.text(), BIC: cleanBIC(bic.text()), Name: name.text(), Short: pname.text(), Primary: i == 0})
		}
	}
	return out, MinRecords(len(out), 50, "records")
}
