// Package regdata defines the formats of the registry files in data/, which the library
// embeds and the updater writes.
//
// Every file is valid JSON with one record per line, so that changes are easy to review:
//
//	data/banks/<cc>.json         banks of a country, generated from its official source
//	data/banks/<cc>.manual.json  banks of a country maintained by hand
//	data/iban.json               IBAN formats from the SWIFT IBAN registry
//	data/iban.manual.json        corrections and aspirational countries, by hand
//	data/scl.json                SEPA schemes per BIC from the Bundesbank SCL directory
//	data/epc.json                SEPA schemes per BIC from the registers of participants
//	                             of the European Payments Council (SCT, SCT_INST, COR, B2B)
package regdata

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Bank is a bank record. Fields with their default value are omitted: Short when it is the
// same as Name, Status when the bank is active.
type Bank struct {
	Code       string `json:"code"`
	BIC        string `json:"bic,omitempty"`
	Name       string `json:"name"`
	Short      string `json:"short,omitempty"`
	Primary    bool   `json:"primary,omitempty"`
	Checksum   string `json:"checksum,omitempty"`
	Status     string `json:"status,omitempty"`
	Successor  string `json:"successor,omitempty"`
	LegacyName string `json:"legacy_name,omitempty"`
	LegacyBIC  string `json:"legacy_bic,omitempty"`
}

// ShortName returns the short name, which defaults to the name.
func (b *Bank) ShortName() string {
	if b.Short == "" {
		return b.Name
	}
	return b.Short
}

// BankStatus returns the status, which defaults to "active".
func (b *Bank) BankStatus() string {
	if b.Status == "" {
		return "active"
	}
	return b.Status
}

// Normalize drops fields that have their default value.
func (b *Bank) Normalize() {
	if b.Short == b.Name {
		b.Short = ""
	}
	if b.Status == "active" {
		b.Status = ""
	}
}

// BankFile is a file of data/banks.
type BankFile struct {
	Country string `json:"country"`
	Source  string `json:"source"`
	Banks   []Bank `json:"banks"`
}

// IBANSpec is the format of the IBAN of a country. Positions are half-open ranges within
// the BBAN, keyed by component name ("bank_code", "account_code", ...).
type IBANSpec struct {
	Country             string            `json:"country,omitempty"`
	BBANSpec            string            `json:"bban_spec,omitempty"`
	BBANLength          int               `json:"bban_length,omitempty"`
	IBANSpec            string            `json:"iban_spec,omitempty"`
	IBANLength          int               `json:"iban_length,omitempty"`
	InSEPAZone          *bool             `json:"in_sepa_zone,omitempty"`
	Aspirational        *bool             `json:"aspirational,omitempty"`
	Positions           map[string][2]int `json:"positions,omitempty"`
	BICLookupComponents []string          `json:"bic_lookup_components,omitempty"`
	Defaults            map[string]string `json:"defaults,omitempty"`
}

// MarshalLine encodes v as a single line of JSON without HTML escaping.
func MarshalLine(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}

// EncodeBankFile serializes f with one bank per line.
func EncodeBankFile(f *BankFile) ([]byte, error) {
	var b bytes.Buffer
	head, _ := MarshalLine(f.Country)
	src, _ := MarshalLine(f.Source)
	fmt.Fprintf(&b, "{\"country\": %s, \"source\": %s, \"banks\": [\n", head, src)
	for i := range f.Banks {
		bank := f.Banks[i]
		bank.Normalize()
		line, err := MarshalLine(bank)
		if err != nil {
			return nil, err
		}
		b.Write(line)
		if i < len(f.Banks)-1 {
			b.WriteByte(',')
		}
		b.WriteByte('\n')
	}
	b.WriteString("]}\n")
	return b.Bytes(), nil
}

// EncodeIBANSpecs serializes the specs with one country per line, sorted.
func EncodeIBANSpecs(specs map[string]IBANSpec) ([]byte, error) {
	return encodeMap(len(specs), func(yield func(string, any)) {
		for k, v := range specs {
			yield(k, v)
		}
	})
}

// EncodeSCL serializes the SEPA schemes with one BIC per line, sorted.
func EncodeSCL(scl map[string][]string) ([]byte, error) {
	return encodeMap(len(scl), func(yield func(string, any)) {
		for k, v := range scl {
			yield(k, v)
		}
	})
}

func encodeMap(n int, each func(func(string, any))) ([]byte, error) {
	lines := make([]string, 0, n)
	var err error
	each(func(k string, v any) {
		key, _ := MarshalLine(k)
		val, e := MarshalLine(v)
		if e != nil {
			err = e
		}
		lines = append(lines, string(key)+": "+string(val))
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(lines)
	return []byte("{\n" + strings.Join(lines, ",\n") + "\n}\n"), nil
}

// WriteFile writes data to path atomically, so that a failed update never leaves a
// truncated file behind.
func WriteFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(tmp.Name(), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}
