// Command schwifty-update updates the registries in data/ (and bicdir/data/) from their
// official sources.
//
// Usage, from the root of the repository:
//
//	go run ./cmd/schwifty-update                 # all automatic sources
//	go run ./cmd/schwifty-update de fr scl       # some
//	go run ./cmd/schwifty-update -list           # the sources and their URLs
//	go run ./cmd/schwifty-update -input f.txt iban   # a manual source from a downloaded file
//
// A source that fails, or whose changes fail the sanity checks (e.g. a source that
// suddenly lists far fewer banks), is reverted and doesn't stop the others. -force keeps
// such changes. The exit status is 1 if a source failed.
package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/example/schwifty-go/internal/updater"
)

func main() {
	root := flag.String("root", ".", "root directory of the repository")
	force := flag.Bool("force", false, "keep changes that fail the sanity checks")
	input := flag.String("input", "", "downloaded file for a manual source (lt, iban)")
	list := flag.Bool("list", false, "list the sources and exit")
	markdown := flag.String("markdown", "", "write a Markdown summary of the changes to this file")
	timeout := flag.Duration("timeout", 5*time.Minute, "timeout per request")
	flag.Usage = func() {
		fmt.Fprintf(os.Stderr, "Usage: schwifty-update [flags] [source ...]\n\nFlags:\n")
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
		Logf:    func(format string, args ...any) { fmt.Printf(format+"\n", args...) },
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "schwifty-update:", err)
		os.Exit(2)
	}
	if *markdown != "" {
		if err := os.WriteFile(*markdown, []byte(updater.Markdown(results)), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "schwifty-update:", err)
			os.Exit(2)
		}
	}
	var failed []string
	for _, r := range results {
		if r.Err != nil {
			failed = append(failed, r.Source)
		}
	}
	if len(failed) > 0 {
		fmt.Printf("---> Failed: %s\n", strings.Join(failed, ", "))
		os.Exit(1)
	}
}
