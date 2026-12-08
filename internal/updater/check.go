package updater

import (
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/hector-finance/bankdir"
	"github.com/hector-finance/bankdir/internal/hooks"
	"github.com/hector-finance/bankdir/internal/regdata"
)

// An update may retire or drop up to this share of the previously active bank codes (or
// SCL BICs), but always at least minAllowedRemovals, so that a small registry can lose a
// bank or two.
const (
	maxRemovedShare    = 0.05
	minAllowedRemovals = 5
	maxListed          = 25
)

// Report summarizes the changes of one file. Problems stop an update from being kept.
type Report struct {
	Path     string
	Changes  []string
	Problems []string
	Warnings []string
}

func (r *Report) add(kind string, items []string) {
	if len(items) == 0 {
		return
	}
	line := fmt.Sprintf("%s (%d): %s", kind, len(items), strings.Join(limit(items, maxListed), "; "))
	r.Changes = append(r.Changes, line)
}

func limit(items []string, n int) []string {
	if len(items) <= n {
		return items
	}
	return append(append([]string(nil), items[:n]...), fmt.Sprintf("… %d more", len(items)-n))
}

func removalBudget(active int) int {
	if b := int(float64(active) * maxRemovedShare); b > minAllowedRemovals {
		return b
	}
	return minAllowedRemovals
}

var countryCodeRe = regexp.MustCompile(`^[A-Z]{2}$`)

// CompareBanks reports the changes between two versions of a bank file. old is nil for a
// new file.
func CompareBanks(path string, old, new *regdata.BankFile) Report {
	r := Report{Path: path}
	if new == nil {
		r.Problems = append(r.Problems, "The file was deleted")
		return r
	}
	checkEntries(&r, new)
	if old == nil {
		r.Changes = append(r.Changes, fmt.Sprintf("New file with %d banks", len(new.Banks)))
		return r
	}
	byCode := func(f *regdata.BankFile) map[string][]Bank {
		m := map[string][]Bank{}
		for _, b := range f.Banks {
			m[b.Code] = append(m[b.Code], b)
		}
		return m
	}
	anyActive := func(bs []Bank) bool {
		for _, b := range bs {
			if b.BankStatus() == Active {
				return true
			}
		}
		return false
	}
	values := func(bs []Bank, get func(Bank) string) string {
		set := map[string]bool{}
		for _, b := range bs {
			set[get(b)] = true
		}
		var out []string
		for v := range set {
			out = append(out, v)
		}
		sort.Strings(out)
		return strings.Join(out, ", ")
	}
	o, n := byCode(old), byCode(new)
	var codes []string
	for c := range o {
		codes = append(codes, c)
	}
	for c := range n {
		if _, ok := o[c]; !ok {
			codes = append(codes, c)
		}
	}
	sort.Strings(codes)
	var added, dropped, retired, reactivated, renamed, rebic, rechecksum []string
	active := 0
	for _, code := range codes {
		before, after := o[code], n[code]
		if before != nil && anyActive(before) {
			active++
		}
		switch {
		case before == nil:
			added = append(added, code+" "+after[0].Name)
			continue
		case after == nil:
			dropped = append(dropped, code+" "+before[0].Name)
			continue
		}
		if anyActive(before) && !anyActive(after) {
			retired = append(retired, fmt.Sprintf("%s %s (%s)", code, before[0].Name, values(after, func(b Bank) string { return b.BankStatus() })))
		} else if !anyActive(before) && anyActive(after) {
			reactivated = append(reactivated, code+" "+after[0].Name)
		}
		name := func(b Bank) string { return b.Name }
		if values(before, name) != values(after, name) {
			renamed = append(renamed, fmt.Sprintf("%s %s → %s", code, values(before, name), values(after, name)))
		}
		bic := func(b Bank) string { return b.BIC }
		if values(before, bic) != values(after, bic) {
			rebic = append(rebic, fmt.Sprintf("%s %s → %s", code, values(before, bic), values(after, bic)))
		}
		cs := func(b Bank) string { return b.Checksum }
		if values(before, cs) != values(after, cs) {
			rechecksum = append(rechecksum, fmt.Sprintf("%s %s → %s", code, values(before, cs), values(after, cs)))
		}
	}
	r.add("Added", added)
	r.add("Retired", retired)
	r.add("Reactivated", reactivated)
	r.add("Dropped", dropped)
	r.add("Renamed", renamed)
	r.add("BIC changed", rebic)
	r.add("Checksum method changed", rechecksum)
	if removed := len(retired) + len(dropped); removed > removalBudget(active) {
		r.Problems = append(r.Problems, fmt.Sprintf(
			"%d of %d active bank codes were retired or dropped, more than the %d allowed in one update. The source may be incomplete.",
			removed, active, removalBudget(active)))
	}
	if len(dropped) > 0 {
		r.Warnings = append(r.Warnings, fmt.Sprintf("%d bank codes were dropped instead of being kept as retired", len(dropped)))
	}
	return r
}

func checkEntries(r *Report, f *regdata.BankFile) {
	var invalid []string
	unimplemented := map[string][]string{}
	if !countryCodeRe.MatchString(f.Country) {
		invalid = append(invalid, fmt.Sprintf("invalid country code %q", f.Country))
	}
	for _, b := range f.Banks {
		switch {
		case b.Code == "":
			invalid = append(invalid, fmt.Sprintf("missing bank code: %+v", b))
		case b.Name == "":
			invalid = append(invalid, b.Code+" has no name")
		case b.BIC != "" && bankdir.NewBICUnchecked(b.BIC).Validate() != nil:
			invalid = append(invalid, fmt.Sprintf("%s has the invalid BIC %q", b.Code, b.BIC))
		}
		if m := b.Checksum; m != "" && m != "default" && !hooks.HasNationalChecksum(f.Country, m) {
			unimplemented[m] = append(unimplemented[m], b.Code)
		}
	}
	if len(invalid) > 0 {
		r.Problems = append(r.Problems, fmt.Sprintf("%d invalid entries", len(invalid)))
		r.add("Invalid", invalid)
	}
	var methods []string
	for m := range unimplemented {
		methods = append(methods, m)
	}
	sort.Strings(methods)
	for _, m := range methods {
		r.Warnings = append(r.Warnings, fmt.Sprintf(
			"Checksum method %s is not implemented, so account codes of %d bank codes are not checked: %s",
			m, len(unimplemented[m]), strings.Join(limit(unimplemented[m], 10), ", ")))
	}
}

// CompareSCL reports the changes of the SCL directory.
func CompareSCL(path string, old, new map[string][]string) Report {
	r := Report{Path: path}
	var added, removed, changed []string
	for bic, s := range new {
		if o, ok := old[bic]; !ok {
			added = append(added, bic+" "+strings.Join(s, ","))
		} else if !reflect.DeepEqual(o, s) {
			changed = append(changed, fmt.Sprintf("%s %s → %s", bic, strings.Join(o, ","), strings.Join(s, ",")))
		}
	}
	for bic := range old {
		if _, ok := new[bic]; !ok {
			removed = append(removed, bic)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	r.add("Added", added)
	r.add("Removed", removed)
	r.add("Schemes changed", changed)
	if len(old) > 0 && len(removed) > removalBudget(len(old)) {
		r.Problems = append(r.Problems, fmt.Sprintf(
			"%d of %d BICs were removed, more than the %d allowed in one update. The source may be incomplete.",
			len(removed), len(old), removalBudget(len(old))))
	}
	return r
}

// CompareIBAN reports the changes of the IBAN registry.
func CompareIBAN(path string, old, new map[string]json.RawMessage) Report {
	r := Report{Path: path}
	var added, removed, changed []string
	for c, s := range new {
		if o, ok := old[c]; !ok {
			added = append(added, c)
		} else if !sameJSON(o, s) {
			changed = append(changed, c)
		}
	}
	for c := range old {
		if _, ok := new[c]; !ok {
			removed = append(removed, c)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	r.add("Added", added)
	r.add("Removed", removed)
	r.add("Changed", changed)
	if len(removed) > 0 {
		r.Problems = append(r.Problems, "Countries were removed: "+strings.Join(removed, ", "))
	}
	return r
}

// CompareBICDir reports the changes of the worldwide BIC directory.
func CompareBICDir(path string, old, new []BICDirEntry) Report {
	o, n := map[string]BICDirEntry{}, map[string]BICDirEntry{}
	for _, e := range old {
		o[e.BIC] = e
	}
	for _, e := range new {
		n[e.BIC] = e
	}
	r := Report{Path: path}
	var added, removed, changed []string
	for bic, e := range n {
		if p, ok := o[bic]; !ok {
			added = append(added, bic+" "+e.Name)
		} else if p != e {
			changed = append(changed, bic+" "+e.Name)
		}
	}
	for bic, e := range o {
		if _, ok := n[bic]; !ok {
			removed = append(removed, bic+" "+e.Name)
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	sort.Strings(changed)
	r.add("Added", added)
	r.add("Removed", removed)
	r.add("Changed", changed)
	if len(o) > 0 && len(removed) > removalBudget(len(o)) {
		r.Problems = append(r.Problems, fmt.Sprintf(
			"%d of %d BICs were removed, more than the %d allowed in one update. The source may be incomplete.",
			len(removed), len(o), removalBudget(len(o))))
	}
	return r
}

// sameJSON reports whether two JSON documents have the same content, whatever the order
// of their keys.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return string(a) == string(b)
	}
	return reflect.DeepEqual(x, y)
}
