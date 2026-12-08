package updater

import (
	"encoding/csv"
	"fmt"
	"strings"
)

// parseCSV parses delimiter-separated text leniently.
func parseCSV(text string, sep rune) ([][]string, error) {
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

// zfill pads s on the left with zeros to n characters.
func zfill(s string, n int) string {
	if len(s) >= n {
		return s
	}
	return strings.Repeat("0", n-len(s)) + s
}

// isDigits reports whether s is a non-empty string of ASCII digits.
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
