// Command remotive is a debug CLI for Remotive's public remote-jobs API.
//
//	go run ./cmd/remotive search --keyword golang --category software-development
//	go run ./cmd/remotive detail --id 2091069
//	go run ./cmd/remotive categories
//
// Every invocation fetches the full dump once and filters it client-side —
// the API's documented query params are no-ops (see the deviation notes in
// internal/provider/remotive/openapi.yaml). Upstream blocks >2 requests
// per minute and asks for at most ~4 fetches a day, so keep invocations
// sparse.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/remotive"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("remotive", "remotive [FLAGS] <search|detail|categories> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://remotive.com/api", "Remotive API base URL")

	cli.Sub(root, "search",
		"remotive search [--keyword TEXT] [--category NAME|SLUG] [--company TEXT] [--job-type TYPE] [--location TEXT] [--limit N] [--format text|json]",
		"fetch the dump and filter it client-side (upstream query params are no-ops)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring over title, tags, and description")
			category := fs.StringLong("category", "", `category name or slug, e.g. "software-development" (see 'remotive categories')`)
			company := fs.StringLong("company", "", "case-insensitive company name substring")
			jobType := fs.StringLong("job-type", "", "exact job_type, e.g. full_time, contract, part_time, freelance")
			location := fs.StringLong("location", "", `case-insensitive substring of candidate_required_location, e.g. "usa"`)
			limit := fs.IntLong("limit", 20, "max results to print (filtering is client-side; the API has no paging)")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				if *limit < 1 {
					return fmt.Errorf("--limit must be >= 1, got %d", *limit)
				}
				res, err := fetchJobs(ctx, *baseURL, *timeout)
				if err != nil {
					return err
				}
				matched := remotive.FilterJobs(res.Jobs, remotive.FilterOptions{
					Keyword:  *keyword,
					Category: *category,
					Company:  *company,
					JobType:  *jobType,
					Location: *location,
				})
				shown := matched[:min(*limit, len(matched))]
				jobs := make([]jobSummaryJSON, len(shown))
				for i, j := range shown {
					jobs[i] = jobSummaryJSON{
						ID:       j.ID,
						Title:    j.Title,
						Company:  j.CompanyName,
						Category: j.Category,
						JobType:  j.JobType,
						Location: j.CandidateRequiredLocation,
						Salary:   j.Salary,
						PostedAt: j.PublicationDate,
						URL:      j.URL,
					}
				}
				if *format == "json" {
					return cli.PrintJSON(struct {
						Total int              `json:"total"`
						Jobs  []jobSummaryJSON `json:"jobs"`
					}{len(matched), jobs})
				}
				fmt.Printf("Remotive Jobs Report (dump size: %d)\nMatched %d jobs; showing %d\n\n", res.JobCount, len(matched), len(jobs))
				for i, s := range jobs {
					fmt.Printf("%d. %s\nCompany: %s\nCategory: %s (%s)\n", i+1, s.Title, s.Company, s.Category, s.JobType)
					printOpt("Location", s.Location, "Salary", s.Salary, "Posted", s.PostedAt)
					fmt.Printf("ID: %d\n\n", s.ID)
				}
				return nil
			}
		})

	// The detail subcommand resolves one job from the dump by id — the API has no detail
	// endpoint, so an id that has left the dump (or never existed) is simply
	// not found.
	//
	// JSON mode encodes the generated Job as-is — detail is for seeing the whole record.
	cli.Sub(root, "detail", "remotive detail --id JOB-ID [--format text|json]",
		"print one job in full (resolved from the dump; there is no detail endpoint)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.IntLong("id", 0, "Remotive job id from a search result")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *jobID == 0 {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				res, err := fetchJobs(ctx, *baseURL, *timeout)
				if err != nil {
					return err
				}
				for _, j := range res.Jobs {
					if j.ID != *jobID {
						continue
					}
					if *format == "json" {
						return cli.PrintJSON(j)
					}
					fmt.Printf("%s\nCompany: %s\nCategory: %s (%s)\n", j.Title, j.CompanyName, j.Category, j.JobType)
					printOpt("Location", j.CandidateRequiredLocation, "Salary", j.Salary)
					fmt.Printf("Posted: %s\n", j.PublicationDate)
					if len(j.Tags) > 0 {
						fmt.Printf("Tags: %v\n", j.Tags)
					}
					fmt.Printf("URL: %s\n\nDescription:\n%s\n", j.URL, cli.HTMLToText(j.Description))
					return nil
				}
				return fmt.Errorf("job %d not found in the current dump (%d jobs); it may have expired", *jobID, res.JobCount)
			}
		})

	cli.Sub(root, "categories", "remotive categories [--format text|json]",
		"list job categories (name and slug)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("categories", args); err != nil {
					return err
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				client, err := remotive.NewClient(*baseURL)
				if err != nil {
					return err
				}
				res, err := client.ListCategories(ctx)
				if err != nil {
					return err
				}
				return cli.PrintCompanies(*format, res.Jobs, func(c remotive.Category) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Slug)
				})
			}
		})

	os.Exit(cli.Run(root, "search, detail, or categories"))
}

type jobSummaryJSON struct {
	ID       int    `json:"id"`
	Title    string `json:"title"`
	Company  string `json:"company"`
	Category string `json:"category"`
	JobType  string `json:"job_type"`
	Location string `json:"location,omitempty"`
	Salary   string `json:"salary,omitempty"`
	PostedAt string `json:"postedAt,omitempty"`
	URL      string `json:"url"`
}

// fetchJobs pulls the full dump — the only read the API supports.
func fetchJobs(ctx context.Context, baseURL string, timeout time.Duration) (*remotive.JobList, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	client, err := remotive.NewClient(baseURL)
	if err != nil {
		return nil, err
	}
	return client.ListJobs(ctx)
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
