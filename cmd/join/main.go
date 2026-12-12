package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	join "github.com/amikai/openings-mcp/internal/provider/join"
)

// jobSummaryJSON is the --format json shape for one search result: the
// compact fields a listing needs, no description (join.com's search
// endpoint never populates one — see API.md).
type jobSummaryJSON struct {
	IdParam  string `json:"idParam"`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	Category string `json:"category,omitempty"`
	PostedAt string `json:"postedAt,omitempty"`
}

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("join", "join --company COMPANY [FLAGS] <companies|search|get> [FLAGS]")
	company := rootFS.StringLong("company", "", "confirmed join.com company slug, e.g. routinelabs (see 'join companies' for the full list)")

	cli.Sub(root, "companies",
		"join companies [--format text|json]",
		"list confirmed join.com companies (company name and slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, join.Companies, func(c join.RosterCompany) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug) })
			}
		})

	// The search subcommand fetches the company's whole job dump (join.com has no
	// server-side keyword search; Client.Jobs already loops every page) then
	// filters client-side and prints summaries.
	cli.Sub(root, "search",
		"join --company COMPANY search [--keyword TEXT] [--location TEXT] [--format text|json]",
		"list a company's jobs as summaries (client-side filters; upstream has no server-side search)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring filter on job titles (empty lists every job)")
			location := fs.StringLong("location", "", "case-insensitive substring filter on city names")
			return func(ctx context.Context, args []string) error {
				return withCompany(ctx, "search", args, *company, *timeout, func(ctx context.Context, c join.RosterCompany, client *join.Client) error {
					jobs, err := client.Jobs(ctx, c.CompanyID)
					if err != nil {
						return err
					}
					matched := make([]jobSummaryJSON, 0, len(jobs))
					for _, j := range jobs {
						s := jobSummaryJSON{
							IdParam:  j.IdParam,
							Title:    j.Title,
							Location: j.City,
							Category: j.Category,
						}
						if !j.CreatedAt.IsZero() {
							s.PostedAt = j.CreatedAt.Format("2006-01-02")
						}
						// Apply the client-side search filters: case-insensitive
						// substring on title (keyword) and city (location), ANDed. join.com's
						// public API has no server-side keyword search, so this is the whole
						// search — see API.md's "Why dump-style, not server-side search".
						if cli.ContainsFold(s.Title, *keyword) && cli.ContainsFold(s.Location, *location) {
							matched = append(matched, s)
						}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{"total": len(jobs), "jobs": matched})
					}
					fmt.Printf("JOIN Jobs Report (company: %s)\nFound %d jobs; showing %d\n\n", c.Slug, len(jobs), len(matched))
					for i, s := range matched {
						fmt.Printf("%d. %s\n", i+1, s.Title)
						printKVs("Location", s.Location, "Category", s.Category, "Posted", s.PostedAt, "ID", s.IdParam)
						fmt.Println()
					}
					return nil
				})
			}
		})

	// The get subcommand fetches one job's full posting by scraping its SSR detail page —
	// join.com's public GraphQL API never populates a description (see
	// API.md), so there is no API-based detail call to make instead.
	//
	// JSON mode encodes the parsed JobDetail as-is — detail is for seeing the whole record.
	cli.Sub(root, "get",
		"join --company COMPANY get --id ID-PARAM [--format text|json]",
		"print one job in full (scraped from the SSR detail page)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			idParam := fs.StringLong("id", "", "job idParam from a search result (not the numeric id)")
			return func(ctx context.Context, args []string) error {
				if *idParam == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				return withCompany(ctx, "get", args, *company, *timeout, func(ctx context.Context, c join.RosterCompany, client *join.Client) error {
					d, err := client.JobDetail(ctx, c.Slug, *idParam)
					if errors.Is(err, join.ErrNotFound) {
						return fmt.Errorf("job %q not found for company %q", *idParam, c.Slug)
					}
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(d)
					}
					var posted string
					if !d.CreatedAt.IsZero() {
						posted = d.CreatedAt.Format("2006-01-02")
					}
					fmt.Println(d.Title)
					printKVs("Company", c.Name, "Location", d.City, "Posted", posted, "URL", c.CareersURL()+"/"+d.IdParam)
					if d.Description != "" {
						fmt.Printf("\nDescription:\n%s\n", d.Description)
					}
					return nil
				})
			}
		})

	return cli.Run(root, "companies, search, or get")
}

func withCompany(ctx context.Context, cmd string, args []string, company string, timeout time.Duration,
	fn func(context.Context, join.RosterCompany, *join.Client) error) error {
	if err := cli.NoArgs(cmd, args); err != nil {
		return err
	}
	if company == "" {
		return errors.New("--company is required")
	}
	// --company must be --company to be a curated company and returns
	// the roster's canonical slug — same policy as cmd/greenhouse's --board.
	c, ok := join.CompaniesBySlug[strings.ToLower(company)]
	if !ok {
		return fmt.Errorf("company %q not found; run 'join companies' to see supported companies", company)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return fn(ctx, c, join.NewClient("https://join.com", nil))
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
