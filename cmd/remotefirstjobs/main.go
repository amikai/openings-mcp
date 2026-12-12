// Command remotefirstjobs is a debug CLI for RemoteFirstJobs' public
// jobs API.
//
//	go run ./cmd/remotefirstjobs search --query golang --page 1
//	go run ./cmd/remotefirstjobs search --category software-development
//	go run ./cmd/remotefirstjobs detail --id senior-product-manager-ai-platform-837752
//
// Search runs server-side (full-text query, category, page 0-4 of 100
// jobs each). There is no per-job detail endpoint, so detail scans
// search pages for the id; pass the same --query/--category the id was
// found under to shorten the scan (see the quirk notes in
// internal/provider/remotefirstjobs/openapi.yaml).
package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/remotefirstjobs"
)

type jobSummaryJSON struct {
	ID        string   `json:"id"`
	Title     string   `json:"title"`
	Company   string   `json:"company"`
	Category  string   `json:"category"`
	Seniority string   `json:"seniority"`
	Locations []string `json:"locations,omitempty"`
	SalaryMin int      `json:"salaryMin,omitempty"`
	SalaryMax int      `json:"salaryMax,omitempty"`
	PostedAt  string   `json:"postedAt"`
	URL       string   `json:"url"`
}

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("remotefirstjobs", "remotefirstjobs [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://remotefirstjobs.com/api", "RemoteFirstJobs API base URL")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *remotefirstjobs.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := remotefirstjobs.NewClient(*baseURL)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c)
	}

	cli.Sub(root, "search",
		"remotefirstjobs search [--query TEXT] [--category NAME] [--page 0-4] [--limit N] [--format text|json]",
		"search jobs server-side (newest first, 24h publication delay)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			query := fs.StringLong("query", "", `full-text search term, e.g. "python" or "react engineer"`)
			category := fs.StringLong("category", "", `category filter, e.g. "software-development" or "design" (see openapi.yaml for the full list)`)
			page := fs.IntLong("page", 0, "page number, 0-4 (100 jobs per page)")
			limit := fs.IntLong("limit", 20, "max results to print out of the fetched page")
			return func(ctx context.Context, args []string) error {
				if *page < 0 || *page > 4 {
					return fmt.Errorf("--page must be between 0 and 4, got %d", *page)
				}
				if *limit < 1 {
					return fmt.Errorf("--limit must be >= 1, got %d", *limit)
				}
				return withClient(ctx, "search", args, func(ctx context.Context, c *remotefirstjobs.Client) error {
					params := remotefirstjobs.SearchJobsParams{Page: remotefirstjobs.NewOptInt(*page)}
					if *query != "" {
						params.Query = remotefirstjobs.NewOptString(*query)
					}
					if *category != "" {
						params.Category = remotefirstjobs.NewOptString(*category)
					}
					res, err := c.SearchJobs(ctx, params)
					if err != nil {
						return err
					}
					result, ok := res.(*remotefirstjobs.SearchJobsResult)
					if !ok {
						return res.(*remotefirstjobs.Error)
					}
					shown := result.Jobs[:min(*limit, len(result.Jobs))]
					jobs := make([]jobSummaryJSON, len(shown))
					for i, j := range shown {
						jobs[i] = jobSummaryJSON{
							ID:        j.ID,
							Title:     j.Title,
							Company:   j.CompanyName,
							Category:  j.Category,
							Seniority: j.Seniority,
							Locations: j.Locations,
							SalaryMin: j.SalaryMin.Or(0),
							SalaryMax: j.SalaryMax.Or(0),
							PostedAt:  j.PublishedAt,
							URL:       j.URL,
						}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{
							"page":  result.Page,
							"total": result.JobsCount,
							"jobs":  jobs,
						})
					}
					fmt.Printf("RemoteFirstJobs Report (page %d: %d jobs; showing %d)\n\n", result.Page, result.JobsCount, len(jobs))
					for i, s := range jobs {
						fmt.Printf("%d. %s\n", i+1, s.Title)
						printJobLines(s.Company, s.Category, s.Seniority, s.Locations, s.SalaryMin, s.SalaryMax, s.PostedAt)
						fmt.Printf("ID: %s\n\n", s.ID)
					}
					return nil
				})
			}
		})

	// JSON mode encodes the generated Job as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail",
		"remotefirstjobs detail --id JOB-ID [--query TEXT] [--category NAME] [--format text|json]",
		"print one job in full (resolved by scanning search pages; there is no detail endpoint)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job id (slug) from a search result")
			query := fs.StringLong("query", "", "the search term the id was found under (narrows the page scan)")
			category := fs.StringLong("category", "", "the job's category (narrows the page scan)")
			return func(ctx context.Context, args []string) error {
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				return withClient(ctx, "detail", args, func(ctx context.Context, c *remotefirstjobs.Client) error {
					j, err := c.FindJob(ctx, *jobID, remotefirstjobs.FindOptions{Query: *query, Category: *category})
					if err != nil {
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(*j)
					}
					fmt.Println(j.Title)
					printJobLines(j.CompanyName, j.Category, j.Seniority, j.Locations, j.SalaryMin.Or(0), j.SalaryMax.Or(0), j.PublishedAt)
					fmt.Printf("URL: %s\n\nDescription:\n%s\n", j.URL, cli.HTMLToText(j.Description))
					return nil
				})
			}
		})

	return cli.Run(root, "search or detail")
}

func printJobLines(company, category, seniority string, locs []string, minSal, maxSal int, posted string) {
	fmt.Printf("Company: %s\nCategory: %s (%s)\n", company, category, seniority)
	if len(locs) > 0 {
		fmt.Printf("Locations: %v\n", locs)
	}
	if minSal > 0 || maxSal > 0 {
		fmt.Printf("Salary: %d - %d\n", minSal, maxSal)
	}
	fmt.Printf("Posted: %s\n", posted)
}
