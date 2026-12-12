// Command nodesk is a debug CLI for NoDesk's public Algolia search index
// and job detail pages.
//
//	go run ./cmd/nodesk search --query golang
//	go run ./cmd/nodesk search --filter remote-jobs/engineering --region "Remote - Europe"
//	go run ./cmd/nodesk detail --id sticker-mule-software-engineer
//	go run ./cmd/nodesk facets
//
// Search is server-side (full-text query, zero-based --page, facet
// filters); detail fetches the job page and parses its JobPosting
// JSON-LD block. facets lists every live --filter path and --region
// label with its job count.
package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/nodesk"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("nodesk", "nodesk [FLAGS] <search|detail|facets> [FLAGS]")
	algoliaBaseURL := rootFS.StringLong("algolia-base-url", nodesk.DefaultAlgoliaBaseURL, "Algolia DSN base URL")
	siteBaseURL := rootFS.StringLong("site-base-url", nodesk.DefaultSiteBaseURL, "NoDesk site base URL")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *nodesk.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, nodesk.NewClient(*algoliaBaseURL, *siteBaseURL, nil))
	}

	cli.Sub(root, "search",
		"nodesk search [--query TEXT] [--page N] [--hits-per-page N] [--filter PATH] [--region LABEL] [--format text|json]",
		"server-side search over the jobPosts index",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			query := fs.StringLong("query", "", "full-text search; empty lists the whole board")
			page := fs.IntLong("page", 0, "zero-based result page")
			hitsPerPage := fs.IntLong("hits-per-page", 20, "results per page (the index clamps values above 100)")
			filter := fs.StringLong("filter", "", `category path from 'nodesk facets', e.g. "remote-jobs/engineering"`)
			region := fs.StringLong("region", "", `region label from 'nodesk facets', e.g. "Remote - Europe"`)
			return func(ctx context.Context, args []string) error {
				if *page < 0 {
					return fmt.Errorf("--page must be >= 0, got %d", *page)
				}
				if *hitsPerPage < 1 {
					return fmt.Errorf("--hits-per-page must be >= 1, got %d", *hitsPerPage)
				}
				return withClient(ctx, "search", args, func(ctx context.Context, c *nodesk.Client) error {
					res, err := c.Search(ctx, nodesk.SearchOptions{
						Query:       *query,
						Page:        *page,
						HitsPerPage: *hitsPerPage,
						Filter:      *filter,
						Region:      *region,
					})
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(res)
					}
					fmt.Printf("Matched %d jobs across %d pages; showing page %d (%d jobs)\n\n", res.NbHits, res.NbPages, res.Page, len(res.Jobs))
					for i, j := range res.Jobs {
						var pub string
						if !j.PublishedAt.IsZero() {
							pub = fmt.Sprintf("%s (%s)", j.PublishedAt.Format("2006-01-02"), j.DateLabel)
						}
						fmt.Printf("%d. %s\n", i+1, j.Title)
						printKVs("Company", j.Company, "Role", j.Role, "Types", strings.Join(j.Types, ", "),
							"Regions", strings.Join(j.Regions, ", "), "Keywords", strings.Join(j.Keywords, ", "),
							"Salary", j.BaseSalary, "Published", pub, "ID", j.ID)
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail",
		"nodesk detail --id JOB-ID [--format text|json]",
		"fetch one job page and print its JSON-LD detail",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job ID (permalink slug) from a search result")
			return func(ctx context.Context, args []string) error {
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				return withClient(ctx, "detail", args, func(ctx context.Context, c *nodesk.Client) error {
					d, err := c.Detail(ctx, *jobID)
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(d)
					}
					fmt.Printf("%s\nCompany: %s\n", d.Title, d.Company)
					for _, l := range d.CompanyLinks {
						fmt.Printf("Company link: %s\n", l)
					}
					var locs, salary, valid string
					if len(d.Locations) > 0 {
						locs = strings.Join(d.Locations, ", ") + " (JSON-LD; see search Regions for the reliable signal)"
					}
					if d.Salary != nil {
						salary = fmt.Sprintf("%s %.0f – %.0f per %s", d.Salary.Currency, d.Salary.Min, d.Salary.Max, d.Salary.Unit)
					}
					if !d.ValidThrough.IsZero() {
						valid = d.ValidThrough.Format("2006-01-02")
					}
					printKVs("Types", strings.Join(d.Types, ", "), "Locations", locs, "Salary", salary,
						"Posted", d.DatePosted.Format("2006-01-02"), "Valid through", valid, "URL", d.URL, "Apply", d.ApplyURL)
					fmt.Printf("\nDescription:\n%s\n", cli.HTMLToText(d.DescriptionHTML))
					return nil
				})
			}
		})

	cli.Sub(root, "facets",
		"nodesk facets [--format text|json]",
		"list every live --filter path and --region label with its job count",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "facets", args, func(ctx context.Context, c *nodesk.Client) error {
					facets, err := c.Facets(ctx)
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(facets)
					}
					fmt.Println("Filters (searchFilter):")
					printCounts(facets.SearchFilters)
					fmt.Println("\nRegions (applicantLocationRegions):")
					printCounts(facets.Regions)
					return nil
				})
			}
		})

	return cli.Run(root, "search, detail, or facets")
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}

// printCounts lists a facet's values by descending job count, ties
// alphabetically.
func printCounts(counts map[string]int) {
	for _, k := range slices.SortedFunc(maps.Keys(counts), func(a, b string) int {
		return cmp.Or(cmp.Compare(counts[b], counts[a]), cmp.Compare(a, b))
	}) {
		fmt.Printf("%5d  %s\n", counts[k], k)
	}
}
