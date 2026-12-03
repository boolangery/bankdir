package schwifty

import (
	"fmt"
	"strconv"
	"strings"
)

// algorithm is a national checksum algorithm. It receives the values of the components
// it accepts, in the order of accepts().
type algorithm interface {
	accepts() []Component
	// compute returns the national check digits of the components.
	compute(components []string) (string, error)
	// validate reports whether the components carry valid check digits; expected holds
	// the check digits of the national checksum field, if the country has one.
	validate(components []string, expected string) (bool, error)
	// solve returns the components adjusted so that the checksum validates, or nil if
	// the given input admits no valid check digit. Algorithms whose checksum occupies its
	// own BBAN field return the components unchanged.
	solve(components []string) ([]string, error)
}

var defaultAccepts = []Component{BankCode, BranchCode, AccountCode}

// algorithms maps "<country>:<method>" to the checksum algorithm.
var algorithms = map[string]algorithm{}

func register(a algorithm, name string, prefixes ...string) {
	for _, p := range prefixes {
		algorithms[p+":"+name] = a
	}
}

func lookupAlgorithm(countryCode, name string) algorithm {
	return algorithms[countryCode+":"+name]
}

// HasNationalChecksum reports whether a national checksum algorithm is known for the
// country and checksum method, e.g. ("DE", "13") or ("FR", "default").
func HasNationalChecksum(countryCode, method string) bool {
	return lookupAlgorithm(countryCode, method) != nil
}

// funcAlgo is an algorithm built from functions. validateFn and solveFn are optional.
type funcAlgo struct {
	acc        []Component
	computeFn  func([]string) (string, error)
	validateFn func([]string, string) (bool, error)
	solveFn    func([]string) ([]string, error)
}

func (a *funcAlgo) accepts() []Component {
	if a.acc == nil {
		return defaultAccepts
	}
	return a.acc
}

func (a *funcAlgo) compute(c []string) (string, error) { return a.computeFn(c) }

func (a *funcAlgo) validate(c []string, expected string) (bool, error) {
	if a.validateFn != nil {
		return a.validateFn(c, expected)
	}
	got, err := a.computeFn(c)
	if err != nil {
		return false, err
	}
	return got == expected, nil
}

func (a *funcAlgo) solve(c []string) ([]string, error) {
	if a.solveFn != nil {
		return a.solveFn(c)
	}
	return c, nil
}

// inputPanic is raised by the helpers below on input that the algorithms cannot handle,
// e.g. a letter where a digit is expected, and turned into an error by safely.
type inputPanic struct{ msg string }

// safely runs f and converts a panic into an error matching ErrInvalidStructure.
func safely[T any](f func() (T, error)) (result T, err error) {
	defer func() {
		if r := recover(); r != nil {
			var zero T
			result = zero
			if p, ok := r.(inputPanic); ok {
				err = newError(ErrInvalidStructure, "%s", p.msg)
			} else {
				err = newError(ErrInvalidStructure, "invalid input: %v", r)
			}
		}
	}()
	return f()
}

// digit returns the value of the decimal digit c.
func digit(c byte) int {
	if c < '0' || c > '9' {
		panic(inputPanic{fmt.Sprintf("invalid digit %q", c)})
	}
	return int(c - '0')
}

// atoi parses a string of decimal digits.
func atoi(s string) int {
	n, err := strconv.Atoi(s)
	if err != nil || strings.ContainsAny(s, "+-") {
		panic(inputPanic{fmt.Sprintf("invalid number %q", s)})
	}
	return n
}

// pymod is the modulo operation whose result has the sign of the divisor (floored).
func pymod(a, m int) int {
	r := a % m
	if r != 0 && (r < 0) != (m < 0) {
		r += m
	}
	return r
}

const alphabet = "0123456789ABCDEFGHIJKLMNOPQRSTUVWXYZ"

// numerify replaces every letter by its position in the alphabet plus 10.
func numerify(value string) string {
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		idx := strings.IndexByte(alphabet, value[i])
		if idx < 0 {
			panic(inputPanic{fmt.Sprintf("invalid character %q", value[i])})
		}
		b.WriteString(strconv.Itoa(idx))
	}
	return b.String()
}

// mod97 returns the remainder of the decimal number digits modulo 97.
func mod97(digits string) int {
	r := 0
	for i := 0; i < len(digits); i++ {
		r = (r*10 + digit(digits[i])) % 97
	}
	return r
}

// weighted returns the weighted sum of the digits of value modulo mod. It stops at the
// shorter of value and weights.
func weighted(value string, mod int, weights []int) int {
	sum := 0
	for i := 0; i < len(value) && i < len(weights); i++ {
		sum += weights[i] * digit(value[i])
	}
	return pymod(sum, mod)
}

// cycleWeights repeats weights to length n.
func cycleWeights(weights []int, n int) []int {
	out := make([]int, n)
	for i := range out {
		out[i] = weights[i%len(weights)]
	}
	return out
}

func reverse(s string) string {
	b := []byte(s)
	for i, j := 0, len(b)-1; i < j; i, j = i+1, j-1 {
		b[i], b[j] = b[j], b[i]
	}
	return string(b)
}

func luhn(value string) string {
	numerical := reverse(numerify(value))
	sum := 0
	for i := 0; i < len(numerical); i++ {
		n := (2 - i%2) * digit(numerical[i])
		for _, c := range strconv.Itoa(n) {
			sum += int(c - '0')
		}
	}
	return strconv.Itoa(pymod(10-sum, 10))
}

// iso7064 is the ISO 7064 MOD 97-10 family: pre returns the number modulo 97 and post
// turns the remainder into the check digits.
func iso7064(pre func([]string) int, post func(int) int) func([]string) (string, error) {
	return func(c []string) (string, error) {
		return fmt.Sprintf("%02d", post(pre(c))), nil
	}
}

func mod97Pre(c []string) int { return mod97(numerify(strings.Join(c, "")) + "00") }

// iso7064Mod97 computes the IBAN check digits and the national ones of several countries.
var iso7064Mod97 = &funcAlgo{computeFn: iso7064(mod97Pre, func(r int) int { return 98 - r })}

func init() {
	// Bosnia and Herzegovina, Montenegro, North Macedonia, Portugal, Serbia, Slovenia,
	// East Timor, Kosovo
	register(iso7064Mod97, "default", "BA", "ME", "MK", "PT", "RS", "SI", "TL", "XK")

	// Mauretania, Tunisia
	register(&funcAlgo{computeFn: iso7064(mod97Pre, func(r int) int { return 97 - r })},
		"default", "MR", "TN")

	// Belgium: the empty checksum "00" is not appended.
	register(&funcAlgo{computeFn: iso7064(
		func(c []string) int { return mod97(numerify(strings.Join(c, ""))) },
		func(r int) int {
			if r == 0 {
				return 97
			}
			return r
		},
	)}, "default", "BE")

	// France, Monaco
	register(&funcAlgo{computeFn: iso7064(
		func(c []string) int {
			return pymod(89*mod97(frNumerify(c[0]))+15*mod97(frNumerify(c[1]))+3*mod97(frNumerify(c[2])), 97)
		},
		func(r int) int { return 97 - r },
	)}, "default", "FR", "MC")

	register(czechAlgorithm(), "default", "CZ", "SK")

	// Estonia
	register(&funcAlgo{
		acc: []Component{BranchCode, AccountCode},
		computeFn: func(c []string) (string, error) {
			v := reverse(strings.Join(c, ""))
			d := weighted(v, 10, cycleWeights([]int{7, 3, 1}, len(v)))
			if d != 0 {
				d = 10 - d
			}
			return strconv.Itoa(d), nil
		},
	}, "default", "EE")

	// Finland
	register(&funcAlgo{
		acc:       []Component{BankCode, AccountCode},
		computeFn: func(c []string) (string, error) { return luhn(strings.Join(c, "")), nil },
	}, "default", "FI")

	register(icelandAlgorithm(), "default", "IS")

	// Italy, San Marino
	register(&funcAlgo{computeFn: italyCompute}, "default", "IT", "SM")

	// Norway
	register(&funcAlgo{
		acc: []Component{BankCode, AccountCode},
		computeFn: func(c []string) (string, error) {
			d := 11 - weighted(strings.Join(c, ""), 11, []int{5, 4, 3, 2, 7, 6, 5, 4, 3, 2})
			if d == 10 {
				return "", newError(ErrInvalidAccountCode, "Check digit does not compute: Invalid account code.")
			}
			return strconv.Itoa(d % 11), nil
		},
	}, "default", "NO")

	// Poland
	register(&funcAlgo{
		acc: []Component{BankCode, BranchCode},
		computeFn: func(c []string) (string, error) {
			d := weighted(strings.Join(c, ""), 10, []int{3, 9, 7, 1, 3, 9, 7})
			if d != 0 {
				d = 10 - d
			}
			return strconv.Itoa(d), nil
		},
	}, "default", "PL")

	// Spain
	register(&funcAlgo{
		computeFn: func(c []string) (string, error) {
			weights := []int{1, 2, 4, 8, 5, 10, 9, 7, 3, 6}
			d1 := esReconcile(11 - weighted(c[0]+c[1], 11, weights[2:]))
			d2 := esReconcile(11 - weighted(c[2], 11, weights))
			return fmt.Sprintf("%d%d", d1, d2), nil
		},
	}, "default", "ES")
}

// frLetters maps the letters A to Z to digits for the French RIB key.
const frLetters = "12345678912345678923456789"

func frNumerify(value string) string {
	b := make([]byte, len(value))
	for i := 0; i < len(value); i++ {
		c := value[i]
		switch {
		case c >= '0' && c <= '9':
			b[i] = c
		case c >= 'A' && c <= 'Z':
			b[i] = frLetters[c-'A']
		default:
			panic(inputPanic{fmt.Sprintf("invalid character %q", c)})
		}
	}
	return string(b)
}

func esReconcile(n int) int {
	switch n {
	case 11:
		return 0
	case 10:
		return 1
	}
	return n
}

func czechAlgorithm() algorithm {
	weights := []int{6, 3, 7, 9, 10, 5, 8, 4, 2, 1}
	solveCode := func(code string, w []int) (string, bool) {
		head := ""
		if code != "" {
			head = code[:len(code)-1]
		}
		for d := '0'; d <= '9'; d++ {
			candidate := head + string(d)
			if weighted(candidate, 11, w) == 0 {
				return candidate, true
			}
		}
		return "", false
	}
	return &funcAlgo{
		acc:       []Component{BranchCode, AccountCode},
		computeFn: func([]string) (string, error) { return "", nil },
		validateFn: func(c []string, _ string) (bool, error) {
			return weighted(c[0], 11, weights[4:]) == 0 && weighted(c[1], 11, weights) == 0, nil
		},
		solveFn: func(c []string) ([]string, error) {
			// There is no dedicated check digit: the whole branch and account codes must
			// each weigh to 0 mod 11. Their trailing position has weight 1, so cycling it
			// reaches every residue but one.
			branch, ok1 := solveCode(c[0], weights[4:])
			account, ok2 := solveCode(c[1], weights)
			if !ok1 || !ok2 {
				return nil, nil
			}
			return []string{branch, account}, nil
		},
	}
}

func icelandAlgorithm() algorithm {
	const checkDigitIndex = 8
	compute := func(c []string) (string, error) {
		r := weighted(c[0], 11, []int{3, 2, 7, 6, 5, 4, 3, 2})
		if r == 0 {
			return "0", nil
		}
		return strconv.Itoa(11 - r), nil
	}
	validate := func(c []string, _ string) (bool, error) {
		got, err := compute(c)
		if err != nil {
			return false, err
		}
		if len(c[0]) <= checkDigitIndex {
			panic(inputPanic{"account holder id too short"})
		}
		return got == c[0][checkDigitIndex:checkDigitIndex+1], nil
	}
	return &funcAlgo{
		acc:        []Component{AccountHolderID},
		computeFn:  compute,
		validateFn: validate,
		solveFn: func(c []string) ([]string, error) {
			id := c[0]
			if len(id) <= checkDigitIndex {
				panic(inputPanic{"account holder id too short"})
			}
			for d := '0'; d <= '9'; d++ {
				candidate := id[:checkDigitIndex] + string(d) + id[checkDigitIndex+1:]
				if ok, _ := validate([]string{candidate}, ""); ok {
					return []string{candidate}, nil
				}
			}
			return nil, nil
		},
	}
}

var italyOdds = []int{1, 0, 5, 7, 9, 13, 15, 17, 19, 21, 2, 4, 18, 20, 11, 3, 6, 8, 12, 14, 16, 10, 22, 25, 24, 23}

func italyIndex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'A' && c <= 'Z':
		return int(c - 'A')
	case c >= 'a' && c <= 'z':
		return int(c - 'a')
	}
	panic(inputPanic{fmt.Sprintf("invalid character %q", c)})
}

func italyCompute(c []string) (string, error) {
	value := strings.Join(c, "")
	sum := 0
	for i := 0; i < len(value); i++ {
		if (i+1)%2 == 0 {
			sum += italyIndex(value[i])
		} else {
			sum += italyOdds[italyIndex(value[i])]
		}
	}
	return string(rune('A' + sum%26)), nil
}
