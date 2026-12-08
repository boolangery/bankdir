package updater

import (
	"context"
	"html"
	"regexp"
	"strings"
	"sync"
)

// Spain: iban.es lists every bank registered with the Banco de España, including the
// deregistered ones with the reason of their deregistration.
var esIndexURLs = []string{
	"https://www.iban.es/bancos/",
	"https://www.iban.es/bancos-extranjeros/",
	"https://www.iban.es/cajas/",
}

func init() { register(&Source{Name: "es", URL: esIndexURLs[0], Run: runES}) }

var esTitles = map[string]string{
	"Código de entidad (código de banco)": "bank_code",
	"Código BIC Banco (Codigo SWIFT)":     "bic",
	"Denominación legal del Banco":        "name",
	"Nombre Comercial (abreviado)":        "short_name",
	"Descripción de Cambio":               "change",
	"Descripción":                         "description",
}

var (
	// Mergers, transfers of the banking business and new codes lead to a successor, whose
	// code is the four-digit number in the description or the change.
	esMerged  = regexp.MustCompile(`FUSI[OÓ]N|ABSORC|CESI[OÓ]N|TRASPASO|APORTACI[OÓ]N|TRANSMISI[OÓ]N|TRANSM\.|NUEVO C[OÓ]DIGO|TRANSFORMACI[OÓ]N EN \d{4}`)
	esUnknown = regexp.MustCompile(`VARIOS MOTIVOS|REGULARIZACI[OÓ]N`)
	esLinkRe  = regexp.MustCompile(`(?is)<h6[^>]*class="[^"]*\bportfolio-title\b[^"]*"[^>]*>.*?<a\s[^>]*?href\s*=\s*"([^"]*)"`)
	esDigits  = regexp.MustCompile(`\d+`)
)

type esCorrection struct{ status, successor string }

// iban.es lags behind in places. These corrections apply on top of it, each with its
// source. A correction that iban.es has caught up with is reported, so it can be removed.
var esCorrections = map[string]esCorrection{
	// CaixaBank, "CaixaBank completes legal procedures for merger with Bankia", 2021-03-26.
	"2038": {Merged, "2100"},
	// Banco Santander, "Merger by absorption of Banco Popular Español", 2018-09-28.
	"0075": {Merged, "0049"},
	// Unicaja Banco, "Unicaja Banco culmina la integración legal de Liberbank", 2021-07-30.
	"2048": {Merged, "2103"},
	// Banco CEISS was absorbed by Unicaja Banco, merger deed signed on 2018-09-07.
	"2108": {Merged, "2103"},
	// Bankia, merger by absorption of Banco Mare Nostrum registered on 2018-01-08.
	"0487": {Merged, "2038"},
	// Revolut Bank UAB, Sucursal en España, registered by Banco de España on 2023-04-05
	// (BOE-A-2023-11803), but missing from iban.es.
	"1583": {Active, ""},
}

// esBankCodes returns the four-digit numbers of s that are not part of a date or a longer
// number.
func esBankCodes(s string) []string {
	var out []string
	for _, loc := range esDigits.FindAllStringIndex(s, -1) {
		if loc[1]-loc[0] != 4 {
			continue
		}
		if loc[0] > 0 && strings.ContainsRune("/.-", rune(s[loc[0]-1])) {
			continue
		}
		if loc[1] < len(s) && strings.ContainsRune("/.-", rune(s[loc[1]])) {
			continue
		}
		out = append(out, s[loc[0]:loc[1]])
	}
	return out
}

func esRecord(page string) map[string]string {
	rec := map[string]string{}
	for _, cells := range Rows(page) {
		if len(cells) != 2 {
			continue
		}
		if key, ok := esTitles[cells[0]]; ok {
			rec[key] = cells[1]
		}
	}
	return rec
}

// esDeregistration returns the status and the successor of a deregistered bank. The
// change describes the last event a bank was involved in, which can also be the
// deregistration of another bank: if it names the bank's own code, the bank is the one
// that absorbed the other one, so it is still active.
func esDeregistration(rec map[string]string) (string, string) {
	change, desc := rec["change"], rec["description"]
	var codes []string
	for _, c := range esBankCodes(desc + " " + change) {
		if c != "0000" {
			codes = append(codes, c)
		}
	}
	for _, c := range codes {
		if c == rec["bank_code"] {
			return Active, ""
		}
	}
	text := strings.ToUpper(change + " " + desc)
	switch {
	case esMerged.MatchString(text):
		if len(codes) > 0 {
			return Merged, codes[0]
		}
		return Merged, ""
	case esUnknown.MatchString(text):
		return Delisted, ""
	}
	return Closed, ""
}

func esEntry(rec map[string]string) Bank {
	e := Bank{Code: rec["bank_code"], BIC: cleanBIC(rec["bic"]), Name: rec["name"], Short: rec["short_name"], Primary: true}
	// Deregistered banks keep their codes in IBANs. Merged banks keep their own name and
	// BIC, since iban.es can't tell which bank services such a code today.
	if strings.HasPrefix(rec["change"], "BAJA") {
		status, succ := esDeregistration(rec)
		if status != Active {
			e.Status = status
		}
		e.Successor = succ
	}
	return e
}

func runES(ctx context.Context, r *Run) error {
	var paths []string
	for _, index := range esIndexURLs {
		page, err := r.page(ctx, index)
		if err != nil {
			return err
		}
		n := 0
		for _, m := range esLinkRe.FindAllStringSubmatch(page, -1) {
			paths = append(paths, Resolve(index, html.UnescapeString(m[1])))
			n++
		}
		r.Logf("Found %d banks on %s", n, index)
	}
	records := make([]map[string]string, len(paths))
	var wg sync.WaitGroup
	sem := make(chan struct{}, 4)
	for i, url := range paths {
		wg.Add(1)
		go func(i int, url string) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			page, err := r.page(ctx, url)
			if err != nil {
				return
			}
			records[i] = esRecord(page)
		}(i, url)
	}
	wg.Wait()
	var current []Bank
	seen := map[Bank]bool{}
	for i, rec := range records {
		if rec == nil || rec["bank_code"] == "" {
			r.Logf("Skipping %s: no bank code found", paths[i])
			continue
		}
		e := esEntry(rec)
		if !seen[e] {
			seen[e] = true
			current = append(current, e)
		}
	}
	if err := MinRecords(len(current), 400, "records"); err != nil {
		return err
	}
	previous := r.Previous("ES")
	merged, err := Merge(esKeepUnserved(current, previous, r.Logf), previous, nil, r.Logf)
	if err != nil {
		return err
	}
	return r.WriteBanks("ES", "iban.es", esResolveSuccessors(esCorrect(merged, r.Logf)))
}

// esKeepUnserved keeps the previous entries of bank codes that iban.es lists, but didn't
// serve: it serves banks of the same name from a single page, which returns one of them.
func esKeepUnserved(current, previous []Bank, logf func(string, ...any)) []Bank {
	codes, names := map[string]bool{}, map[string]bool{}
	for _, e := range current {
		codes[e.Code], names[e.Name] = true, true
	}
	out := append([]Bank(nil), current...)
	for _, p := range previous {
		if !codes[p.Code] && names[p.Name] {
			logf("Not served, kept as it was %s: %s", p.Code, p.Name)
			out = append(out, p)
		}
	}
	return out
}

func esCorrect(entries []Bank, logf func(string, ...any)) []Bank {
	found := map[string]bool{}
	for i := range entries {
		e := &entries[i]
		c, ok := esCorrections[e.Code]
		if !ok {
			continue
		}
		found[e.Code] = true
		if e.BankStatus() == c.status && e.Successor == c.successor {
			logf("Correction of %s is no longer needed", e.Code)
			continue
		}
		e.Status, e.Successor = "", ""
		if c.status != Active {
			e.Status = c.status
		}
		e.Successor = c.successor
		logf("Corrected %s: %s is %s", e.Code, e.Name, c.status)
	}
	for code := range esCorrections {
		if !found[code] {
			logf("Correction of %s doesn't match any bank code", code)
		}
	}
	return entries
}

// esResolveSuccessors gives merged entries the name and BIC of their successor, but only
// if a correction confirms the last step of the chain of successors, since iban.es still
// lists some successors as active that have merged themselves since.
func esResolveSuccessors(entries []Bank) []Bank {
	byCode := map[string]Bank{}
	for _, e := range entries {
		if _, ok := byCode[e.Code]; !ok {
			byCode[e.Code] = e
		}
	}
	for i := range entries {
		node, seen, confirmed := entries[i], map[string]bool{entries[i].Code: true}, false
		for node.BankStatus() == Merged {
			next, ok := byCode[node.Successor]
			if !ok || seen[node.Successor] {
				break
			}
			_, confirmed = esCorrections[node.Code]
			seen[node.Successor] = true
			node = next
		}
		if !confirmed || node.BankStatus() != Active {
			continue
		}
		e := &entries[i]
		// Entries kept from the previous registry already carry the successor's name.
		if e.LegacyName == "" {
			e.LegacyName = e.Name
		}
		e.Name, e.Short, e.BIC = node.Name, node.ShortName(), node.BIC
	}
	return entries
}
