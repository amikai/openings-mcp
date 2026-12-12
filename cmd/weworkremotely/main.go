// Command weworkremotely is a debug CLI for We Work Remotely's public RSS feeds.
//
//	go run ./cmd/weworkremotely search --keyword golang --category "Full-Stack Programming"
//	go run ./cmd/weworkremotely detail --id lawnstarter-data-governance-platform-manager
//	go run ./cmd/weworkremotely categories
//
// A recognized --category fetches only that one feed; otherwise search
// fetches and merges all 10 category feeds. detail resolves the id against
// a fresh full-dump fetch — there is no per-job endpoint in use (see
// internal/provider/weworkremotely's package doc for why).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/weworkremotely"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("weworkremotely", "weworkremotely [FLAGS] <search|detail|categories> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://weworkremotely.com", "We Work Remotely base URL")

	cli.Sub(root, "search",
		"weworkremotely search [--keyword TEXT] [--category NAME] [--company TEXT] [--type TYPE] [--region TEXT] [--limit N] [--format text|json]",
		"fetch one or all category feeds and filter client-side",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring over title, skills, and description")
			category := fs.StringLong("category", "", `category display name, e.g. "Full-Stack Programming" (see 'weworkremotely categories'); a recognized value fetches only that feed`)
			company := fs.StringLong("company", "", "case-insensitive company name substring")
			jobType := fs.StringLong("type", "", "exact job type, e.g. Full-Time or Contract")
			region := fs.StringLong("region", "", "case-insensitive substring over region, country, and state")
			limit := fs.IntLong("limit", 20, "max results to print (filtering is client-side)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				if *limit < 1 {
					return fmt.Errorf("--limit must be >= 1, got %d", *limit)
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				matched, err := weworkremotely.NewClient(*baseURL, nil).Search(ctx, weworkremotely.FilterOptions{
					Keyword:  *keyword,
					Category: *category,
					Company:  *company,
					Type:     *jobType,
					Region:   *region,
				})
				if len(matched) == 0 && err != nil {
					return err
				}
				if err != nil {
					fmt.Fprintf(os.Stderr, "warning: some category feeds failed, results may be incomplete: %v\n", err)
				}
				shown := matched[:min(*limit, len(matched))]
				jobs := make([]jobSummaryJSON, len(shown))
				for i, j := range shown {
					jobs[i] = jobSummaryJSON{
						ID:       j.ID,
						Title:    j.Title,
						Company:  j.Company,
						Category: j.Category,
						Type:     j.Type,
						Region:   j.Region,
						PostedAt: j.PostedAt.Format(time.RFC3339),
						URL:      j.URL,
					}
				}
				if *format == "json" {
					return cli.PrintJSON(struct {
						Total int              `json:"total"`
						Jobs  []jobSummaryJSON `json:"jobs"`
					}{len(matched), jobs})
				}
				fmt.Printf("Matched %d jobs; showing %d\n\n", len(matched), len(jobs))
				for i, s := range jobs {
					fmt.Printf("%d. %s\nCompany: %s\nCategory: %s (%s)\n", i+1, s.Title, s.Company, s.Category, s.Type)
					printOpt("Region", s.Region, "Posted", s.PostedAt)
					fmt.Printf("ID: %s\n\n", s.ID)
				}
				return nil
			}
		})

	// JSON mode encodes the Job as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail", "weworkremotely detail --id JOB-ID [--format text|json]",
		"print one job in full (resolved from a fresh full-dump fetch)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job ID (URL slug) from a search result")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				j, err := weworkremotely.NewClient(*baseURL, nil).Detail(ctx, *jobID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(*j)
				}
				fmt.Printf("%s\nCompany: %s\nCategory: %s (%s)\n", j.Title, j.Company, j.Category, j.Type)
				printOpt("Region", j.Region, "Country", j.Country, "State", j.State, "Skills", j.Skills)
				fmt.Printf("Posted: %s\n", j.PostedAt.Format(time.RFC3339))
				if !j.ExpiresAt.IsZero() {
					fmt.Printf("Expires: %s\n", j.ExpiresAt.Format(time.RFC3339))
				}
				fmt.Printf("URL: %s\n\nDescription:\n%s\n", j.URL, cli.HTMLToText(j.Description))
				return nil
			}
		})

	cli.Sub(root, "categories", "weworkremotely categories",
		"list the fixed set of category feeds (name and slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("categories", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, weworkremotely.Categories, func(c weworkremotely.Category) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Slug)
				})
			}
		})

	os.Exit(cli.Run(root, "search, detail, or categories"))
}

type jobSummaryJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Company  string `json:"company"`
	Category string `json:"category"`
	Type     string `json:"type,omitempty"`
	Region   string `json:"region,omitempty"`
	PostedAt string `json:"postedAt,omitempty"`
	URL      string `json:"url"`
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
