// Command icims searches curated iCIMS career portals.
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/icims"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("icims", "icims --company COMPANY [FLAGS] <companies|search|detail> [FLAGS]")
	company := rootFS.StringLong("company", "", `curated company name or career-portal host, e.g. "Peraton"`)
	withCompany := func(ctx context.Context, cmd string, args []string, fn func(context.Context, icims.Company, *icims.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := resolveCompany(*company)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c, icims.NewClient("https://"+c.Host, nil))
	}

	cli.Sub(root, "companies", "icims companies [--format text|json]", "list curated iCIMS companies",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, icims.Companies, func(c icims.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Host) })
			}
		})

	cli.Sub(root, "search", "icims --company COMPANY search [--keyword TEXT] [--location TEXT] [--page N] [--format text|json]",
		"search postings for a company",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search")
			location := fs.StringLong("location", "", "free-text location match")
			page := fs.IntLong("page", 0, "zero-based upstream pr page index")
			return func(ctx context.Context, args []string) error {
				return withCompany(ctx, "search", args, func(ctx context.Context, c icims.Company, client *icims.Client) error {
					if *page < 0 {
						return fmt.Errorf("--page must be >= 0, got %d", *page)
					}
					req := icims.SearchRequest{Keyword: *keyword, Page: *page}
					if *location != "" {
						req.Locations = []string{*location}
					}
					res, err := client.Search(ctx, &req)
					if err != nil {
						return err
					}
					type jobJSON struct {
						ID       string `json:"id"`
						Slug     string `json:"slug,omitempty"`
						Title    string `json:"title"`
						Location string `json:"location,omitempty"`
					}
					jobs := make([]jobJSON, len(res.Jobs))
					for i, j := range res.Jobs {
						jobs[i] = jobJSON{j.ID, j.Slug, j.Title, j.Location}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{
							"total_pages": res.TotalPages,
							"page_size":   res.PageSize,
							"jobs":        jobs,
						})
					}
					fmt.Printf("iCIMS Jobs Report (company: %s)\nUpstream page size %d; total pages %d; showing %d\n\n",
						c.Name, res.PageSize, res.TotalPages, len(jobs))
					for i, j := range jobs {
						fmt.Printf("%d. %s\n", i+1, j.Title)
						printOpt("Location", j.Location, "ID", j.ID)
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail", "icims --company COMPANY detail --id JOB-ID [--format text|json]", "print one posting in full",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "numeric job id from a search result")
			return func(ctx context.Context, args []string) error {
				return withCompany(ctx, "detail", args, func(ctx context.Context, c icims.Company, client *icims.Client) error {
					if strings.TrimSpace(*jobID) == "" {
						return errors.New("--id is required")
					}
					d, err := client.JobDetail(ctx, *jobID)
					if err != nil {
						return err
					}
					desc := cli.HTMLToText(d.DescriptionHTML)
					if *format == "json" {
						return cli.PrintJSON(map[string]any{
							"id":              d.ID,
							"title":           d.Title,
							"location":        d.Location,
							"employer":        d.Employer,
							"posted_at":       d.PostedAtRaw,
							"employment_type": d.EmploymentType,
							"category":        d.Category,
							"url":             d.URL,
							"description":     desc,
						})
					}
					fmt.Println(d.Title)
					printOpt("Location", d.Location, "Employer", d.Employer, "Posted", d.PostedAtRaw, "Type", d.EmploymentType, "ID", d.ID)
					fmt.Printf("URL: %s\n\n%s\n", icims.JobURL(c.Host, d.ID), desc)
					return nil
				})
			}
		})

	os.Exit(cli.Run(root, "companies, search, or detail"))
}

func resolveCompany(company string) (icims.Company, error) {
	if company == "" {
		return icims.Company{}, errors.New("--company is required")
	}
	if c, ok := icims.CompaniesByHost[strings.ToLower(company)]; ok {
		return c, nil
	}
	for _, c := range icims.Companies {
		if strings.EqualFold(c.Name, company) {
			return c, nil
		}
	}
	host := strings.TrimPrefix(strings.TrimPrefix(strings.ToLower(strings.TrimSpace(company)), "https://"), "http://")
	host, _, _ = strings.Cut(host, "/")
	// Allow any *.icims.com host for live debugging beyond the seed roster.
	if strings.HasSuffix(host, ".icims.com") {
		return icims.Company{Name: host, Host: host}, nil
	}
	return icims.Company{}, fmt.Errorf("company %q not found; run 'icims companies' to see supported companies", company)
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
