// Command avature is a debug CLI for the Avature career-portal client:
// live keyword search, posting detail, and the curated portal roster.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/avature"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("avature", "avature --company COMPANY [FLAGS] <companies|search|detail> [FLAGS]")
	company := rootFlags.StringLong("company", "", `curated company name or portal slug (e.g. "Bloomberg" or "koch.avature.net/careers"); an uncurated <host>/<portal> works too`)

	withPortal := func(cmd string, fn func(context.Context, string) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			baseURL, err := resolvePortal(*company)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, baseURL)
		}
	}

	cli.Sub(root, "companies",
		"avature companies [--format text|json]",
		"list curated Avature portals (company name and portal slug)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, avature.Companies, func(c avature.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug()) })
			}
		})

	cli.Sub(root, "search",
		"avature --company COMPANY search [--keyword TEXT] [--offset N] [--format text|json]",
		"fetch one listing page (server-side keyword search)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "full-text query over titles and descriptions (not a location filter)")
			offset := fs.IntLong("offset", 0, "zero-based result offset; page size is portal-configured")
			return withPortal("search", func(ctx context.Context, baseURL string) error {
				if *offset < 0 {
					return fmt.Errorf("--offset must be >= 0, got %d", *offset)
				}
				res, err := avature.NewClient(baseURL, nil).Search(ctx, &avature.SearchRequest{Search: *keyword, Offset: *offset})
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(res)
				}
				fmt.Printf("Avature Jobs Report (portal: %s)\n", strings.TrimPrefix(baseURL, "https://"))
				switch {
				case res.Total >= 0:
					fmt.Printf("Found %d jobs; showing %d from offset %d\n\n", res.Total, len(res.Jobs), *offset)
				case res.HasNext:
					fmt.Printf("Showing %d jobs from offset %d (total hidden by portal; more pages exist)\n\n", len(res.Jobs), *offset)
				default:
					fmt.Printf("Showing %d jobs from offset %d (total hidden by portal; last page)\n\n", len(res.Jobs), *offset)
				}
				for i, j := range res.Jobs {
					fmt.Printf("%d. %s\n", i+1, j.Title)
					if j.Location != "" {
						fmt.Printf("Location: %s\n", j.Location)
					}
					fmt.Printf("ID: %s\nURL: %s\n\n", j.ID, j.URL)
				}
				return nil
			})
		})

	cli.Sub(root, "detail",
		"avature --company COMPANY detail --id JOB-ID [--format text|json]",
		"print one posting in full (metadata fields and description)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "numeric job id from a search result")
			return withPortal("detail", func(ctx context.Context, baseURL string) error {
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				d, err := avature.NewClient(baseURL, nil).JobDetail(ctx, *jobID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Println(d.Title)
				for _, f := range d.Fields {
					fmt.Printf("%s: %s\n", f.Label, f.Value)
				}
				fmt.Printf("URL: %s\n", d.URL)
				if d.DescriptionHTML != "" {
					fmt.Printf("\n%s\n", cli.HTMLToText(d.DescriptionHTML))
				}
				return nil
			})
		})

	return cli.Run(root, "companies, search, or detail")
}

// resolvePortal accepts a curated company name or portal slug, or an
// uncurated "<host>/<portal>" (with or without the https:// prefix) so
// roster candidates can be probed before curation.
func resolvePortal(company string) (string, error) {
	company = strings.TrimSpace(company)
	if company == "" {
		return "", errors.New("--company is required")
	}
	for _, c := range avature.Companies {
		if strings.EqualFold(c.Name, company) || strings.EqualFold(c.Slug(), company) {
			return c.URL, nil
		}
	}
	slug := strings.TrimPrefix(company, "https://")
	if host, portal, ok := strings.Cut(slug, "/"); ok && strings.Contains(host, ".") && portal != "" {
		return "https://" + slug, nil
	}
	return "", fmt.Errorf("company %q not found; run 'avature companies', or pass a portal slug like koch.avature.net/careers", company)
}
