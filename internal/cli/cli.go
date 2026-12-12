// Package cli holds the scaffolding shared by the provider debug CLIs under
// cmd/: the common --timeout and --format flags, subcommand wiring, exit codes,
// and the text/JSON output helpers.
package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/jaytaylor/html2text"
	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"
)

// NewRoot builds a provider CLI's root command and the flags every provider
// shares: --timeout (request timeout, default 60s) and --format ("text" or
// "json"). It also returns the root flag set, so a CLI can add flags of its
// own that every subcommand inherits.
func NewRoot(name, usage string) (*ff.Command, *ff.FlagSet, *time.Duration, *string) {
	fs := ff.NewFlagSet(name)
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	format := fs.StringEnumLong("format", "output format", "text", "json")
	return &ff.Command{
		Name:  name,
		Usage: usage,
		Flags: fs,
	}, fs, timeout, format
}

// Sub registers a subcommand under root. setup declares the subcommand's flags
// on a flag set that inherits the root's, and returns the function Run calls
// when the subcommand is selected.
func Sub(root *ff.Command, name, usage, help string, setup func(*ff.FlagSet) func(context.Context, []string) error) {
	fs := ff.NewFlagSet(name).SetParent(root.Flags.(*ff.FlagSet))
	exec := setup(fs)
	root.Subcommands = append(root.Subcommands, &ff.Command{
		Name:      name,
		Usage:     usage,
		ShortHelp: help,
		Flags:     fs,
		Exec:      exec,
	})
}

// Run runs the selected subcommand of root against os.Args and returns the
// process exit code. See RunArgs.
func Run(root *ff.Command, reqSubcmds string) int {
	return RunArgs(root, os.Args[1:], os.Stderr, reqSubcmds)
}

// RunArgs parses args and runs the selected subcommand, writing help and
// errors to stderr. It returns 0 on success or when help was requested, and 1
// on a parse error, a missing subcommand (reqSubcmds names the choices in that
// message), or a subcommand error.
func RunArgs(root *ff.Command, args []string, stderr io.Writer, reqSubcmds string) int {
	if err := root.Parse(args); err != nil {
		fmt.Fprintln(stderr, ffhelp.Command(root.GetSelected()))
		if errors.Is(err, ff.ErrHelp) {
			return 0
		}
		fmt.Fprintln(stderr, "err:", err)
		return 1
	}
	if root.GetSelected() == root {
		fmt.Fprintln(stderr, ffhelp.Command(root))
		fmt.Fprintf(stderr, "err: a subcommand (%s) is required\n", reqSubcmds)
		return 1
	}
	if err := root.Run(context.Background()); err != nil {
		fmt.Fprintln(stderr, "err:", err)
		return 1
	}
	return 0
}

// NoArgs rejects positional arguments for subcommands that take flags only.
func NoArgs(cmd string, args []string) error {
	if len(args) > 0 {
		return fmt.Errorf("%s takes no positional arguments, got %v", cmd, args)
	}
	return nil
}

// PrintJSON writes v to stdout as indented JSON.
func PrintJSON(v any) error {
	return WriteJSON(os.Stdout, v)
}

// WriteJSON writes v to w as JSON indented by two spaces, with a trailing
// newline.
func WriteJSON(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(v)
}

// PrintCompanies prints a curated company roster: the whole slice as JSON when
// format is "json", otherwise one line per company from line. Rosters are
// embedded in the binary, so listing them makes no network call.
func PrintCompanies[T any](format string, cs []T, line func(T) string) error {
	if format == "json" {
		return PrintJSON(cs)
	}
	for _, c := range cs {
		fmt.Println(line(c))
	}
	return nil
}

// HTMLToText converts an HTML fragment to plain text. A blank input yields "",
// and a conversion failure falls back to the trimmed raw input rather than
// dropping the content.
func HTMLToText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	out, err := html2text.FromString(s, html2text.Options{PrettyTables: true})
	if err != nil {
		return s
	}
	return strings.TrimSpace(out)
}

// ContainsFold reports whether s contains sub, ignoring case. An empty sub
// matches everything, which is how an unset keyword flag means "no filter".
func ContainsFold(s, sub string) bool {
	return sub == "" || strings.Contains(strings.ToLower(s), strings.ToLower(sub))
}

// PrintKVs prints one "key: value" line to stdout for each pair whose value
// is non-empty. pairs alternates keys and values.
func PrintKVs(pairs ...string) {
	PrintIndentedKVs("", pairs...)
}

// PrintIndentedKVs is [PrintKVs] with prefix written before each line.
func PrintIndentedKVs(prefix string, pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s%s: %s\n", prefix, pairs[i], pairs[i+1])
		}
	}
}
