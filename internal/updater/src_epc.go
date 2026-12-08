package updater

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hector-finance/bankdir/internal/regdata"
)

// --- Registers of participants of the European Payments Council ---

// epcExportURL is the CSV export of the register of participants of a scheme.
const epcExportURL = "https://www.europeanpaymentscouncil.eu/sites/default/files/participants_export/%[1]s/%[1]s.csv"

// epcRegisters maps the registers of the EPC to the scheme codes of data/epc.json.
var epcRegisters = []struct{ register, scheme string }{
	{"sct", "SCT"},
	{"sct_inst", "SCT_INST"},
	{"sdd_core", "COR"},
	{"sdd_b2b", "B2B"},
}

// epcMinParticipants is the fewest participants a register is expected to list; fewer
// means that the layout of the export changed.
const epcMinParticipants = 300

// now is the clock of the updater, replaced in tests.
var now = time.Now

func init() {
	register(&Source{Name: "epc", URL: "https://www.europeanpaymentscouncil.eu/what-we-do/be-involved/register-participants", Run: runEPC})
}

func runEPC(ctx context.Context, r *Run) error {
	today := now().UTC().Format("2006-01-02")
	out := map[string][]string{}
	for _, reg := range epcRegisters {
		resp, err := r.Client.Get(ctx, fmt.Sprintf(epcExportURL, reg.register))
		if err != nil {
			return fmt.Errorf("%s: %w", reg.register, err)
		}
		bics, err := parseEPC(UTF8(resp.Body), today)
		if err != nil {
			return fmt.Errorf("%s: %w", reg.register, err)
		}
		r.Logf("%s: %d participating BICs", reg.register, len(bics))
		for _, bic := range bics {
			out[bic] = append(out[bic], reg.scheme)
		}
	}
	for _, schemes := range out {
		sort.Strings(schemes)
	}
	data, err := regdata.EncodeSCL(out)
	if err != nil {
		return err
	}
	return regdata.WriteFile(filepath.Join(r.DataDir, "epc.json"), data)
}

// parseEPC returns the canonical BICs of the participants of a register that can be
// reached on day today (YYYY-MM-DD): their readiness date has come and they haven't left
// the scheme. Participants that join later are added by the update that follows their
// readiness date.
func parseEPC(raw, today string) ([]string, error) {
	rows, err := parseCSV(raw, ',')
	if err != nil {
		return nil, err
	}
	h, cols, err := headerIndex(rows, "BIC", "Readiness Date", "Scheme Leaving Date")
	if err != nil {
		return nil, err
	}
	seen := map[string]bool{}
	listed, invalid := 0, 0
	for _, row := range rows[h+1:] {
		bic := canonical(cleanBIC(Cell(row, cols["BIC"])))
		if bic == "" {
			continue
		}
		listed++
		// The EPC lists reference BICs, which it doesn't check: skip the odd malformed one.
		if !validBIC(bic) {
			invalid++
			continue
		}
		ready := strings.TrimSpace(Cell(row, cols["Readiness Date"]))
		leaving := strings.TrimSpace(Cell(row, cols["Scheme Leaving Date"]))
		if (ready != "" && !isDate(ready)) || (leaving != "" && !isDate(leaving)) {
			return nil, fmt.Errorf("%s: invalid date %q or %q", bic, limitString(ready, 20), limitString(leaving, 20))
		}
		if ready > today || (leaving != "" && leaving <= today) {
			continue
		}
		seen[bic] = true
	}
	if err := MinRecords(listed, epcMinParticipants, "participants"); err != nil {
		return nil, err
	}
	if invalid*100 > listed {
		return nil, fmt.Errorf("%d of %d BICs are invalid, the layout of the source may have changed", invalid, listed)
	}
	out := make([]string, 0, len(seen))
	for bic := range seen {
		out = append(out, bic)
	}
	sort.Strings(out)
	return out, nil
}

func isDate(s string) bool {
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func limitString(s string, n int) string {
	if len(s) > n {
		return s[:n] + "…"
	}
	return s
}
