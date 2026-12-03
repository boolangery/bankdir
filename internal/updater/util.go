package updater

import (
	"context"
	"encoding/csv"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// page fetches an HTML page as text.
func (r *Run) page(ctx context.Context, url string) (string, error) {
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return "", err
	}
	return UTF8(resp.Body), nil
}

// link fetches a page and returns the first link matching re.
func (r *Run) link(ctx context.Context, url string, re *regexp.Regexp) (string, error) {
	page, err := r.page(ctx, url)
	if err != nil {
		return "", err
	}
	l, ok := FindLink(page, url, re)
	if !ok {
		return "", fmt.Errorf("download link %s not found on %s", re, url)
	}
	return l.Href, nil
}

// getJSON fetches url and decodes it into v.
func (r *Run) getJSON(ctx context.Context, url string, v any) error {
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return err
	}
	if err := json.Unmarshal(resp.Body, v); err != nil {
		return fmt.Errorf("%s: %w", url, err)
	}
	return nil
}

// xlsx fetches and reads a spreadsheet.
func (r *Run) xlsx(ctx context.Context, url string) ([][]string, error) {
	resp, err := r.Client.Get(ctx, url)
	if err != nil {
		return nil, err
	}
	rows, err := ReadXLSX(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", url, err)
	}
	return rows, nil
}

// CSV parses delimiter-separated text leniently.
func CSV(text string, sep rune) ([][]string, error) {
	cr := csv.NewReader(strings.NewReader(text))
	cr.Comma = sep
	cr.FieldsPerRecord = -1
	cr.LazyQuotes = true
	return cr.ReadAll()
}

// nonEmpty reports whether a row has a non-blank cell.
func nonEmpty(row []string) bool {
	for _, c := range row {
		if strings.TrimSpace(c) != "" {
			return true
		}
	}
	return false
}

// headerIndex finds the first row that contains all titles and returns its index and
// the column of every title.
func headerIndex(rows [][]string, titles ...string) (int, map[string]int, error) {
	for i, row := range rows {
		cols := map[string]int{}
		for j, cell := range row {
			cell = strings.TrimSpace(cell)
			if _, ok := cols[cell]; !ok {
				cols[cell] = j
			}
		}
		found := true
		for _, t := range titles {
			if _, ok := cols[t]; !ok {
				found = false
			}
		}
		if found {
			return i, cols, nil
		}
	}
	return 0, nil, fmt.Errorf("no header row with the columns %s found", strings.Join(titles, ", "))
}

func zfill(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

func cleanBIC(s string) string {
	return strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
}

// bank returns a simple primary record.
func bank(code, bic, name string) Bank {
	return Bank{Code: code, BIC: cleanBIC(bic), Name: strings.TrimSpace(name), Primary: true}
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// mergeAndWrite merges the current records with the previous file and writes it.
func (r *Run) mergeAndWrite(country, source string, current []Bank, isMerged func(Bank) bool) error {
	merged, err := Merge(current, r.Previous(country), isMerged, r.Logf)
	if err != nil {
		return err
	}
	return r.WriteBanks(country, source, merged)
}
