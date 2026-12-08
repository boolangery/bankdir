package bankdir

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"sort"

	"github.com/hector-finance/bankdir/internal/packed"
)

// SEPAReachability tells which SEPA schemes a payment service provider can be reached
// with, according to the registers of participants of the European Payments Council
// (EPC). A participant is listed once its readiness date has come and until it leaves
// the scheme.
type SEPAReachability struct {
	CreditTransfer        bool // SEPA Credit Transfer (SCT)
	InstantCreditTransfer bool // SEPA Instant Credit Transfer (SCT Inst)
	CoreDirectDebit       bool // SEPA Direct Debit Core (SDD Core)
	B2BDirectDebit        bool // SEPA Direct Debit Business to Business (SDD B2B)
}

// Schemes returns the schemes as SEPAScheme values, sorted.
func (r SEPAReachability) Schemes() []SEPAScheme {
	var out []SEPAScheme
	for _, s := range []struct {
		on     bool
		scheme SEPAScheme
	}{
		{r.B2BDirectDebit, SEPAB2BDirectDebit},
		{r.CoreDirectDebit, SEPACoreDirectDebit},
		{r.CreditTransfer, SEPACreditTransfer},
		{r.InstantCreditTransfer, SEPAInstantCreditTransfer},
	} {
		if s.on {
			out = append(out, s.scheme)
		}
	}
	return out
}

func reachabilityOf(bits uint8) SEPAReachability {
	return SEPAReachability{
		CreditTransfer:        bits&epcSCT != 0,
		InstantCreditTransfer: bits&epcSCTInst != 0,
		CoreDirectDebit:       bits&epcCOR != 0,
		B2BDirectDebit:        bits&epcB2B != 0,
	}
}

// SEPAReachability returns the SEPA schemes the institution of the BIC can be reached
// with, from the registers of participants of the EPC, and whether the registers list the
// BIC. A BIC without branch code and the same BIC with the branch code "XXX" are the same;
// a branch BIC that isn't listed falls back to the BIC of its primary office.
//
// The EPC publishes reference BICs, not routing BICs: a BIC that isn't listed may still be
// reachable through the BIC of another office of its institution, or through an
// intermediary.
func (b BIC) SEPAReachability() (SEPAReachability, bool) {
	table, err := defaultRegistry.loadEPC()
	if err != nil {
		return SEPAReachability{}, false
	}
	bic := upperASCII(string(b))
	if bits, ok := table.lookup(canonicalBIC(bic)); ok {
		return reachabilityOf(bits), true
	}
	if len(bic) == 11 {
		if bits, ok := table.lookup(bic[:8]); ok {
			return reachabilityOf(bits), true
		}
	}
	return SEPAReachability{}, false
}

// SEPAReachability returns the SEPA reachability of the BIC of the bank, see
// BIC.SEPAReachability. It is unknown if the bank or its BIC isn't known.
func (b BBAN) SEPAReachability() (SEPAReachability, bool) {
	if bic, ok := b.BIC(); ok {
		return bic.SEPAReachability()
	}
	return SEPAReachability{}, false
}

// SEPAReachability returns the SEPA reachability of the bank of the IBAN, see
// BIC.SEPAReachability. It is unknown if the bank or its BIC isn't known.
func (i IBAN) SEPAReachability() (SEPAReachability, bool) { return i.bban.SEPAReachability() }

// The schemes of data/epc.json, as bits of an epcEntry.
const (
	epcSCT uint8 = 1 << iota
	epcSCTInst
	epcCOR
	epcB2B
)

var epcSchemes = []struct {
	scheme SEPAScheme
	bit    uint8
}{
	{SEPACreditTransfer, epcSCT},
	{SEPAInstantCreditTransfer, epcSCTInst},
	{SEPACoreDirectDebit, epcCOR},
	{SEPAB2BDirectDebit, epcB2B},
}

// epcTable holds the BICs of the EPC registers and their schemes. It holds no pointers but
// those of its two slices, so that the garbage collector never scans it: 9 bytes per BIC.
type epcTable struct {
	keys    []packed.BICKey // sorted
	schemes []uint8         // the epc bits of each key
}

// lookup returns the schemes of a canonical BIC and whether the registers list it.
func (t *epcTable) lookup(bic string) (uint8, bool) {
	key, ok := packed.MakeBICKey(bic)
	if !ok || (len(bic) != 8 && len(bic) != 11) {
		return 0, false
	}
	if i, found := slices.BinarySearch(t.keys, key); found {
		return t.schemes[i], true
	}
	return 0, false
}

// loadEPC parses data/epc.json on first use.
func (r *registry) loadEPC() (*epcTable, error) {
	r.epcOnce.Do(func() {
		raw, err := fs.ReadFile(r.fsys, "epc.json")
		if err != nil {
			r.epcErr = err
			return
		}
		r.epc, r.epcErr = parseEPC(raw)
	})
	return r.epc, r.epcErr
}

func parseEPC(raw []byte) (*epcTable, error) {
	var m map[string][]SEPAScheme
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("epc.json: %w", err)
	}
	if m == nil {
		return nil, fmt.Errorf("epc.json: not an object")
	}
	bitOf := map[SEPAScheme]uint8{}
	for _, s := range epcSchemes {
		bitOf[s.scheme] = s.bit
	}
	type entry struct {
		key     packed.BICKey
		schemes uint8
	}
	entries := make([]entry, 0, len(m))
	for bic, schemes := range m {
		key, ok := packed.MakeBICKey(bic)
		if !ok || (len(bic) != 8 && len(bic) != 11) {
			return nil, fmt.Errorf("epc.json: invalid BIC %q", bic)
		}
		e := entry{key: key}
		for _, s := range schemes {
			bit, ok := bitOf[s]
			if !ok {
				return nil, fmt.Errorf("epc.json: %s: unknown scheme %q", bic, s)
			}
			e.schemes |= bit
		}
		entries = append(entries, e)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].key < entries[j].key })
	t := &epcTable{keys: make([]packed.BICKey, len(entries)), schemes: make([]uint8, len(entries))}
	for i, e := range entries {
		t.keys[i], t.schemes[i] = e.key, e.schemes
	}
	return t, nil
}
