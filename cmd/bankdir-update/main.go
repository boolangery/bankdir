// Command bankdir-update updates the registries in data/ (and bicdir/data/) from their
// official sources.
//
// Usage, from the root of the repository:
//
//	go run ./cmd/bankdir-update                 # all automatic sources
//	go run ./cmd/bankdir-update de fr scl       # some
//	go run ./cmd/bankdir-update -list           # the sources and their URLs
//	go run ./cmd/bankdir-update -input f.txt iban   # a manual source from a downloaded file
//	go run ./cmd/bankdir-update -check          # is the data in sync with the sources?
//
// A source that fails, or whose changes fail the sanity checks (e.g. a source that
// suddenly lists far fewer banks), is reverted and doesn't stop the others. -force keeps
// such changes. The exit status is 1 if a source failed.
//
// -check runs the sources on a temporary copy of the data and changes nothing. Its exit
// status is 0 if the data is in sync with the sources, 3 if a source has changes, and 1 if
// a source failed.
//
// In both modes, the exit status is 2 if the update could not run at all, e.g. because of
// an invalid flag or because the summary could not be written.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/hector-finance/bankdir/internal/updater"
)

func main() {
	root := flag.String("root", ".", "root directory of the repository")
	force := flag.Bool("force", false, "keep changes that fail the sanity checks")
	input := flag.String("input", "", "downloaded file for a manual source (lt, iban)")
	list := flag.Bool("list", false, "list the sources and exit")
	markdown := flag.String("markdown", "", "write a Markdown summary of the changes to this file")
	check := flag.Bool("check", false, "only check whether the data is in sync with the sources; change nothing")
	timeout := flag.Duration("timeout", 5*time.Minute, "timeout per request")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: bankdir-update [flags] [source ...]\n\nFlags:\n")
		flag.PrintDefaults()
	}
	flag.Parse()

	if *list {
		for _, s := range updater.Sources() {
			mode := "automatic"
			if s.Manual {
				mode = "manual (-input)"
			}
			fmt.Printf("%-10s %-16s %s\n", s.Name, mode, s.URL)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	results, err := updater.Update(ctx, updater.Options{
		Sources: flag.Args(),
		Force:   *force,
		Root:    *root,
		Input:   *input,
		Timeout: *timeout,
		Check:   *check,
		Logf:    func(format string, args ...any) { fmt.Printf(format+"\n", args...) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "bankdir-update:", err)
		os.Exit(2)
	}
	if *markdown != "" {
		md := updater.Markdown(results)
		if *check {
			md = updater.CheckMarkdown(results)
		}
		if err := os.WriteFile(*markdown, []byte(md), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "bankdir-update:", err)
			os.Exit(2)
		}
	}
	var failed, changed []string
	for _, r := range results {
		if r.Err != nil {
			failed = append(failed, r.Source)
		}
		if r.Changed() {
			changed = append(changed, r.Source)
		}
	}
	if *check {
		if len(changed) > 0 {
			fmt.Printf("---> Out of sync: %s\n", strings.Join(changed, ", "))
		} else if len(failed) == 0 {
			fmt.Println("---> In sync")
		}
	}
	if len(failed) > 0 {
		fmt.Printf("---> Failed: %s\n", strings.Join(failed, ", "))
		os.Exit(1)
	}
	if *check && len(changed) > 0 {
		os.Exit(3)
	}
}
