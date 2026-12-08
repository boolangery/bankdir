package updater

import (
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/hector-finance/bankdir"
	"github.com/hector-finance/bankdir/internal/regdata"
)

// Bank is a bank record as stored in data/banks.
type Bank = regdata.Bank

// Statuses of bank codes, see bankdir.BankStatus.
const (
	Active   = "active"
	Merged   = "merged"
	Closed   = "closed"
	Delisted = "delisted"
)

// Retire returns e with status, unless it already has a status other than active.
func Retire(e Bank, status string) Bank {
	if e.BankStatus() != Active {
		return e
	}
	e.Status = status
	return e
}

// legacyName returns the name the bank code of prev was last listed under.
func legacyName(prev *Bank) string {
	if prev == nil {
		return ""
	}
	if prev.BankStatus() == Merged {
		return prev.LegacyName
	}
	return prev.Name
}

// legacyBIC returns the BIC the bank code of prev was last listed with.
func legacyBIC(prev *Bank) string {
	if prev == nil {
		return ""
	}
	if prev.BankStatus() == Merged {
		return prev.LegacyBIC
	}
	return prev.BIC
}

// Alias returns a merged entry for code that leads to successor. It has the successor's
// name and BIC, since that is the institution that services the code today, and the name
// and BIC the code was last listed with, from its previous entry prev, as legacy name and
// BIC, so that the old BIC still resolves to the code.
func Alias(successor Bank, code string, prev *Bank) Bank {
	e := successor
	e.Code = code
	e.Primary = true
	e.Status = Merged
	e.Successor = successor.Code
	e.LegacyName, e.LegacyBIC = "", ""
	if name := legacyName(prev); name != "" && name != successor.Name {
		e.LegacyName = name
	}
	if bic := legacyBIC(prev); bic != "" && bic != successor.BIC {
		e.LegacyBIC = bic
	}
	return e
}

// Merge adds the bank codes of previous that have dropped out of current, marked as
// delisted unless they already have another retired status: IBANs carrying them stay in
// circulation. current is authoritative for every bank code it contains.
//
// Some lists keep the code of a merged bank for a while but replace its name with a note;
// isMerged identifies such entries, which are replaced by their previous entry, marked as
// merged.
func Merge(current, previous []Bank, isMerged func(Bank) bool, logf func(string, ...any)) ([]Bank, error) {
	if len(current) == 0 {
		return nil, errors.New("no current bank records, refusing to mark the whole registry retired")
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	type pair struct{ code, bic string }
	known := map[string]Bank{}
	knownPairs := map[pair]Bank{}
	for _, e := range previous {
		if _, ok := known[e.Code]; !ok {
			known[e.Code] = e
		}
		knownPairs[pair{e.Code, e.BIC}] = e
	}
	if isMerged != nil {
		listed := make([]Bank, 0, len(current))
		for _, e := range current {
			if !isMerged(e) {
				listed = append(listed, e)
				continue
			}
			logf("Listed as merged %s: %s", e.Code, e.Name)
			old, ok := knownPairs[pair{e.Code, e.BIC}]
			if !ok {
				if old, ok = known[e.Code]; !ok {
					old = e
				}
			}
			listed = append(listed, Retire(old, Merged))
		}
		current = listed
	}
	codes := map[string]bool{}
	for _, e := range current {
		codes[e.Code] = true
	}
	var retired []Bank
	for _, e := range previous {
		if !codes[e.Code] {
			retired = append(retired, Retire(e, Delisted))
		}
	}
	sort.SliceStable(retired, func(i, j int) bool {
		if retired[i].Code != retired[j].Code {
			return retired[i].Code < retired[j].Code
		}
		return retired[i].BIC < retired[j].BIC
	})
	for _, e := range current {
		if _, ok := known[e.Code]; !ok {
			logf("Added %s: %s", e.Code, e.Name)
		}
	}
	for _, e := range retired {
		logf("Kept %s %s: %s", e.Status, e.Code, e.Name)
	}
	logf("Fetched %d bank records, kept %d retired ones", len(current), len(retired))
	return append(current, retired...), nil
}

// skipMinRecords disables MinRecords in tests, which use small fixtures.
var skipMinRecords bool

// MinRecords fails if fewer than min records were parsed, which usually means that the
// layout of the source changed.
func MinRecords(n, min int, what string) error {
	if n < min && !skipMinRecords {
		return fmt.Errorf("only %d %s parsed, the layout of the source may have changed", n, what)
	}
	return nil
}

// cleanBIC upper-cases a BIC and removes its spaces.
func cleanBIC(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

// bank returns a simple primary record.
func bank(code, bic, name string) Bank {
	return Bank{Code: code, BIC: cleanBIC(bic), Name: strings.TrimSpace(name), Primary: true}
}

// mergeAndWrite merges the current records with the previous file and writes it.
func (r *Run) mergeAndWrite(country, source string, current []Bank, isMerged func(Bank) bool) error {
	merged, err := Merge(current, r.Previous(country), isMerged, r.Logf)
	if err != nil {
		return err
	}
	return r.WriteBanks(country, source, merged)
}

// validBIC reports whether bic is a structurally valid BIC.
func validBIC(bic string) bool { return bankdir.NewBICUnchecked(bic).Validate() == nil }

// sortBanks orders banks by bank code and BIC, the order of the generated files.
func sortBanks(banks []Bank) {
	sort.SliceStable(banks, func(i, j int) bool {
		if banks[i].Code != banks[j].Code {
			return banks[i].Code < banks[j].Code
		}
		return banks[i].BIC < banks[j].BIC
	})
}
