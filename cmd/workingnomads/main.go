// Command workingnomads is a debug CLI for Working Nomads's public
// exposed_jobs feed.
//
//	go run ./cmd/workingnomads search --keyword golang --category Development
//	go run ./cmd/workingnomads detail --id 1734670
//
// There is no server-side search or per-job endpoint: search always
// fetches and filters the full dump client-side, and detail resolves the
// id against a fresh full-dump fetch (see internal/provider/workingnomads's
// package doc for why).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/workingnomads"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("workingnomads", "workingnomads [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://www.workingnomads.com", "Working Nomads base URL")

	cli.Sub(root, "search",
		"workingnomads search [--keyword TEXT] [--category TEXT] [--company TEXT] [--location TEXT] [--limit N] [--format text|json]",
		"fetch the full jobs dump and filter client-side",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring over title, tags, and description")
			category := fs.StringLong("category", "", "case-insensitive substring of category (e.g. Development, Design); no fixed enum")
			company := fs.StringLong("company", "", "case-insensitive company name substring")
			location := fs.StringLong("location", "", "case-insensitive substring over the free-text location field")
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
				matched, err := workingnomads.NewClient(*baseURL, nil).Search(ctx, workingnomads.FilterOptions{
					Keyword:  *keyword,
					Category: *category,
					Company:  *company,
					Location: *location,
				})
				if err != nil {
					return err
				}
				shown := matched[:min(*limit, len(matched))]
				jobs := make([]jobSummaryJSON, len(shown))
				for i, j := range shown {
					var postedAt string
					if !j.PostedAt.IsZero() {
						postedAt = j.PostedAt.Format(time.RFC3339)
					}
					jobs[i] = jobSummaryJSON{
						ID:       j.ID,
						Title:    j.Title,
						Company:  j.Company,
						Category: j.Category,
						Location: j.Location,
						PostedAt: postedAt,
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
					fmt.Printf("%d. %s\nCompany: %s\nCategory: %s\n", i+1, s.Title, s.Company, s.Category)
					for _, kv := range [][2]string{{"Location", s.Location}, {"Posted", s.PostedAt}} {
						if kv[1] != "" {
							fmt.Printf("%s: %s\n", kv[0], kv[1])
						}
					}
					fmt.Printf("ID: %s\n\n", s.ID)
				}
				return nil
			}
		})

	// JSON mode encodes the Job as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail", "workingnomads detail --id JOB-ID [--format text|json]",
		"print one job in full (resolved from a fresh full-dump fetch)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job ID (numeric, from a search result)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				j, err := workingnomads.NewClient(*baseURL, nil).Detail(ctx, *jobID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(*j)
				}
				fmt.Printf("%s\nCompany: %s\nCategory: %s\n", j.Title, j.Company, j.Category)
				if j.Location != "" {
					fmt.Printf("Location: %s\n", j.Location)
				}
				if len(j.Tags) > 0 {
					fmt.Printf("Tags: %v\n", j.Tags)
				}
				if !j.PostedAt.IsZero() {
					fmt.Printf("Posted: %s\n", j.PostedAt.Format(time.RFC3339))
				}
				fmt.Printf("URL: %s\n\nDescription:\n%s\n", j.URL, cli.HTMLToText(j.Description))
				return nil
			}
		})

	os.Exit(cli.Run(root, "search or detail"))
}

type jobSummaryJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Company  string `json:"company"`
	Category string `json:"category"`
	Location string `json:"location,omitempty"`
	PostedAt string `json:"postedAt,omitempty"`
	URL      string `json:"url"`
}
