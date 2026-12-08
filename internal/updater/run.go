package updater

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/hector-finance/bankdir/internal/regdata"
)

// Source is an official source of registry data.
type Source struct {
	Name string
	// URL is the page or document of the source, for the documentation.
	URL string
	// Manual sources block automated downloads. They are only updated when named
	// explicitly, from a file downloaded in a browser (Options.Input).
	Manual bool
	Run    func(ctx context.Context, r *Run) error
}

var sources = map[string]*Source{}

func register(s *Source) { sources[s.Name] = s }

// Sources returns the registered sources, sorted by name, in the order they are updated:
// sources that others read (the SCL directory) come first.
func Sources() []*Source {
	var out []*Source
	for _, s := range sources {
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		pi, pj := out[i].Name != "scl", out[j].Name != "scl"
		if pi != pj {
			return !pi
		}
		return out[i].Name < out[j].Name
	})
	return out
}

// Run is the context of one source's update.
type Run struct {
	Client     *Client
	DataDir    string
	BICDirFile string
	Input      string
	Logf       func(format string, args ...any)
	cache      map[string]any
}

func (r *Run) bankPath(country string, manual bool) string {
	name := strings.ToLower(country)
	if manual {
		name += ".manual"
	}
	return filepath.Join(r.DataDir, "banks", name+".json")
}

func readBankFile(path string) (*regdata.BankFile, error) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f regdata.BankFile
	if err := json.Unmarshal(raw, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return &f, nil
}

// Previous returns the banks of the generated file of a country, nil if there is none.
func (r *Run) Previous(country string) []Bank {
	f, err := readBankFile(r.bankPath(country, false))
	if err != nil {
		return nil
	}
	return f.Banks
}

// ManualBanks returns the banks of the hand-maintained file of a country.
func (r *Run) ManualBanks(country string) []Bank {
	f, err := readBankFile(r.bankPath(country, true))
	if err != nil {
		return nil
	}
	return f.Banks
}

// WriteBanks writes the generated bank file of a country.
func (r *Run) WriteBanks(country, source string, banks []Bank) error {
	data, err := regdata.EncodeBankFile(&regdata.BankFile{Country: country, Source: source, Banks: banks})
	if err != nil {
		return err
	}
	return regdata.WriteFile(r.bankPath(country, false), data)
}

// Cached returns the result of f, computed once per update, so that sources can share
// downloads (e.g. the SIX bank master for CH and LI).
func (r *Run) Cached(key string, f func() (any, error)) (any, error) {
	if v, ok := r.cache[key]; ok {
		return v, nil
	}
	v, err := f()
	if err != nil {
		return nil, err
	}
	r.cache[key] = v
	return v, nil
}

// Options configures Update.
type Options struct {
	// Sources to update; all automatic sources if empty.
	Sources []string
	// Force keeps changes that fail the sanity checks.
	Force bool
	// Root is the root directory of the repository, by default ".".
	Root string
	// Input is a downloaded file for a manual source.
	Input string
	// Logf receives progress messages.
	Logf    func(format string, args ...any)
	Timeout time.Duration
	// Check runs the sources on a temporary copy of the data and leaves Root untouched:
	// the results tell whether the data is in sync with the sources (see Result.Changed).
	Check bool
}

// Result is the outcome of the update of one source.
type Result struct {
	Source  string
	Err     error
	Kept    bool
	Reports []Report
}

// Changed reports whether the source changed the data (or would have, with Options.Check
// or before a revert).
func (r Result) Changed() bool {
	for _, rep := range r.Reports {
		if len(rep.Changes)+len(rep.Problems) > 0 {
			return true
		}
	}
	return false
}

// Update runs the sources. A source that fails, or whose changes have problems, doesn't
// stop the others; its files are restored.
func Update(ctx context.Context, opts Options) ([]Result, error) {
	if opts.Root == "" {
		opts.Root = "."
	}
	if opts.Logf == nil {
		opts.Logf = func(string, ...any) {}
	}
	if opts.Timeout == 0 {
		opts.Timeout = 5 * time.Minute
	}
	if opts.Check {
		tmp, err := copyData(opts.Root)
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		opts.Root = tmp
	}
	var selected []*Source
	if len(opts.Sources) == 0 {
		for _, s := range Sources() {
			if !s.Manual {
				selected = append(selected, s)
			}
		}
	} else {
		want := map[string]bool{}
		for _, name := range opts.Sources {
			if sources[name] == nil {
				return nil, fmt.Errorf("unknown source %q", name)
			}
			want[name] = true
		}
		for _, s := range Sources() {
			if want[s.Name] {
				selected = append(selected, s)
			}
		}
	}
	run := &Run{
		Client:     NewClient(opts.Timeout),
		DataDir:    filepath.Join(opts.Root, "data"),
		BICDirFile: filepath.Join(opts.Root, "bicdir", "data", "bics.json"),
		Input:      opts.Input,
		cache:      map[string]any{},
	}
	var results []Result
	for _, s := range selected {
		opts.Logf("---> Updating %s", s.Name)
		run.Logf = func(format string, args ...any) { opts.Logf("     "+format, args...) }
		before, err := snapshot(opts.Root)
		if err != nil {
			return results, err
		}
		res := Result{Source: s.Name}
		res.Err = s.Run(ctx, run)
		after, err := snapshot(opts.Root)
		if err != nil {
			return results, err
		}
		res.Reports = compare(before, after)
		for _, rep := range res.Reports {
			for _, line := range rep.Changes {
				opts.Logf("     %s: %s", rep.Path, line)
			}
			for _, w := range rep.Warnings {
				opts.Logf("     %s: WARNING: %s", rep.Path, w)
			}
			for _, p := range rep.Problems {
				opts.Logf("     %s: PROBLEM: %s", rep.Path, p)
			}
		}
		hasProblems := false
		for _, rep := range res.Reports {
			hasProblems = hasProblems || len(rep.Problems) > 0
		}
		switch {
		case res.Err != nil:
			opts.Logf("---> %s failed: %v", s.Name, res.Err)
		case hasProblems && !opts.Force:
			res.Err = errors.New("the changes have problems and were reverted")
			opts.Logf("---> %s: %v", s.Name, res.Err)
		default:
			res.Kept = true
		}
		if !res.Kept {
			if err := restore(opts.Root, before, after); err != nil {
				return results, err
			}
		}
		results = append(results, res)
	}
	return results, nil
}

type files map[string][]byte

// copyData copies the data directories of root into a new temporary directory.
func copyData(root string) (string, error) {
	data, err := snapshot(root)
	if err != nil {
		return "", err
	}
	tmp, err := os.MkdirTemp("", "bankdir-check-")
	if err != nil {
		return "", err
	}
	for path, b := range data {
		if err := regdata.WriteFile(filepath.Join(tmp, filepath.FromSlash(path)), b); err != nil {
			os.RemoveAll(tmp)
			return "", err
		}
	}
	return tmp, nil
}

// dataDirs are the directories, relative to the root, that the sources write.
var dataDirs = []string{"data", filepath.Join("bicdir", "data")}

func snapshot(root string) (files, error) {
	out := files{}
	for _, dir := range dataDirs {
		if err := snapshotDir(root, filepath.Join(root, dir), out); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func snapshotDir(root, dir string, out files) error {
	return filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".json") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		out[filepath.ToSlash(rel)] = data
		return nil
	})
}

func restore(dir string, before, after files) error {
	for path := range after {
		if _, ok := before[path]; !ok {
			if err := os.Remove(filepath.Join(dir, path)); err != nil {
				return err
			}
		}
	}
	for path, data := range before {
		if !bytes.Equal(after[path], data) {
			if err := regdata.WriteFile(filepath.Join(dir, path), data); err != nil {
				return err
			}
		}
	}
	return nil
}

func compare(before, after files) []Report {
	var paths []string
	for p := range before {
		paths = append(paths, p)
	}
	for p := range after {
		if _, ok := before[p]; !ok {
			paths = append(paths, p)
		}
	}
	sort.Strings(paths)
	var reports []Report
	for _, p := range paths {
		old, new := before[p], after[p]
		if bytes.Equal(old, new) {
			continue
		}
		switch {
		case strings.HasPrefix(p, "data/banks/"):
			var o, n *regdata.BankFile
			if old != nil {
				o = &regdata.BankFile{}
				_ = json.Unmarshal(old, o)
			}
			if new != nil {
				n = &regdata.BankFile{}
				if err := json.Unmarshal(new, n); err != nil {
					reports = append(reports, Report{Path: p, Problems: []string{"invalid JSON: " + err.Error()}})
					continue
				}
			}
			reports = append(reports, CompareBanks(p, o, n))
		case p == "data/scl.json", p == "data/epc.json":
			var o, n map[string][]string
			_ = json.Unmarshal(old, &o)
			if err := json.Unmarshal(new, &n); err != nil {
				reports = append(reports, Report{Path: p, Problems: []string{"invalid JSON: " + fmt.Sprint(err)}})
				continue
			}
			reports = append(reports, CompareSCL(p, o, n))
		case strings.HasPrefix(p, "data/iban"), p == "data/countries.json":
			var o, n map[string]json.RawMessage
			_ = json.Unmarshal(old, &o)
			if err := json.Unmarshal(new, &n); err != nil {
				reports = append(reports, Report{Path: p, Problems: []string{"invalid JSON: " + fmt.Sprint(err)}})
				continue
			}
			reports = append(reports, CompareIBAN(p, o, n))
		case strings.HasPrefix(p, "bicdir/"):
			var o, n []BICDirEntry
			_ = json.Unmarshal(old, &o)
			if err := json.Unmarshal(new, &n); err != nil {
				reports = append(reports, Report{Path: p, Problems: []string{"invalid JSON: " + fmt.Sprint(err)}})
				continue
			}
			reports = append(reports, CompareBICDir(p, o, n))
		default:
			reports = append(reports, Report{Path: p, Changes: []string{"changed"}})
		}
	}
	return reports
}

// Markdown renders the results for a pull request.
func Markdown(results []Result) string {
	return markdown(results, func(r Result) string { return "✅ updated" })
}

// CheckMarkdown renders the results of a check (Options.Check).
func CheckMarkdown(results []Result) string {
	return markdown(results, func(r Result) string {
		if r.Changed() {
			return "⚠️ out of sync"
		}
		return "✅ in sync"
	})
}

func markdown(results []Result, ok func(Result) string) string {
	var b strings.Builder
	b.WriteString("| Source | Result | Changes |\n|---|---|---|\n")
	for _, r := range results {
		status := ok(r)
		if r.Err != nil {
			status = "❌ " + strings.ReplaceAll(r.Err.Error(), "|", "\\|")
		}
		n := 0
		for _, rep := range r.Reports {
			n += len(rep.Changes)
		}
		fmt.Fprintf(&b, "| `%s` | %s | %d |\n", r.Source, status, n)
	}
	for _, r := range results {
		for _, rep := range r.Reports {
			if len(rep.Changes)+len(rep.Problems)+len(rep.Warnings) == 0 {
				continue
			}
			fmt.Fprintf(&b, "\n### `%s` (%s)\n\n", rep.Path, r.Source)
			for _, p := range rep.Problems {
				fmt.Fprintf(&b, "> [!CAUTION]\n> %s\n\n", p)
			}
			for _, w := range rep.Warnings {
				fmt.Fprintf(&b, "> [!WARNING]\n> %s\n\n", w)
			}
			for _, c := range rep.Changes {
				fmt.Fprintf(&b, "- %s\n", c)
			}
		}
	}
	return b.String()
}

// readInput reads a manual source file, or the standard input if path is "-".
func readInput(path string) ([]byte, error) {
	if path == "-" {
		return io.ReadAll(os.Stdin)
	}
	return os.ReadFile(path)
}
