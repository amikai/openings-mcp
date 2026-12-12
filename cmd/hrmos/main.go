package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/hrmos"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("hrmos", "hrmos --company SLUG [FLAGS] <companies|search|detail> [FLAGS]")
	baseURL := rootFS.StringLong("base-url", "https://hrmos.co", "HRMOS 採用 base URL")
	company := rootFS.StringLong("company", "", "HRMOS tenant slug, e.g. moneyforward")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, string, *hrmos.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		if *company == "" {
			return errors.New("--company is required")
		}
		// --company accepts either a curated roster slug or an arbitrary live
		// HRMOS tenant slug — unlike join.com, a HRMOS slug needs no roster lookup
		// to resolve (see internal/ats.HrmosAdapter.ParseCareersURL).
		slug := *company
		if c, ok := hrmos.CompaniesBySlug[strings.ToLower(*company)]; ok {
			slug = c.Slug
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, slug, hrmos.NewClient(*baseURL, nil))
	}

	cli.Sub(root, "companies", "hrmos companies [--format text|json]", "list curated HRMOS companies",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, hrmos.Companies, func(c hrmos.RosterCompany) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug) })
			}
		})

	// The search subcommand fetches the tenant's whole job dump (Client.AllJobs already
	// loops every page) then filters client-side and prints summaries.
	cli.Sub(root, "search", "hrmos --company SLUG search [--keyword TEXT] [--location TEXT] [--format text|json]",
		"list a tenant's whole job dump (client-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "substring filter on job titles")
			location := fs.StringLong("location", "", "substring filter on location")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, func(ctx context.Context, slug string, c *hrmos.Client) error {
					resp, err := c.AllJobs(ctx, slug)
					if err != nil {
						return err
					}
					matched := make([]hrmos.Job, 0, len(resp.Jobs))
					for _, j := range resp.Jobs {
						if cli.ContainsFold(j.Title, *keyword) && cli.ContainsFold(j.Location, *location) {
							matched = append(matched, j)
						}
					}
					if *format == "json" {
						return cli.PrintJSON(map[string]any{
							"total":  resp.Total,
							"jobs":   matched,
							"facets": resp.Facets,
						})
					}
					fmt.Printf("HRMOS Jobs Report (tenant: %s)\nTotal %d; showing %d\n", slug, resp.Total, len(matched))
					if len(resp.Facets) > 0 {
						fmt.Println("Facets:")
						for _, g := range resp.Facets {
							fmt.Printf("  %s: %s\n", g.Label, strings.Join(g.Options, ", "))
						}
					}
					fmt.Println()
					for i, j := range matched {
						fmt.Printf("%d. [%s] %s\n", i+1, j.ID, j.Title)
						if j.Location != "" {
							fmt.Printf("   location: %s\n", j.Location)
						}
						fmt.Println()
					}
					return nil
				})
			}
		})

	cli.Sub(root, "detail", "hrmos --company SLUG detail --job-id ID [--format text|json]", "fetch one posting's full JobPosting data",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("job-id", "", "job ID from a search result, e.g. 0000265")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "detail", args, func(ctx context.Context, slug string, c *hrmos.Client) error {
					if *jobID == "" {
						return errors.New("--job-id is required (take it from a search result)")
					}
					d, err := c.JobDetail(ctx, slug, *jobID)
					if err != nil {
						if errors.Is(err, hrmos.ErrNotFound) {
							return fmt.Errorf("job %q not found for tenant %q", *jobID, slug)
						}
						return err
					}
					if *format == "json" {
						return cli.PrintJSON(d)
					}
					fmt.Printf("[%s] %s\ncompany: %s\n", d.ID, d.Title, d.Company)
					for _, kv := range [][2]string{
						{"employment_type", d.EmploymentType},
						{"posted", d.DatePosted},
						{"valid_through", d.ValidThrough},
					} {
						if kv[1] != "" {
							fmt.Printf("%s: %s\n", kv[0], kv[1])
						}
					}
					for _, loc := range d.Locations {
						fmt.Printf("location: %s%s%s (%s)\n", loc.Region, loc.Locality, loc.Street, loc.PostalCode)
					}
					if d.SalaryMin != "" || d.SalaryMax != "" {
						fmt.Printf("salary: %s-%s %s/%s\n", d.SalaryMin, d.SalaryMax, d.SalaryCurrency, d.SalaryUnit)
					} else if d.SalaryNote != "" {
						fmt.Printf("salary: %s\n", d.SalaryNote)
					}
					fmt.Printf("url: %s\n", d.URL)
					if d.Description != "" {
						fmt.Printf("\n%s\n", d.Description)
					}
					return nil
				})
			}
		})

	os.Exit(cli.Run(root, "companies, search, or detail"))
}
