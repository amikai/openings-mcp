// Command dayforce is a debug CLI for the Dayforce (Ceridian) candidate
// portal API, driving internal/provider/dayforce against the curated
// roster in companies.yaml.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	dayforce "github.com/amikai/openings-mcp/internal/provider/dayforce"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("dayforce", "dayforce --company SLUG [FLAGS] <companies|search|detail> [FLAGS]")
	company := rootFlags.StringLong("company", "", `curated dayforce company slug, e.g. "pca" (see the companies subcommand)`)

	withCompany := func(cmd string, fn func(context.Context, *dayforce.BoardClient, dayforce.Company) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *company == "" {
				return errors.New("--company is required")
			}
			c, ok := dayforce.CompaniesBySlug[*company]
			if !ok {
				return fmt.Errorf("company %q not found; run 'dayforce companies' to see supported companies", *company)
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			client, err := dayforce.NewBoardClient("https://jobs.dayforcehcm.com", nil)
			if err != nil {
				return err
			}
			return fn(ctx, client, c)
		}
	}

	cli.Sub(root, "companies",
		"dayforce companies [--format text|json]",
		"list curated dayforce companies (slug, company name, namespace, board)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, dayforce.Companies, func(c dayforce.Company) string {
					return fmt.Sprintf("%s (%s) [namespace: %s, board: %s]", c.Name, c.Slug(), c.Namespace, c.JobBoardCode)
				})
			}
		})

	// The search subcommand maps every flag onto the search endpoint's real server-side
	// filters. --page is 1-based for the caller; the arithmetic against the
	// fixed 25-row page size happens here, so the client only ever sees a raw
	// paginationStart offset.
	cli.Sub(root, "search",
		"dayforce --company SLUG search [--keyword TEXT] [--location TEXT] [--page N] [--format text|json]",
		"search postings for a company (server-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search")
			location := fs.StringLong("location", "", "free-text location string")
			page := fs.IntLong("page", 1, "1-based page number; page size is fixed upstream")
			return withCompany("search", func(ctx context.Context, client *dayforce.BoardClient, c dayforce.Company) error {
				if *page < 1 {
					return fmt.Errorf("--page must be >= 1, got %d", *page)
				}
				req := dayforce.SearchRequest{
					ClientNamespace: c.Namespace,
					JobBoardCode:    c.JobBoardCode,
					CultureCode:     c.Culture(),
					PaginationStart: dayforce.NewOptInt((*page - 1) * 25),
				}
				if *keyword != "" {
					req.SearchText = dayforce.NewOptString(*keyword)
				}
				if *location != "" {
					req.LocationString = dayforce.NewOptString(*location)
					req.Distance = dayforce.NewOptFloat64(50)
					req.DistanceUnit = dayforce.NewOptInt(0) // 0 = miles
				}
				res, err := client.Search(ctx, req)
				if err != nil {
					return err
				}
				jobs := make([]postingSummaryJSON, len(res.JobPostings))
				for i, p := range res.JobPostings {
					s := postingSummaryJSON{
						ID:     p.JobPostingId,
						Title:  p.JobTitle,
						Remote: p.HasVirtualLocation,
					}
					if len(p.PostingLocations) > 0 {
						s.Location = p.PostingLocations[0].FormattedAddress
					}
					jobs[i] = s
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{
						"maxCount": res.MaxCount,
						"offset":   res.Offset,
						"jobs":     jobs,
					})
				}
				fmt.Printf("Dayforce Jobs Report (company: %s)\nFound %d jobs total; showing %d starting at offset %d\n\n",
					c.Slug(), res.MaxCount, len(jobs), res.Offset)
				for i, s := range jobs {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					if s.Location != "" {
						fmt.Printf("Location: %s\n", s.Location)
					}
					if s.Remote {
						fmt.Println("Remote: yes")
					}
					fmt.Printf("ID: %d\n\n", s.ID)
				}
				return nil
			})
		})

	// The detail subcommand fetches one posting in full via the detail endpoint, which —
	// unlike search — returns a ProblemDetails for an unknown id.
	//
	// JSON mode encodes the generated JobPostingDetail as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail",
		"dayforce --company SLUG detail --id POSTING-ID [--format text|json]",
		"print one posting in full (description sections)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			postingID := fs.IntLong("id", 0, "jobPostingId from a search result")
			return withCompany("detail", func(ctx context.Context, client *dayforce.BoardClient, c dayforce.Company) error {
				if *postingID <= 0 {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				d, err := client.Job(ctx, c.Namespace, c.Culture(), c.JobBoardID, *postingID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Println(d.JobTitle)
				if len(d.PostingLocations) > 0 {
					fmt.Printf("Location: %s\n", d.PostingLocations[0].FormattedAddress)
				}
				if d.HasVirtualLocation {
					fmt.Println("Remote: yes")
				}
				fmt.Printf("Posted: %s\nID: %d\n", d.PostingStartTimestampUTC.Format("2006-01-02"), d.JobPostingId)
				for _, sec := range [][2]string{
					{"Job Description Header", d.JobPostingContent.JobDescriptionHeader.Or("")},
					{"Job Description", d.JobPostingContent.JobDescription.Or("")},
					{"Job Description Footer", d.JobPostingContent.JobDescriptionFooter.Or("")},
				} {
					if text := cli.HTMLToText(sec[1]); text != "" {
						fmt.Printf("\n%s:\n%s\n", sec[0], text)
					}
				}
				return nil
			})
		})

	return cli.Run(root, "companies, search, or detail")
}

type postingSummaryJSON struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
	Remote   bool   `json:"remote,omitempty"`
}
