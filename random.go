package schwifty

import (
	"errors"
	"math/rand/v2"
	"strings"
)

// maxRandomAttempts bounds the regeneration of random BBANs. The national check digit is
// constructed rather than guessed, so a valid BBAN is found on the first attempt for
// virtually every country; only some German mod-11 methods reject about 1 in 11 random
// account bodies.
const maxRandomAttempts = 200

// RandomOptions configures RandomBBAN and RandomIBAN.
type RandomOptions struct {
	// CountryCode limits the generation to a country. If empty, a random country with a
	// bank registry is picked.
	CountryCode string
	// Rand is the source of randomness; a new random source is used if nil.
	Rand *rand.Rand
	// NoRegistry generates a completely random bank code instead of picking a bank from
	// the registry. A bank code given in Values is still looked up, so that the national
	// check digits are computed with the checksum method of that bank.
	NoRegistry bool
	// Values are components that are taken as they are instead of being generated.
	Values Components
}

const (
	digitChars = "0123456789"
	upperChars = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	alnumChars = upperChars + digitChars
)

func randomFromSpec(r *rand.Rand, spec *IBANSpec) string {
	var b strings.Builder
	for _, s := range spec.segments {
		n := s.Count
		if !s.Exact {
			n = 1 + r.IntN(s.Count)
		}
		chars := digitChars
		switch s.Class {
		case 'a':
			chars = upperChars
		case 'c':
			chars = alnumChars
		case 'e':
			chars = " "
		}
		for i := 0; i < n; i++ {
			b.WriteByte(chars[r.IntN(len(chars))])
		}
	}
	return b.String()
}

// RandomBBAN generates a random, valid BBAN.
//
// By default a random bank of the registry is the basis for the bank code; all other
// components are generated with the alphabet allowed by the BBAN spec.
func RandomBBAN(opts RandomOptions) (BBAN, error) {
	r := opts.Rand
	if r == nil {
		r = rand.New(rand.NewPCG(rand.Uint64(), rand.Uint64()))
	}
	values := opts.Values
	if values == nil {
		values = Components{}
	}
	countryCode := Clean(opts.CountryCode)
	if countryCode == "" {
		countries := BankCountries()
		countryCode = countries[r.IntN(len(countries))]
	}
	spec, err := defaultRegistry.ibanSpec(countryCode)
	if err != nil {
		return BBAN{}, err
	}

	var bank *Bank
	lookupBy := spec.BICLookupComponents
	allPinned := true
	for _, c := range lookupBy {
		if _, ok := values[c]; !ok {
			allPinned = false
		}
	}
	if spec.HasPositions() && allPinned {
		// Resolve the bank the way validation does, so that the check digit is solved for
		// that bank's method.
		var key strings.Builder
		for _, c := range lookupBy {
			key.WriteString(safeSlice(values[c], 0, spec.Positions[c].Length()))
		}
		bank = getBank(countryCode, key.String())
	} else if !opts.NoRegistry {
		var active []*Bank
		for _, b := range BanksByCountry(countryCode) {
			if b.Status == StatusActive {
				active = append(active, b)
			}
		}
		if len(active) > 0 {
			bank = active[r.IntN(len(active))]
		}
	}

	if !spec.HasPositions() {
		return BBAN{countryCode: countryCode, value: randomFromSpec(r, spec)}, nil
	}

	algoName := "default"
	if bank != nil {
		algoName = bank.ChecksumAlgo
	}
	algo := lookupAlgorithm(countryCode, algoName)

	for attempt := 0; attempt < maxRandomAttempts; attempt++ {
		random := randomFromSpec(r, spec)
		components := map[Component]string{}
		for _, c := range AllComponents {
			rg := spec.Positions[c]
			if v, ok := values[c]; ok {
				components[c] = v
				continue
			}
			v := ""
			if c == BankCode && bank != nil {
				v = bank.BankCode
			}
			if v == "" {
				v = spec.Defaults[string(c)]
			}
			if v == "" {
				v = safeSlice(random, rg.Start, rg.End)
			}
			components[c] = v
		}
		splitBranchCode(components, spec.Positions, values)
		for c, v := range components {
			components[c] = safeSlice(v, 0, spec.Positions[c].Length())
		}

		// Turn the random check digit(s) into a valid one, unless the caller pinned a
		// component the algorithm consumes.
		if algo != nil {
			pinned := false
			for _, c := range algo.accepts() {
				if _, ok := values[c]; ok {
					pinned = true
				}
			}
			if !pinned {
				in := make([]string, 0, len(algo.accepts()))
				for _, c := range algo.accepts() {
					in = append(in, components[c])
				}
				solved, err := safely(func() ([]string, error) { return algo.solve(in) })
				if err != nil {
					return BBAN{}, err
				}
				if solved == nil {
					continue
				}
				for i, c := range algo.accepts() {
					components[c] = solved[i]
				}
			}
		}

		bban, err := BBANFromComponents(countryCode, Components(components))
		if err == nil && bban.CanVerifyNationalChecksum() {
			err = bban.ValidateNationalChecksum(false)
		}
		if err != nil {
			if errors.Is(err, ErrSchwifty) {
				continue
			}
			return BBAN{}, err
		}
		return bban, nil
	}
	return BBAN{}, newError(ErrGenerateRandomOverflow, "no valid BBAN found for %s", countryCode)
}

// RandomIBAN generates a random, valid IBAN, see RandomBBAN.
func RandomIBAN(opts RandomOptions) (IBAN, error) {
	bban, err := RandomBBAN(opts)
	if err != nil {
		return IBAN{}, err
	}
	return IBANFromBBAN(bban.countryCode, bban.value)
}
