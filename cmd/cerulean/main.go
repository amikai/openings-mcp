// Command cerulean searches the public Cerulean API and prints listing details.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/provider/cerulean"
)

func main() {
	if err := run(os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(args []string, out, errOut io.Writer) error {
	flags := ff.NewFlagSet("cerulean")
	baseURL := flags.StringLong("base-url", "https://ceruleanjobs.com", "Cerulean API base URL")
	timeout := flags.DurationLong("timeout", 30*time.Second, "request timeout")
	site := flags.StringLong("site", "", "edition for the listing text, such as fr-fr")
	root := &ff.Command{
		Name:  "cerulean",
		Usage: "cerulean [FLAGS] <search|detail> [FLAGS]",
		Flags: flags,
	}

	searchFlags := ff.NewFlagSet("search").SetParent(flags)
	query := searchFlags.StringLong("query", "", "keywords in the listing")
	location := searchFlags.StringLong("location", "", "place name, such as Paris")
	country := searchFlags.StringLong("country", "", "country name or code, such as FR")
	brand := searchFlags.StringLong("brand", "", "brand name or slug")
	employment := searchFlags.StringLong("employment-type", "", "employment type, such as full-time")
	seniority := searchFlags.StringLong("seniority-level", "", "seniority level, such as manager")
	industry := searchFlags.StringLong("industry", "", "industry slug, such as watches-horology")
	department := searchFlags.StringLong("department", "", "department slug, such as creative-design")
	similar := searchFlags.StringLong("similar", "", "slug of a listing to find similar roles to")
	slugFilter := searchFlags.StringLong("slug", "", "restrict search to this exact listing slug")
	limit := searchFlags.IntLong("limit", 12, "number of results, 1 to 48")
	offset := searchFlags.IntLong("offset", 0, "number of results to skip, 0 to 10000")

	detailFlags := ff.NewFlagSet("detail").SetParent(flags)
	slug := detailFlags.StringLong("slug", "", "listing slug from a Cerulean search result")
	var client *cerulean.Client
	search := &ff.Command{
		Name:      "search",
		Usage:     "cerulean search [FLAGS]",
		ShortHelp: "search Cerulean and print the results as JSON",
		Flags:     searchFlags,
		Exec: func(ctx context.Context, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("search takes no positional arguments, got %v", args)
			}
			if *limit < 1 || *limit > 48 || *offset < 0 || *offset > 10000 {
				return errors.New("--limit must be between 1 and 48 and --offset between 0 and 10000")
			}
			params := cerulean.SearchJobsParams{
				Query:          cerulean.OptionalString(*query),
				Location:       cerulean.OptionalString(*location),
				Country:        cerulean.OptionalString(*country),
				Brand:          cerulean.OptionalString(*brand),
				EmploymentType: cerulean.OptionalString(*employment),
				SeniorityLevel: cerulean.OptionalString(*seniority),
				Industry:       cerulean.OptionalString(*industry),
				Department:     cerulean.OptionalString(*department),
				Site:           cerulean.OptionalString(*site),
				Similar:        cerulean.OptionalString(*similar),
				Slug:           cerulean.OptionalString(*slugFilter),
				Limit:          cerulean.NewOptInt32(int32(*limit)),
				Offset:         cerulean.NewOptInt32(int32(*offset)),
			}
			result, err := client.SearchJobs(ctx, params)
			if err != nil {
				return err
			}
			return printResult(out, errOut, result)
		},
	}
	detail := &ff.Command{
		Name:      "detail",
		Usage:     "cerulean detail --slug SLUG [--site EDITION]",
		ShortHelp: "print a Cerulean listing as JSON",
		Flags:     detailFlags,
		Exec: func(ctx context.Context, args []string) error {
			if len(args) > 0 {
				return fmt.Errorf("detail takes no positional arguments, got %v", args)
			}
			if strings.TrimSpace(*slug) == "" {
				return errors.New("detail requires --slug from a Cerulean search result")
			}
			result, err := client.GetJob(ctx, cerulean.GetJobParams{Slug: *slug, Site: cerulean.OptionalString(*site)})
			if err != nil {
				return err
			}
			return printResult(out, errOut, result)
		},
	}
	root.Subcommands = []*ff.Command{search, detail}
	if err := root.Parse(args); err != nil {
		fmt.Fprintln(errOut, ffhelp.Command(root.GetSelected()))
		if errors.Is(err, ff.ErrHelp) {
			return nil
		}
		return err
	}
	if root.GetSelected() == root {
		fmt.Fprintln(errOut, ffhelp.Command(root))
		return errors.New("specify search or detail")
	}
	if *timeout <= 0 {
		return errors.New("--timeout must be positive")
	}
	var err error
	httpClient := &http.Client{Timeout: *timeout}
	client, err = cerulean.NewClient(*baseURL, cerulean.WithClient(cerulean.IdentifiedClient{Client: httpClient}))
	if err != nil {
		return err
	}
	return cerulean.APIError(root.Run(context.Background()))
}

// Keep stdout usable as the API response for pipes and scripts.
func printResult(out, errOut io.Writer, result json.Marshaler) error {
	if _, err := fmt.Fprintln(errOut, "Source: Cerulean"); err != nil {
		return err
	}
	encoder := json.NewEncoder(out)
	encoder.SetIndent("", "  ")
	return encoder.Encode(result)
}
