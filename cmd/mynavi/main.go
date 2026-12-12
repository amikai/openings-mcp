package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/mynavi"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFS, timeout, format := cli.NewRoot("mynavi", "mynavi [FLAGS] <search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://tenshoku.mynavi.jp", "Mynavi Tenshoku base URL")

	cli.Sub(root, "search",
		"mynavi search [--keywords TEXT] [--min-salary N] [--page N] [--format text|json]",
		"search tenshoku.mynavi.jp job listings",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keywords := fs.StringLong("keywords", "", "free text; space-separated terms AND together (Japanese OK)")
			minSalary := fs.IntLong("min-salary", 0,
				"first-year income (初年度年収) floor in units of 10,000 JPY, e.g. 700; only the site's fixed steps are valid; 0 = no filter")
			page := fs.IntLong("page", 1, "1-based page of 50 results")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("search", args); err != nil {
					return err
				}
				if *page < 1 {
					return fmt.Errorf("--page must be >= 1, got %d", *page)
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				resp, err := mynavi.NewClient(*baseURL, nil).Jobs(ctx, &mynavi.JobsRequest{
					Keywords:  *keywords,
					MinSalary: *minSalary,
					Page:      *page,
				})
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(resp)
				}
				fmt.Printf("total=%d page=%d jobs=%d\n\n", resp.Total, *page, len(resp.Jobs))
				for i, job := range resp.Jobs {
					fmt.Printf("%d. [%s] %s\n", i+1, job.ID, job.Title)
					printKVs("   ", "company", job.Company, "employment", job.EmploymentStatus, "location", job.Location,
						"salary", job.Salary, "first_year_income", job.FirstYearIncome, "end_date", job.EndDate)
					fmt.Println()
				}
				return nil
			}
		})

	cli.Sub(root, "detail",
		"mynavi detail --job-id ID [--format text|json]",
		"fetch one posting's full JobPosting data",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("job-id", "", "job ID from search, e.g. 348855-1-29-1")
			return func(ctx context.Context, args []string) error {
				if err := cli.NoArgs("detail", args); err != nil {
					return err
				}
				if *jobID == "" {
					return errors.New("--job-id is required")
				}
				ctx, cancel := context.WithTimeout(ctx, *timeout)
				defer cancel()
				d, err := mynavi.NewClient(*baseURL, nil).JobDetail(ctx, *jobID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Printf("[%s] %s\n", d.ID, d.Title)
				printKVs("", "company", d.Company, "company_url", d.CompanyURL, "employment_type", d.EmploymentType,
					"industry", d.Industry, "occupation", d.OccupationalCategory, "posted", d.DatePosted, "valid_through", d.ValidThrough)
				if n := len(d.Locations); n > 5 {
					fmt.Printf("locations: %d prefectures\n", n)
				} else {
					for _, loc := range d.Locations {
						fmt.Printf("location: %s %s\n", loc.Region, loc.Locality)
					}
				}
				if d.SalaryMin != "" || d.SalaryMax != "" {
					fmt.Printf("salary: %s-%s %s/%s\n", d.SalaryMin, d.SalaryMax, d.SalaryCurrency, d.SalaryUnit)
				}
				printKVs("", "url", d.URL)
				if d.Description != "" {
					fmt.Printf("\n%s\n", d.Description)
				}
				return nil
			}
		})

	return cli.Run(root, "search or detail")
}

func printKVs(prefix string, pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s%s: %s\n", prefix, pairs[i], pairs[i+1])
		}
	}
}
