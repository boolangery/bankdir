package schwifty

// Checksum methods of the German banks ("Prüfzifferberechnungsmethoden"). A description of
// the methods can be found on the website of the Deutsche Bundesbank:
//
// https://www.bundesbank.de/resource/blob/603320/16a80c739bbbae592ca575905975c2d0/mL/pruefzifferberechnungsmethoden-data.pdf
//
// Most methods are variants of each other. A method is a wm (weighted modulus) value
// whose hooks replace the default steps; deriving a method from another copies the value,
// hooks included, so that variations are inherited.

import (
	"errors"
	"strconv"
	"strings"
)

const accountCodeLength = 10

func checkAccountCode(acct string) error {
	if len(acct) != accountCodeLength {
		return newError(ErrInvalidAccountCode, "Account code must be %d digits long, got %d", accountCodeLength, len(acct))
	}
	return nil
}

func errChecksum(format string, args ...any) error {
	return newError(ErrInvalidBBANChecksum, format, args...)
}

func digitSum(n int) int {
	if n < 10 {
		return n
	}
	if n < 100 {
		return n/10 + n%10
	}
	sum := 0
	for _, c := range strconv.Itoa(n) {
		sum += int(c - '0')
	}
	return sum
}

// num parses an account code (or a part of it) as a number.
func num(s string) int64 { return int64(atoi(s)) }

// at returns s[i] as a string.
func at(s string, i int) string {
	if i < 0 || i >= len(s) {
		panic(inputPanic{"index out of range"})
	}
	return s[i : i+1]
}

type positions struct{ start, end, check int }

// wm is a weighted modulus method. Zero hooks fall back to the default behavior.
type wm struct {
	modulus   int
	minuend   int
	noMinuend bool
	pos       positions
	reverse   bool
	weights   []int

	adjustInput func(acct string) string
	positionsFn func(acct string) positions
	digitsHook  func(w *wm, acct, digits string) (string, error)
	summand     func(d, weight int) int
	sumHook     func(sum int) int
	remainderFn func(n int) int
	reconcileFn func(checksum, remainder int, acct string) (int, error)
	computeFn   func(w *wm, c []string) (string, error)
	validateFn  func(w *wm, c []string, expected string) (bool, error)
	solveFn     func(w *wm, c []string) ([]string, error)
}

// derive returns a copy of w modified by mods.
func derive(w *wm, mods ...func(*wm)) *wm {
	c := *w
	for _, m := range mods {
		m(&c)
	}
	return &c
}

func at10(start, end, check int) func(*wm) {
	return func(w *wm) { w.pos = positions{start, end, check} }
}

func weightsOf(ws ...int) func(*wm) { return func(w *wm) { w.weights = ws } }

func forward(w *wm) { w.reverse = false }

func (w *wm) accepts() []Component { return []Component{AccountCode} }

func (w *wm) adjust(acct string) string {
	if w.adjustInput != nil {
		return w.adjustInput(acct)
	}
	return acct
}

func (w *wm) getPositions(acct string) positions {
	if w.positionsFn != nil {
		return w.positionsFn(acct)
	}
	return w.pos
}

func (w *wm) getDigits(acct string) (string, error) {
	if err := checkAccountCode(acct); err != nil {
		return "", err
	}
	p := w.getPositions(acct)
	digits := acct[p.start-1 : p.end]
	if w.reverse {
		digits = reverse(digits)
	}
	if w.digitsHook != nil {
		return w.digitsHook(w, acct, digits)
	}
	return digits, nil
}

func (w *wm) weightedSum(digits string) int {
	sum := 0
	for i := 0; i < len(digits); i++ {
		d, weight := digit(digits[i]), w.weights[i%len(w.weights)]
		if w.summand != nil {
			sum += w.summand(d, weight)
		} else {
			sum += d * weight
		}
	}
	if w.sumHook != nil {
		sum = w.sumHook(sum)
	}
	return sum
}

// computeR computes the check digit and returns the remainder it was derived from.
func (w *wm) computeR(c []string) (string, int, error) {
	acct := c[0]
	digits, err := w.getDigits(w.adjust(acct))
	if err != nil {
		return "", 0, err
	}
	sum := w.weightedSum(digits)
	var remainder int
	if w.remainderFn != nil {
		remainder = w.remainderFn(sum)
	} else {
		remainder = pymod(sum, w.modulus)
	}
	checksum := remainder
	if !w.noMinuend {
		checksum = w.minuend - remainder
	}
	if w.reconcileFn != nil {
		checksum, err = w.reconcileFn(checksum, remainder, acct)
		if err != nil {
			return "", remainder, err
		}
	} else if checksum >= 10 {
		checksum = 0
	}
	return strconv.Itoa(checksum), remainder, nil
}

func (w *wm) compute(c []string) (string, error) {
	if w.computeFn != nil {
		return w.computeFn(w, c)
	}
	d, _, err := w.computeR(c)
	return d, err
}

// checkDigitOf returns the check digit that the account code carries.
func (w *wm) checkDigitOf(acct string) string {
	return at(acct, w.getPositions(acct).check-1)
}

func (w *wm) baseValidate(c []string) (bool, error) {
	acct := w.adjust(c[0])
	d, err := w.compute(c)
	if err != nil {
		return false, err
	}
	return d == w.checkDigitOf(acct), nil
}

func (w *wm) validate(c []string, expected string) (bool, error) {
	if w.validateFn != nil {
		return w.validateFn(w, c, expected)
	}
	return w.baseValidate(c)
}

// baseSolve tries every value at the check digit position and keeps the one the method
// accepts, using validate as the oracle so that every quirk of a method is honored.
func (w *wm) baseSolve(c []string) ([]string, error) {
	acct := c[0]
	if err := checkAccountCode(acct); err != nil {
		return nil, err
	}
	index := w.getPositions(acct).check - 1
	for d := '0'; d <= '9'; d++ {
		candidate := acct[:index] + string(d) + acct[index+1:]
		ok, err := w.validate([]string{candidate}, "")
		if errors.Is(err, ErrInvalidBBANChecksum) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if ok {
			return []string{candidate}, nil
		}
	}
	return nil, nil
}

func (w *wm) solve(c []string) ([]string, error) {
	if w.solveFn != nil {
		return w.solveFn(w, c)
	}
	return w.baseSolve(c)
}

// --- composite methods ---

func componentsFor(accepts []Component, variant algorithm, c []string) []string {
	out := make([]string, 0, len(variant.accepts()))
	for _, want := range variant.accepts() {
		idx := -1
		for i, have := range accepts {
			if have == want {
				idx = i
			}
		}
		if idx < 0 {
			panic(inputPanic{"variant needs component " + string(want)})
		}
		out = append(out, c[idx])
	}
	return out
}

func solveWith(accepts []Component, variant algorithm, c []string) ([]string, error) {
	solved, err := variant.solve(componentsFor(accepts, variant, c))
	if err != nil || solved == nil {
		return nil, err
	}
	values := map[Component]string{}
	for i, comp := range accepts {
		values[comp] = c[i]
	}
	for i, comp := range variant.accepts() {
		values[comp] = solved[i]
	}
	out := make([]string, len(accepts))
	for i, comp := range accepts {
		out[i] = values[comp]
	}
	return out, nil
}

func accountOf(accepts []Component, c []string) string {
	for i, comp := range accepts {
		if comp == AccountCode {
			return c[i]
		}
	}
	panic(inputPanic{"no account code"})
}

// fallback checks the account code with each variant in turn until one accepts it. A
// variant that fails with ErrInvalidBBANChecksum counts as rejecting the account code.
type fallback struct {
	acc            []Component
	variants       []algorithm
	allowsFallback func(acct string) bool
}

func newFallback(variants ...algorithm) *fallback {
	return &fallback{acc: []Component{AccountCode}, variants: variants}
}

func (f *fallback) accepts() []Component { return f.acc }

func (f *fallback) compute(c []string) (string, error) {
	return f.variants[0].compute(componentsFor(f.acc, f.variants[0], c))
}

func (f *fallback) validate(c []string, expected string) (bool, error) {
	acct := accountOf(f.acc, c)
	for _, v := range f.variants {
		ok, err := v.validate(componentsFor(f.acc, v, c), expected)
		if err != nil && !errors.Is(err, ErrInvalidBBANChecksum) {
			return false, err
		}
		if err == nil && ok {
			return true, nil
		}
		if f.allowsFallback != nil && !f.allowsFallback(acct) {
			return false, nil
		}
	}
	return false, nil
}

func (f *fallback) solve(c []string) ([]string, error) {
	for _, v := range f.variants {
		solved, err := solveWith(f.acc, v, c)
		if err != nil {
			return nil, err
		}
		if solved == nil {
			continue
		}
		ok, err := f.validate(solved, "")
		if err != nil {
			return nil, err
		}
		if ok {
			return solved, nil
		}
	}
	return nil, nil
}

// selected checks the account code with the one variant the account code selects. A nil
// variant means that the account code is invalid.
type selected struct {
	name       string
	acc        []Component
	getVariant func(acct string) (algorithm, error)
}

func newSelected(name string, get func(acct string) (algorithm, error)) *selected {
	return &selected{name: name, acc: []Component{AccountCode}, getVariant: get}
}

func (s *selected) accepts() []Component { return s.acc }

func (s *selected) compute(c []string) (string, error) {
	v, err := s.getVariant(accountOf(s.acc, c))
	if err != nil {
		return "", err
	}
	if v == nil {
		return "", errChecksum("Account code matches no variant of method %s", s.name)
	}
	return v.compute(componentsFor(s.acc, v, c))
}

func (s *selected) validate(c []string, expected string) (bool, error) {
	v, err := s.getVariant(accountOf(s.acc, c))
	if err != nil || v == nil {
		return false, err
	}
	return v.validate(componentsFor(s.acc, v, c), expected)
}

func (s *selected) solve(c []string) ([]string, error) {
	v, err := s.getVariant(accountOf(s.acc, c))
	if err != nil || v == nil {
		return nil, err
	}
	return solveWith(s.acc, v, c)
}

// acceptedRanges is method 09 for the account codes in the half-open ranges, and invalid
// for all others.
type acceptedRanges struct{ ranges [][2]int64 }

func (a *acceptedRanges) contains(acct string) (bool, error) {
	if err := checkAccountCode(acct); err != nil {
		return false, err
	}
	n := num(acct)
	for _, r := range a.ranges {
		if n >= r[0] && n < r[1] {
			return true, nil
		}
	}
	return false, nil
}

func (a *acceptedRanges) accepts() []Component                        { return []Component{AccountCode} }
func (a *acceptedRanges) compute([]string) (string, error)            { return "", nil }
func (a *acceptedRanges) validate(c []string, _ string) (bool, error) { return a.contains(c[0]) }
func (a *acceptedRanges) solve(c []string) ([]string, error) {
	ok, err := a.contains(c[0])
	if err != nil || !ok {
		return nil, err
	}
	return c, nil
}

func inRanges(n int64, ranges ...[2]int64) bool {
	for _, r := range ranges {
		if n >= r[0] && n < r[1] {
			return true
		}
	}
	return false
}

// --- ESER account numbers (methods 52, 53 and C0) ---

var eserWeights = []int{2, 4, 8, 5, 10, 9, 7, 3, 6, 1, 2, 4}

// eserCheckDigit returns the check digit of the ESER account number head + P + tail, or
// "" if there is none.
func eserCheckDigit(head, tail string) string {
	digits := reverse(head + "0" + tail)
	sum := 0
	for i := 0; i < len(digits) && i < len(eserWeights); i++ {
		sum += digit(digits[i]) * eserWeights[i]
	}
	remainder := sum % 11
	weight := eserWeights[len(tail)]
	for cd := 0; cd < 10; cd++ {
		if (remainder+cd*weight)%11 == 10 {
			return strconv.Itoa(cd)
		}
	}
	return ""
}

// --- the methods ---

var (
	mod10 = &wm{modulus: 10, minuend: 10, reverse: true}
	mod11 = &wm{modulus: 11, minuend: 11, reverse: true}
	mod7  = &wm{modulus: 7, minuend: 7, reverse: true, reconcileFn: func(checksum, _ int, _ string) (int, error) {
		return pymod(checksum, 7), nil
	}}
)

func digitSumSummand(d, weight int) int { return digitSum(d * weight) }

func reconcile02(checksum, remainder int, _ string) (int, error) {
	if remainder == 0 {
		return 0, nil
	}
	if remainder == 1 {
		return 0, errChecksum("Invalid remainder: %d", remainder)
	}
	return checksum, nil
}

func reconcileRemainder10(checksum, remainder int, _ string) (int, error) {
	// The remainder is the check digit, so there is none for a remainder of 10.
	if remainder == 10 {
		return 0, errChecksum("Invalid remainder: %d", remainder)
	}
	return checksum, nil
}

func defaultReconcile(checksum int) int {
	if checksum >= 10 {
		return 0
	}
	return checksum
}

// withMinAccount is method 08: the method w, but account codes below min are not checked.
func withMinAccount(w *wm, min int64) *wm {
	return derive(w, func(m *wm) {
		m.computeFn = func(w *wm, c []string) (string, error) {
			if err := checkAccountCode(c[0]); err != nil {
				return "", err
			}
			if num(c[0]) < min {
				return "", nil
			}
			d, _, err := w.computeR(c)
			return d, err
		}
		m.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			if err := checkAccountCode(c[0]); err != nil {
				return false, err
			}
			if num(c[0]) < min {
				return true, nil
			}
			return w.baseValidate(c)
		}
	})
}

// validateShifted validates the account code, and if that fails and it starts with
// prefix, the account code shifted left by len(prefix), which is how methods treat an
// omitted sub-account number.
func validateShifted(prefix string) func(w *wm, c []string, _ string) (bool, error) {
	return func(w *wm, c []string, _ string) (bool, error) {
		acct := c[0]
		if err := checkAccountCode(acct); err != nil {
			return false, err
		}
		ok, err := w.baseValidate(c)
		if err != nil || ok {
			return ok, err
		}
		if strings.HasPrefix(acct, prefix) {
			return w.baseValidate([]string{acct[len(prefix):] + prefix})
		}
		return false, nil
	}
}

func algorithm09() algorithm {
	return &funcAlgo{
		acc:        []Component{AccountCode},
		computeFn:  func([]string) (string, error) { return "", nil },
		validateFn: func([]string, string) (bool, error) { return true, nil },
	}
}

func algorithm29() algorithm {
	table := [4][10]int{
		{0, 1, 5, 9, 3, 7, 4, 8, 2, 6},
		{0, 1, 7, 6, 9, 8, 3, 2, 5, 4},
		{0, 1, 8, 4, 6, 2, 9, 5, 7, 3},
		{0, 1, 2, 3, 4, 5, 6, 7, 8, 9},
	}
	rows := []int{1, 4, 3, 2, 1, 4, 3, 2, 1}
	compute := func(c []string) (string, error) {
		acct := c[0]
		if err := checkAccountCode(acct); err != nil {
			return "", err
		}
		total := 0
		for i, row := range rows {
			total += table[row-1][digit(acct[i])]
		}
		return strconv.Itoa((10 - total%10) % 10), nil
	}
	return &funcAlgo{
		acc:       []Component{AccountCode},
		computeFn: compute,
		validateFn: func(c []string, _ string) (bool, error) {
			d, err := compute(c)
			if err != nil {
				return false, err
			}
			return d == c[0][9:], nil
		},
		solveFn: func(c []string) ([]string, error) {
			d, err := compute(c)
			if err != nil {
				return nil, err
			}
			return []string{c[0][:9] + d}, nil
		},
	}
}

func init() {
	a00 := derive(mod10, at10(1, 9, 10), weightsOf(2, 1), func(w *wm) { w.summand = digitSumSummand })
	a01 := derive(mod10, at10(1, 9, 10), weightsOf(3, 7, 1))
	a02 := derive(mod11, at10(1, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 8, 9), func(w *wm) { w.reconcileFn = reconcile02 })
	a03 := derive(a01, weightsOf(2, 1))
	a04 := derive(a02, weightsOf(2, 3, 4, 5, 6, 7))
	a05 := derive(a01, weightsOf(7, 3, 1))
	a06 := derive(mod11, at10(1, 9, 10), weightsOf(2, 3, 4, 5, 6, 7))
	a07 := derive(a02, weightsOf(2, 3, 4, 5, 6, 7, 8, 9, 10))
	a08 := withMinAccount(a00, 60_000)
	a09 := algorithm09()
	a10 := derive(a06, weightsOf(2, 3, 4, 5, 6, 7, 8, 9, 10))
	a11 := derive(a10, func(w *wm) {
		w.reconcileFn = func(checksum, _ int, _ string) (int, error) {
			if checksum == 10 {
				return 9, nil
			}
			return defaultReconcile(checksum), nil
		}
	})
	a13 := derive(a00, at10(2, 7, 8), weightsOf(2, 1), func(w *wm) { w.validateFn = validateShifted("00") })
	a14 := derive(a02, at10(4, 9, 10), weightsOf(2, 3, 4, 5, 6, 7))
	a15 := derive(a06, at10(6, 9, 10), weightsOf(2, 3, 4, 5))
	a16 := derive(a06, at10(1, 9, 10), weightsOf(2, 3, 4, 5, 6, 7), func(w *wm) {
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			d, remainder, err := w.computeR(c)
			if err != nil {
				return false, err
			}
			index := w.pos.check - 1
			if remainder == 1 && at(acct, index-1) == at(acct, index) {
				return true, nil
			}
			return d == at(acct, index), nil
		}
	})
	a17 := derive(mod11, at10(2, 7, 8), forward, weightsOf(1, 2), func(w *wm) {
		w.minuend = 10
		w.sumHook = func(s int) int { return s - 1 }
		w.summand = digitSumSummand
	})
	a18 := derive(a01, weightsOf(3, 9, 7, 1))
	a19 := derive(a06, weightsOf(2, 3, 4, 5, 6, 7, 8, 9, 1))
	a20 := derive(a06, weightsOf(2, 3, 4, 5, 6, 7, 8, 9, 3))
	a21 := derive(a00, weightsOf(2, 1), func(w *wm) {
		w.remainderFn = func(n int) int {
			for n >= 10 {
				n = digitSum(n)
			}
			return n
		}
	})
	a22 := derive(a01, weightsOf(3, 1), func(w *wm) { w.summand = func(d, weight int) int { return d * weight % 10 } })
	a23 := derive(a16, at10(1, 6, 7), weightsOf(2, 3, 4, 5, 6, 7))
	a24 := derive(mod10, at10(1, 9, 10), forward, weightsOf(1, 2, 3), func(w *wm) {
		w.noMinuend = true
		w.digitsHook = func(_ *wm, _, digits string) (string, error) {
			switch digits[0] {
			case '3', '4', '5', '6':
				digits = digits[1:]
			case '9':
				digits = digits[3:]
			}
			return strings.TrimLeft(digits, "0"), nil
		}
		w.summand = func(d, weight int) int { return (d*weight + weight) % 11 }
	})
	a25 := derive(mod11, at10(2, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 8, 9), func(w *wm) {
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			d, remainder, err := w.computeR(c)
			if err != nil {
				return false, err
			}
			result := d == w.checkDigitOf(acct)
			if remainder == 1 && !strings.Contains("89", at(acct, 1)) {
				return false, nil
			}
			return result, nil
		}
	})
	a26 := derive(a06, at10(1, 7, 8), weightsOf(2, 3, 4, 5, 6, 7), func(w *wm) {
		w.adjustInput = func(acct string) string {
			if strings.HasPrefix(acct, "00") {
				return acct[2:] + "00"
			}
			return acct
		}
	})
	a29 := algorithm29()
	a27 := newSelected("27", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		if num(acct) >= 1_000_000_000 {
			return a29, nil
		}
		return a00, nil
	})
	a28 := derive(a06, at10(1, 7, 8), weightsOf(2, 3, 4, 5, 6, 7, 8))
	a30 := derive(mod10, at10(1, 9, 10), forward, weightsOf(2, 0, 0, 0, 0, 1, 2, 1, 2))
	a31 := derive(mod11, at10(1, 9, 10), weightsOf(9, 8, 7, 6, 5, 4, 3, 2, 1), func(w *wm) {
		w.noMinuend = true
		w.reconcileFn = reconcileRemainder10
	})
	a32 := derive(a06, at10(4, 9, 10), weightsOf(2, 3, 4, 5, 6, 7))
	a33 := derive(a06, at10(5, 9, 10), weightsOf(2, 3, 4, 5, 6))
	a34 := derive(a06, at10(1, 7, 8), weightsOf(2, 4, 8, 5, 10, 9, 7))
	a38 := derive(a06, at10(4, 9, 10), weightsOf(2, 4, 8, 5, 10, 9))
	a40 := derive(a06, weightsOf(2, 4, 8, 5, 10, 9, 7, 3, 6))
	a41 := derive(a00, func(w *wm) {
		base := w.pos
		w.positionsFn = func(acct string) positions {
			// Positions 1 to 3 are not part of the calculation if position 4 is a 9.
			if at(acct, 3) == "9" {
				return positions{4, 9, 10}
			}
			return base
		}
	})
	a42 := derive(a06, at10(2, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 8, 9))
	a43 := derive(a01, weightsOf(1, 2, 3, 4, 5, 6, 7, 8, 9))
	a44 := derive(a06, at10(5, 9, 10), weightsOf(2, 4, 8, 5, 10))
	a46 := derive(a06, at10(3, 7, 8), weightsOf(2, 3, 4, 5, 6))
	a47 := derive(a06, at10(4, 8, 9), weightsOf(2, 3, 4, 5, 6))
	a48 := derive(a06, at10(3, 8, 9), weightsOf(2, 3, 4, 5, 6, 7))
	a50 := derive(a06, at10(1, 6, 7), weightsOf(2, 3, 4, 5, 6, 7), func(w *wm) { w.validateFn = validateShifted("000") })

	// Method 51 and the exception for Sachkonten (general ledger accounts, a 9 at position
	// 3), which methods 81 and A8 share.
	isSachkonto := func(acct string) (bool, error) {
		if err := checkAccountCode(acct); err != nil {
			return false, err
		}
		return acct[2] == '9', nil
	}
	sachkonten := newFallback(
		derive(mod11, at10(3, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 8)),
		derive(mod11, at10(1, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 8, 9, 10)),
	)
	a51Methods := newFallback(
		a32, a33,
		derive(a00, at10(4, 9, 10)),
		derive(mod7, at10(5, 9, 10), weightsOf(2, 3, 4, 5, 6)),
	)
	sachkontoOr := func(other algorithm) func(string) (algorithm, error) {
		return func(acct string) (algorithm, error) {
			sk, err := isSachkonto(acct)
			if err != nil {
				return nil, err
			}
			if sk {
				return sachkonten, nil
			}
			return other, nil
		}
	}
	a51 := newSelected("51", sachkontoOr(a51Methods))

	isNineDigits := func(acct string) bool { return acct[0] == '0' && acct[1] != '0' }
	eser53 := func(bank, acct string) string {
		// Bank code XXX5XXXX and account code 0XTPXXXXXX give the ESER account number
		// XXTX-XP-XXXXXX, with the leading zeros of the last part dropped.
		if len(bank) < 8 {
			panic(inputPanic{"bank code too short"})
		}
		head := bank[4:6] + acct[2:3] + bank[7:8] + acct[1:2]
		return eserCheckDigit(head, strings.TrimLeft(acct[4:], "0"))
	}
	a53 := &funcAlgo{
		acc: []Component{BankCode, AccountCode},
		computeFn: func(c []string) (string, error) {
			bank, acct := c[0], c[1]
			if err := checkAccountCode(acct); err != nil {
				return "", err
			}
			if acct[0] == '9' {
				return a20.compute([]string{acct})
			}
			if isNineDigits(acct) {
				return eser53(bank, acct), nil
			}
			return "", errChecksum("Method 53 only checks 9-digit or 10-digit account codes")
		},
		validateFn: func(c []string, expected string) (bool, error) {
			bank, acct := c[0], c[1]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if acct[0] == '9' {
				return a20.validate([]string{acct}, expected)
			}
			if isNineDigits(acct) {
				return eser53(bank, acct) == acct[3:4], nil
			}
			return false, nil
		},
		solveFn: func(c []string) ([]string, error) {
			bank, acct := c[0], c[1]
			if err := checkAccountCode(acct); err != nil {
				return nil, err
			}
			if acct[0] == '9' {
				solved, err := a20.solve([]string{acct})
				if err != nil || solved == nil {
					return nil, err
				}
				return []string{bank, solved[0]}, nil
			}
			if !isNineDigits(acct) {
				return nil, nil
			}
			cd := eser53(bank, acct)
			if cd == "" {
				return nil, nil
			}
			return []string{bank, acct[:3] + cd + acct[4:]}, nil
		},
	}

	a56 := derive(mod11, at10(1, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 2, 3, 4), func(w *wm) {
		w.reconcileFn = func(checksum, remainder int, acct string) (int, error) {
			if checksum < 10 {
				return checksum, nil
			}
			// Account codes starting with 9 use 7 for a result of 10 and 8 for 11.
			if acct[0] != '9' {
				return 0, errChecksum("Invalid remainder: %d", remainder)
			}
			if checksum == 10 {
				return 7, nil
			}
			return 8, nil
		}
	})

	a57v1 := derive(a00, weightsOf(1, 2))
	a57v2 := derive(a00, at10(1, 10, 3), forward, weightsOf(1, 2), func(w *wm) {
		w.digitsHook = func(_ *wm, _, digits string) (string, error) { return digits[:2] + digits[3:], nil }
	})
	a57v4valid := func(acct string) bool {
		m := num(acct[2:4])
		return 1 <= m && m <= 12 && num(acct[6:9]) < 500
	}
	a57v4 := &funcAlgo{
		acc:        []Component{AccountCode},
		computeFn:  func([]string) (string, error) { return "", nil },
		validateFn: func(c []string, _ string) (bool, error) { return a57v4valid(c[0]), nil },
		solveFn: func(c []string) ([]string, error) {
			if a57v4valid(c[0]) {
				return c, nil
			}
			return nil, nil
		},
	}
	a57 := newSelected("57", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		prefix := num(acct[:2])
		switch {
		case acct == "0185125434" || strings.HasPrefix(acct, "777777") || strings.HasPrefix(acct, "888888"):
			return a09, nil
		case prefix == 0:
			return nil, nil
		case prefix <= 31:
			return a57v4, nil
		case prefix == 51 || prefix == 55 || prefix == 61 || prefix == 64 || prefix == 65 || prefix == 66 ||
			prefix == 70 || (prefix >= 73 && prefix <= 82) || prefix == 88 || prefix == 94 || prefix == 95:
			return a57v1, nil
		case prefix == 40 || prefix == 50 || prefix == 91 || prefix == 99:
			return a09, nil
		}
		return a57v2, nil
	})

	a58 := derive(a02, at10(5, 9, 10), weightsOf(2, 3, 4, 5, 6))
	a59 := withMinAccount(a00, 100_000_000)
	a60 := derive(a00, at10(3, 9, 10))
	a61 := derive(a00, at10(1, 7, 8), weightsOf(2, 1), func(w *wm) {
		w.digitsHook = func(_ *wm, acct, digits string) (string, error) {
			if acct[8] == '8' {
				digits = acct[9:10] + acct[8:9] + digits
			}
			return digits, nil
		}
	})
	leadingZero := func(w *wm, c []string) ([]string, error) {
		// The method only accepts account codes with a leading zero, which the check digit
		// alone cannot supply, so set it before solving for the check digit.
		acct := c[0]
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		return w.baseSolve([]string{"0" + acct[1:]})
	}
	a63 := derive(mod10, at10(2, 7, 8), weightsOf(2, 1), func(w *wm) {
		w.summand = digitSumSummand
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if acct[0] != '0' {
				return false, nil
			}
			ok, err := w.baseValidate(c)
			if err != nil || ok {
				return ok, err
			}
			if strings.HasPrefix(acct, "000") {
				return w.baseValidate([]string{acct[2:] + "00"})
			}
			return false, nil
		}
		w.solveFn = leadingZero
	})
	a64 := derive(a06, at10(1, 6, 7), forward, weightsOf(9, 10, 5, 8, 4, 2))
	a65 := derive(a00, at10(1, 7, 8), forward, func(w *wm) {
		w.digitsHook = func(_ *wm, acct, digits string) (string, error) {
			if acct[8] == '9' {
				digits += acct[8:]
			}
			return digits, nil
		}
	})
	a66 := derive(mod11, at10(2, 9, 10), weightsOf(2, 3, 4, 5, 6, 0, 0, 7), func(w *wm) {
		w.reconcileFn = func(checksum, remainder int, _ string) (int, error) {
			switch remainder {
			case 0:
				return 1, nil
			case 1:
				return 0, nil
			}
			return checksum, nil
		}
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if acct[0] != '0' {
				return false, nil
			}
			if acct[1] == '9' {
				return true, nil
			}
			return w.baseValidate(c)
		}
		w.solveFn = leadingZero
	})
	a67 := derive(a00, at10(1, 7, 8))
	a68 := derive(a00, at10(1, 9, 10), weightsOf(2, 1), func(w *wm) {
		w.digitsHook = func(_ *wm, _, digits string) (string, error) {
			// The digits are reversed at this point, so the 7th position counted from the
			// right is at index 5 once the check digit is excluded.
			digits = strings.TrimRight(digits, "0")
			if len(digits) == 9 {
				if digits[5] != '9' {
					return "", errChecksum("10 digit long acccount codes require the 7th digit to be set to 9")
				}
				digits = digits[:6]
			}
			return digits, nil
		}
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if n := num(acct); n >= 400_000_000 && n <= 499_999_999 {
				return true, nil
			}
			ok, err := w.baseValidate(c)
			if err != nil {
				return false, err
			}
			if !ok {
				// Check again without the 7th and 8th position (counted from the right).
				d, err := w.compute([]string{acct[:2] + "00" + acct[4:]})
				if err != nil {
					return false, err
				}
				return d == at(acct, w.pos.check-1), nil
			}
			return true, nil
		}
		w.solveFn = func(w *wm, c []string) ([]string, error) {
			// A 10-digit account code requires a 9 at the 7th position (index 3).
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return nil, err
			}
			if acct[0] != '0' {
				acct = acct[:3] + "9" + acct[4:]
			}
			return w.baseSolve([]string{acct})
		}
	})
	a71 := derive(mod11, at10(2, 7, 10), forward, weightsOf(6, 5, 4, 3, 2, 1), func(w *wm) {
		w.reconcileFn = func(checksum, _ int, _ string) (int, error) {
			// A remainder of 1 gives 10, of which the tens digit 1 is the check digit.
			if checksum == 10 {
				return 1, nil
			}
			return defaultReconcile(checksum), nil
		}
	})
	a74v1 := derive(a00, func(w *wm) {
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			d, remainder, err := w.computeR(c)
			if err != nil {
				return false, err
			}
			if d == w.checkDigitOf(w.adjust(acct)) {
				return true, nil
			}
			// 6-digit account codes may also round the sum up to a multiple of 5; the
			// difference is the second check digit.
			if n := num(acct); n < 100_000 || n > 999_999 {
				return false, nil
			}
			return acct[len(acct)-1:] == strconv.Itoa(pymod(-remainder, 5)), nil
		}
	})
	a74 := newFallback(a74v1, a04)
	a75 := newSelected("75", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		n := num(acct)
		if n >= 100_000 && n < 10_000_000 {
			return derive(a00, at10(5, 9, 10)), nil
		}
		if n >= 100_000_000 && n < 1_000_000_000 {
			if acct[1] == '9' {
				return derive(a00, at10(3, 7, 8)), nil
			}
			return derive(a00, at10(2, 6, 7)), nil
		}
		return nil, nil
	})
	in76 := func(c byte) bool { return strings.IndexByte("046789", c) >= 0 }
	a76 := derive(mod11, at10(2, 7, 8), weightsOf(2, 3, 4, 5, 6, 7, 8), func(w *wm) {
		w.noMinuend = true
		w.digitsHook = func(_ *wm, _, digits string) (string, error) { return strings.TrimRight(digits, "0"), nil }
		w.reconcileFn = reconcileRemainder10
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if !in76(acct[0]) {
				return false, nil
			}
			// A remainder of 10 only rules out a check digit at position 8.
			ok, err := w.baseValidate(c)
			if err != nil && !errors.Is(err, ErrInvalidBBANChecksum) {
				return false, err
			}
			if err == nil && ok {
				return true, nil
			}
			// The sub-account number "00" may be omitted, which moves the check digit to
			// position 10.
			if strings.HasPrefix(acct, "00") && in76(acct[2]) {
				return w.baseValidate([]string{acct[2:] + "00"})
			}
			return false, nil
		}
		w.solveFn = func(w *wm, c []string) ([]string, error) {
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return nil, err
			}
			if !in76(acct[0]) {
				acct = "0" + acct[1:]
			}
			return w.baseSolve([]string{acct})
		}
	})
	a78v2 := &acceptedRanges{ranges: [][2]int64{{10_000_000, 100_000_000}}}
	a78 := newSelected("78", func(acct string) (algorithm, error) {
		ok, err := a78v2.contains(acct)
		if err != nil {
			return nil, err
		}
		if ok {
			return a78v2, nil
		}
		return a00, nil
	})
	a81 := newSelected("81", sachkontoOr(a32))
	a88 := derive(a06, at10(4, 9, 10), weightsOf(2, 3, 4, 5, 6, 7, 8), func(w *wm) {
		base := w.pos
		w.positionsFn = func(acct string) positions {
			if at(acct, 2) == "9" {
				return positions{3, 9, 10}
			}
			return base
		}
	})
	a91v1 := derive(a06, at10(1, 6, 7), weightsOf(2, 3, 4, 5, 6, 7))
	a91 := newFallback(
		a91v1,
		derive(a91v1, weightsOf(7, 6, 5, 4, 3, 2)),
		derive(a91v1, at10(1, 10, 7), weightsOf(2, 3, 4, 0, 5, 6, 7, 8, 9, 10)),
		derive(a91v1, weightsOf(2, 4, 8, 5, 10, 9)),
	)
	a92 := derive(a01, at10(4, 9, 10))
	customerNumber := func(w *wm) {
		w.positionsFn = func(acct string) positions {
			if strings.HasPrefix(acct, "0000") {
				return positions{5, 9, 10}
			}
			return positions{1, 5, 6}
		}
	}
	a93 := newFallback(
		derive(a06, weightsOf(2, 3, 4, 5, 6), customerNumber),
		derive(mod7, weightsOf(2, 3, 4, 5, 6), customerNumber),
	)
	a94 := derive(a00, weightsOf(1, 2))
	a95 := derive(a06, func(w *wm) {
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			if acct == "" {
				return false, nil
			}
			n := num(acct)
			if (n >= 1 && n <= 1_999_999) || (n >= 9_000_000 && n <= 25_999_999) ||
				(n >= 396_000_000 && n <= 499_999_999) || (n >= 700_000_000 && n <= 799_999_999) ||
				(n >= 910_000_000 && n <= 989_999_999) {
				return true, nil
			}
			return w.baseValidate(c)
		}
	})
	a96 := newFallback(a19, a00, &acceptedRanges{ranges: [][2]int64{{1_300_000, 99_400_000}}})
	a98 := newFallback(derive(a01, at10(3, 9, 10), weightsOf(3, 1, 7)), a32)
	a99 := derive(a06, func(w *wm) {
		w.validateFn = func(w *wm, c []string, _ string) (bool, error) {
			acct := c[0]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if n := num(acct); n >= 396_000_000 && n <= 499_999_999 {
				return true, nil
			}
			return w.baseValidate(c)
		}
	})
	a49 := newFallback(a00, a01)
	aA2 := newFallback(a00, a04)
	aA3 := newFallback(a00, a10)
	aA4chain1 := newFallback(a32, derive(mod7, at10(4, 9, 10), weightsOf(2, 3, 4, 5, 6, 7)), a93)
	aA4chain2 := newFallback(a33, a93)
	aA4 := newSelected("A4", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		if acct[2:4] == "99" {
			return aA4chain2, nil
		}
		return aA4chain1, nil
	})
	aA5 := newFallback(a00, a10)
	aA5.allowsFallback = func(acct string) bool { return acct[0] != '9' }
	byLeading := func(name string, match func(acct string) bool, yes, no algorithm) algorithm {
		return newSelected(name, func(acct string) (algorithm, error) {
			if err := checkAccountCode(acct); err != nil {
				return nil, err
			}
			if match(acct) {
				return yes, nil
			}
			return no, nil
		})
	}
	aA6 := byLeading("A6", func(a string) bool { return a[1] == '8' }, a00, a01)
	aA7 := newFallback(a00, a03)
	aA8 := newSelected("A8", sachkontoOr(newFallback(a32, derive(a00, at10(4, 9, 10)))))
	aB1 := newFallback(a05, a01, a00)
	aB2 := byLeading("B2", func(a string) bool { return a[0] == '8' || a[0] == '9' }, a00, a02)
	aB3 := byLeading("B3", func(a string) bool { return a[0] == '9' }, a06, a32)
	aB5 := newFallback(a05, a00)
	aB5.allowsFallback = func(acct string) bool { return acct[0] != '8' && acct[0] != '9' }
	aB6 := newSelected("B6", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		if n := num(acct[:5]); acct[0] != '0' || (n >= 2691 && n <= 2699) {
			return a20, nil
		}
		return a53, nil
	})
	aB6.acc = []Component{BankCode, AccountCode}
	aB7 := newSelected("B7", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		if inRanges(num(acct), [2]int64{1_000_000, 6_000_000}, [2]int64{700_000_000, 900_000_000}) {
			return a01, nil
		}
		return a09, nil
	})
	aB8 := newFallback(a20, a29, &acceptedRanges{ranges: [][2]int64{
		{5_100_000_000, 6_000_000_000}, {9_010_000_000, 9_110_000_000},
	}})
	aC1 := byLeading("C1", func(a string) bool { return a[0] == '5' }, derive(a17, at10(1, 9, 10)), a17)

	hasTwoLeadingZeros := func(acct string) bool { return strings.HasPrefix(acct, "00") && acct[2] != '0' }
	eserC0 := func(bank, acct string) string {
		// Bank code XXX5XXXX and account code 00XPXXXXXX give the ESER account number
		// XXXX-XP-XXXXXX, with the leading zeros of the last part dropped.
		if len(bank) < 8 {
			panic(inputPanic{"bank code too short"})
		}
		return eserCheckDigit(bank[4:8]+acct[2:3], strings.TrimLeft(acct[4:], "0"))
	}
	aC0 := &funcAlgo{
		acc: []Component{BankCode, AccountCode},
		computeFn: func(c []string) (string, error) {
			bank, acct := c[0], c[1]
			if err := checkAccountCode(acct); err != nil {
				return "", err
			}
			if hasTwoLeadingZeros(acct) {
				return eserC0(bank, acct), nil
			}
			return a20.compute([]string{acct})
		},
		validateFn: func(c []string, expected string) (bool, error) {
			bank, acct := c[0], c[1]
			if err := checkAccountCode(acct); err != nil {
				return false, err
			}
			if hasTwoLeadingZeros(acct) && eserC0(bank, acct) == acct[3:4] {
				return true, nil
			}
			return a20.validate([]string{acct}, expected)
		},
		solveFn: func(c []string) ([]string, error) {
			// Method 20 applies to every account code and always yields a check digit.
			solved, err := a20.solve([]string{c[1]})
			if err != nil || solved == nil {
				return nil, err
			}
			return []string{c[0], solved[0]}, nil
		},
	}
	aC2 := newFallback(a22, a00, a04)
	aC3 := byLeading("C3", func(a string) bool { return a[0] == '9' }, a58, a00)
	aC5v4 := &acceptedRanges{ranges: [][2]int64{
		{30_000_000, 60_000_000}, {7_000_000_000, 7_100_000_000}, {8_500_000_000, 8_600_000_000},
	}}
	aC5 := newSelected("C5", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		n := num(acct)
		switch {
		case inRanges(n, [2]int64{100_000, 900_000}, [2]int64{100_000_000, 900_000_000}):
			return a75, nil
		case strings.IndexByte("14569", acct[0]) >= 0:
			return a29, nil
		case acct[0] == '3':
			return a00, nil
		}
		if ok, _ := aC5v4.contains(acct); ok {
			return aC5v4, nil
		}
		return nil, nil
	})
	aC7 := newFallback(a63, a06)
	aC8 := newFallback(a00, a04, a07)
	aC9 := newFallback(a00, a07)
	aD0 := byLeading("D0", func(a string) bool { return strings.HasPrefix(a, "57") }, a09, a20)
	aD2 := newFallback(a95, a00, a68)
	aD6 := newFallback(a07, a03, a00)
	aD7 := derive(a00, func(w *wm) { w.noMinuend = true })
	aD8v2 := &acceptedRanges{ranges: [][2]int64{{10_000_000, 100_000_000}}}
	aD8 := newSelected("D8", func(acct string) (algorithm, error) {
		if err := checkAccountCode(acct); err != nil {
			return nil, err
		}
		if num(acct) >= 1_000_000_000 {
			return a00, nil
		}
		if ok, _ := aD8v2.contains(acct); ok {
			return aD8v2, nil
		}
		return nil, nil
	})
	aE0 := derive(a00, func(w *wm) { w.sumHook = func(s int) int { return s + 7 } })
	aE3 := newFallback(a00, a21)
	aE4 := newFallback(a02, a00)

	for name, a := range map[string]algorithm{
		"00": a00, "01": a01, "02": a02, "03": a03, "04": a04, "05": a05, "06": a06, "07": a07,
		"08": a08, "09": a09, "10": a10, "11": a11, "13": a13, "14": a14, "15": a15, "16": a16,
		"17": a17, "18": a18, "19": a19, "20": a20, "21": a21, "22": a22, "23": a23, "24": a24,
		"25": a25, "26": a26, "27": a27, "28": a28, "29": a29, "30": a30, "31": a31, "32": a32,
		"33": a33, "34": a34, "38": a38, "40": a40, "41": a41, "42": a42, "43": a43, "44": a44,
		"46": a46, "47": a47, "48": a48, "49": a49, "50": a50, "51": a51, "53": a53, "56": a56,
		"57": a57, "58": a58, "59": a59, "60": a60, "61": a61, "63": a63, "64": a64, "65": a65,
		"66": a66, "67": a67, "68": a68, "71": a71, "74": a74, "75": a75, "76": a76, "78": a78,
		"81": a81, "88": a88, "91": a91, "92": a92, "93": a93, "94": a94, "95": a95, "96": a96,
		"98": a98, "99": a99, "A2": aA2, "A3": aA3, "A4": aA4, "A5": aA5, "A6": aA6, "A7": aA7,
		"A8": aA8, "B1": aB1, "B2": aB2, "B3": aB3, "B5": aB5, "B6": aB6, "B7": aB7, "B8": aB8,
		"C0": aC0, "C1": aC1, "C2": aC2, "C3": aC3, "C5": aC5, "C7": aC7, "C8": aC8, "C9": aC9,
		"D0": aD0, "D2": aD2, "D6": aD6, "D7": aD7, "D8": aD8, "E0": aE0, "E3": aE3, "E4": aE4,
	} {
		register(a, name, "DE")
	}
}
