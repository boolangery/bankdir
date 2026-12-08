package bankdir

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
	// Values are components that are taken as they are instead of being generated. A value
	// that doesn't fit the BBAN format of the country is an error, and so are values that
	// alone decide the national checksum (e.g. a German bank and account code) if they
	// fail it. Where the country has a national checksum algorithm, separate national
	// check digits are computed, so a NationalChecksumDigits value is replaced. Values of
	// components that the country's BBAN doesn't have are ignored, and Values are not
	// supported for countries whose BBAN format has no known component positions.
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
	values := make(Components, len(opts.Values))
	for c, v := range opts.Values {
		values[c] = clean(v)
	}
	countryCode := clean(opts.CountryCode)
	if countryCode == "" {
		countries := BankCountries()
		countryCode = countries[r.IntN(len(countries))]
	}
	spec, err := defaultRegistry.ibanSpec(countryCode)
	if err != nil {
		return BBAN{}, err
	}

	var bank *Bank
	lookupBy := spec.bicLookupComponents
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
		if b, ok := getBank(countryCode, key.String()); ok {
			bank = &b
		}
	}
	// Without a bank from the caller, a random active bank of the registry is picked for
	// each attempt, so that a bank whose checksum method rejects the caller's values
	// doesn't make every attempt fail.
	var cb *countryBanks
	var active []uint32
	if !allPinned && !opts.NoRegistry {
		cb = defaultRegistry.countryBanks(countryCode)
		for i := range cb.recs {
			if BankStatus(cb.strs.Get(cb.recs[i].status)) == StatusActive {
				active = append(active, uint32(i))
			}
		}
	}

	if !spec.HasPositions() {
		if len(values) > 0 {
			return BBAN{}, newError(ErrUnsupported, "BBAN components of %s not supported", quoteInput(countryCode))
		}
		return BBAN{countryCode: countryCode, value: randomFromSpec(r, spec)}, nil
	}

	// callerErr is an error that the caller's values cause whatever the random part: a
	// value too long for its field or with characters the format doesn't allow.
	var callerErr error
	for attempt := 0; attempt < maxRandomAttempts; attempt++ {
		if len(active) > 0 {
			b := cb.bank(active[r.IntN(len(active))])
			bank = &b
		}
		algoName := "default"
		if bank != nil {
			algoName = bank.ChecksumAlgo
		}
		algo := lookupAlgorithm(countryCode, algoName)

		random := randomFromSpec(r, spec)
		components := map[Component]string{}
		for _, c := range allComponents {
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
				v = spec.defaults[string(c)]
			}
			if v == "" {
				v = safeSlice(random, rg.Start, rg.End)
			}
			components[c] = v
		}
		splitBranchCode(components, spec.Positions, values)
		// Cut generated values to their field, but never the caller's: a value that is too
		// long must fail below rather than be changed silently.
		for c, v := range components {
			if _, ok := values[c]; !ok {
				components[c] = safeSlice(v, 0, spec.Positions[c].Length())
			}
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
		if err == nil && !matchSegments(bban.value, spec.segments) {
			err = newError(ErrInvalidStructure, "invalid BBAN structure: doesn't match %q", spec.BBANFormat)
		}
		if err != nil && errors.Is(err, ErrInvalid) && !errors.Is(err, ErrInvalidBBANChecksum) {
			callerErr = err
		}
		if err == nil && bban.CanVerifyNationalChecksum() {
			err = bban.ValidateNationalChecksum(false)
			if err != nil && algo != nil && allGiven(values, algo.accepts()) {
				// The caller's values alone decide the national checksum.
				callerErr = err
			}
		}
		if err != nil {
			if errors.Is(err, ErrInvalid) {
				continue
			}
			return BBAN{}, err
		}
		return bban, nil
	}
	if callerErr != nil {
		return BBAN{}, callerErr
	}
	return BBAN{}, newError(ErrGenerateRandomOverflow, "no valid BBAN found for %s", quoteInput(countryCode))
}

// allGiven reports whether values has every component of cs.
func allGiven(values Components, cs []Component) bool {
	for _, c := range cs {
		if _, ok := values[c]; !ok {
			return false
		}
	}
	return true
}

// RandomIBAN generates a random, valid IBAN, see RandomBBAN.
func RandomIBAN(opts RandomOptions) (IBAN, error) {
	bban, err := RandomBBAN(opts)
	if err != nil {
		return IBAN{}, err
	}
	return IBANFromBBAN(bban.countryCode, bban.value)
}
