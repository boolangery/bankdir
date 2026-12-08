package updater

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
)

// ErrLegacyExcel is returned for files in the binary Excel 97-2003 format (.xls), which
// ReadXLSX doesn't read.
var ErrLegacyExcel = errors.New("legacy .xls format is not supported")

// Bounds of the sheets ReadXLSX reads, the limits of the file format, which also keep a
// malformed file from exhausting the memory.
const (
	maxXLSXRows    = 1 << 20
	maxXLSXColumns = 1 << 14
	maxXLSXPart    = MaxResponseSize // uncompressed size of a part of the workbook
)

// ReadXLSX returns the cells of the first worksheet of an Office Open XML workbook as
// rows of strings. Missing cells are empty strings; integral numbers are formatted without
// a decimal point, like the cell values of a spreadsheet application.
func ReadXLSX(data []byte) ([][]string, error) {
	if bytes.HasPrefix(data, []byte{0xD0, 0xCF, 0x11, 0xE0}) {
		return nil, ErrLegacyExcel
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("not an xlsx file: %w", err)
	}
	files := map[string]*zip.File{}
	for _, f := range zr.File {
		files[strings.TrimPrefix(f.Name, "/")] = f
	}
	shared, err := readSharedStrings(files["xl/sharedStrings.xml"])
	if err != nil {
		return nil, err
	}
	sheet, err := firstSheet(files)
	if err != nil {
		return nil, err
	}
	f, ok := files[sheet]
	if !ok {
		return nil, fmt.Errorf("worksheet %s not found", sheet)
	}
	return readSheet(f, shared)
}

func readXML(f *zip.File, v any) error {
	rc, err := openPart(f)
	if err != nil {
		return err
	}
	defer rc.Close()
	return xml.NewDecoder(rc).Decode(v)
}

// openPart opens a part of the workbook, failing on a part that inflates to more than
// maxXLSXPart bytes (a "zip bomb").
func openPart(f *zip.File) (io.ReadCloser, error) {
	rc, err := f.Open()
	if err != nil {
		return nil, err
	}
	return struct {
		io.Reader
		io.Closer
	}{&limitedReader{r: rc, n: maxXLSXPart, name: f.Name}, rc}, nil
}

type limitedReader struct {
	r    io.Reader
	n    int64
	name string
}

func (l *limitedReader) Read(p []byte) (int, error) {
	if l.n <= 0 {
		return 0, fmt.Errorf("%s: larger than %d bytes", l.name, int64(maxXLSXPart))
	}
	if int64(len(p)) > l.n {
		p = p[:l.n]
	}
	n, err := l.r.Read(p)
	l.n -= int64(n)
	return n, err
}

func firstSheet(files map[string]*zip.File) (string, error) {
	wb, ok := files["xl/workbook.xml"]
	if !ok {
		return "xl/worksheets/sheet1.xml", nil
	}
	var workbook struct {
		Sheets []struct {
			ID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"sheets>sheet"`
	}
	if err := readXML(wb, &workbook); err != nil {
		return "", err
	}
	rels, ok := files["xl/_rels/workbook.xml.rels"]
	if len(workbook.Sheets) == 0 || !ok {
		return "xl/worksheets/sheet1.xml", nil
	}
	var relationships struct {
		Rels []struct {
			ID     string `xml:"Id,attr"`
			Target string `xml:"Target,attr"`
		} `xml:"Relationship"`
	}
	if err := readXML(rels, &relationships); err != nil {
		return "", err
	}
	for _, r := range relationships.Rels {
		if r.ID == workbook.Sheets[0].ID {
			if strings.HasPrefix(r.Target, "/") {
				return strings.TrimPrefix(r.Target, "/"), nil
			}
			return path.Join("xl", r.Target), nil
		}
	}
	return "xl/worksheets/sheet1.xml", nil
}

// textOf collects the text of the <t> elements below the current element.
func textOf(dec *xml.Decoder, start xml.StartElement) (string, error) {
	var sb strings.Builder
	depth, inT := 1, false
	for depth > 0 {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			depth++
			// Phonetic runs (<rPh>) repeat the text in another script; skip them.
			if t.Name.Local == "rPh" {
				if err := dec.Skip(); err != nil {
					return "", err
				}
				depth--
			}
			inT = t.Name.Local == "t"
		case xml.EndElement:
			depth--
			inT = false
		case xml.CharData:
			if inT {
				sb.Write(t)
			}
		}
	}
	return sb.String(), nil
}

func readSharedStrings(f *zip.File) ([]string, error) {
	if f == nil {
		return nil, nil
	}
	rc, err := openPart(f)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var out []string
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, err
		}
		if se, ok := tok.(xml.StartElement); ok && se.Name.Local == "si" {
			s, err := textOf(dec, se)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
	}
}

// columnIndex returns the zero-based column of a cell reference such as "AB12", or -1 if
// the reference has no column or one beyond the last column of a worksheet.
func columnIndex(ref string) int {
	col := 0
	for _, c := range ref {
		if c < 'A' || c > 'Z' {
			break
		}
		col = col*26 + int(c-'A'+1)
		if col > maxXLSXColumns {
			return -1
		}
	}
	return col - 1
}

func formatNumber(v string) string {
	f, err := strconv.ParseFloat(v, 64)
	if err != nil {
		return v
	}
	if f == float64(int64(f)) && f < 1e15 && f > -1e15 {
		return strconv.FormatInt(int64(f), 10)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

func readSheet(f *zip.File, shared []string) ([][]string, error) {
	rc, err := openPart(f)
	if err != nil {
		return nil, err
	}
	defer rc.Close()
	dec := xml.NewDecoder(rc)
	var rows [][]string
	var row []string
	rowIndex := -1
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return nil, err
		}
		se, ok := tok.(xml.StartElement)
		if !ok {
			if ee, ok := tok.(xml.EndElement); ok && ee.Name.Local == "row" {
				rows = append(rows, row)
				row = nil
			}
			continue
		}
		switch se.Name.Local {
		case "row":
			rowIndex++
			for _, a := range se.Attr {
				if a.Name.Local == "r" {
					if n, err := strconv.Atoi(a.Value); err == nil {
						if n > maxXLSXRows {
							return nil, fmt.Errorf("row %d beyond the last row of a worksheet", n)
						}
						// Rows can be left out; keep the positions of the following ones.
						for len(rows) < n-1 {
							rows = append(rows, nil)
						}
					}
				}
			}
		case "c":
			var ref, typ string
			for _, a := range se.Attr {
				switch a.Name.Local {
				case "r":
					ref = a.Value
				case "t":
					typ = a.Value
				}
			}
			value, err := cellValue(dec, typ, shared)
			if err != nil {
				return nil, err
			}
			col := len(row)
			if ref != "" {
				col = columnIndex(ref)
			}
			if col < 0 || col >= maxXLSXColumns {
				return nil, fmt.Errorf("invalid cell reference %q", ref)
			}
			for len(row) <= col {
				row = append(row, "")
			}
			row[col] = value
		}
	}
	return rows, nil
}

func cellValue(dec *xml.Decoder, typ string, shared []string) (string, error) {
	var v, inline string
	for {
		tok, err := dec.Token()
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			switch t.Name.Local {
			case "v":
				var s string
				if err := dec.DecodeElement(&s, &t); err != nil {
					return "", err
				}
				v = s
			case "is":
				s, err := textOf(dec, t)
				if err != nil {
					return "", err
				}
				inline = s
			default:
				if err := dec.Skip(); err != nil {
					return "", err
				}
			}
		case xml.EndElement:
			if t.Name.Local != "c" {
				continue
			}
			switch typ {
			case "s":
				i, err := strconv.Atoi(strings.TrimSpace(v))
				if err != nil || i < 0 || i >= len(shared) {
					return "", fmt.Errorf("invalid shared string %q", v)
				}
				return shared[i], nil
			case "inlineStr":
				return inline, nil
			case "str", "e":
				return v, nil
			case "b":
				if v == "1" {
					return "TRUE", nil
				}
				return "FALSE", nil
			}
			return formatNumber(v), nil
		}
	}
}

// Cell returns row[i], or "" if the row is shorter.
func Cell(row []string, i int) string {
	if i < len(row) {
		return strings.TrimSpace(row[i])
	}
	return ""
}
