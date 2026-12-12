package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/adp_myjobs"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("adp_myjobs", "adp_myjobs --company SLUG [FLAGS] <companies|filters|search|get> [FLAGS]")
	company := rootFlags.StringLong("company", "", "MyJobs slug, e.g. guitarcenterexternal")

	withBoard := func(cmd string, fn func(context.Context, *adp_myjobs.Client, string) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *company == "" {
				return errors.New("--company is required")
			}
			slug := strings.ToLower(*company)
			if _, ok := adp_myjobs.CompaniesBySlug[slug]; !ok {
				return fmt.Errorf("company %q not in roster; run 'adp_myjobs companies'", *company)
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, adp_myjobs.NewClient(adp_myjobs.Config{HTTPClient: http.DefaultClient}), slug)
		}
	}

	cli.Sub(root, "companies",
		"adp_myjobs companies [--format text|json]",
		"list curated ADP MyJobs career sites",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, adp_myjobs.Companies, func(c adp_myjobs.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug) })
			}
		})

	cli.Sub(root, "search",
		"adp_myjobs --company SLUG search [--keyword TEXT] [--field FIELDn=VALUE] [--limit N]",
		"list jobs from a MyJobs board (server-side keyword and custom filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "server-side $search over the posting")
			field := fs.StringLong("field", "", "custom filter as FIELDn=VALUE; run the filters subcommand for the codes and values")
			limit := fs.IntLong("limit", 20, "max jobs to print after filtering")
			return withBoard("search", func(ctx context.Context, c *adp_myjobs.Client, slug string) error {
				if *limit <= 0 {
					*limit = 20
				}
				var filters []adp_myjobs.CustomFilter
				// The --field slot code is passed through as given: it is positional per tenant,
				// so this debug CLI cannot validate it, and an unconfigured code is answered
				// with the whole board rather than an error.
				if raw := strings.TrimSpace(*field); raw != "" {
					code, val, ok := strings.Cut(raw, "=")
					if !ok || strings.TrimSpace(code) == "" || strings.TrimSpace(val) == "" {
						return fmt.Errorf("--field wants FIELDn=VALUE, got %q", raw)
					}
					filters = []adp_myjobs.CustomFilter{{Field: strings.TrimSpace(code), Value: strings.TrimSpace(val)}}
				}
				page, err := c.ListJobRequisitions(ctx, slug, adp_myjobs.ListParams{
					Search:        strings.TrimSpace(*keyword),
					CustomFilters: filters,
					Top:           *limit,
				})
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": page.Count, "shown": len(page.JobRequisitions), "jobs": page.JobRequisitions})
				}
				fmt.Printf("# %s total=%d shown=%d\n", slug, page.Count, len(page.JobRequisitions))
				for _, j := range page.JobRequisitions {
					fmt.Printf("%s\t%s\t%s\n", j.ReqIDString(), j.Title(), j.PrimaryLocation())
				}
				return nil
			})
		})

	cli.Sub(root, "filters",
		"adp_myjobs --company SLUG filters",
		"print the board's custom filter dimensions and values",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return withBoard("filters", func(ctx context.Context, c *adp_myjobs.Client, slug string) error {
				catalog, err := c.GetCustomFilters(ctx, slug)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(catalog)
				}
				for _, f := range catalog.FilterList {
					fmt.Printf("%s\t%s\t(%d values)\n", f.Category, f.CategoryLabel, len(f.FilterList))
					for _, v := range f.FilterList {
						fmt.Printf("\t%s\n", v.Value)
					}
				}
				return nil
			})
		})

	cli.Sub(root, "get",
		"adp_myjobs --company SLUG get --id ID",
		"print one job with plain-text description",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job reqId from search results")
			return withBoard("get", func(ctx context.Context, c *adp_myjobs.Client, slug string) error {
				if *jobID == "" {
					return errors.New("--id is required")
				}
				j, err := c.GetJobRequisition(ctx, slug, *jobID)
				if err != nil {
					return err
				}
				desc := cli.HTMLToText(j.JobDescription + "\n" + j.JobQualifications)
				url := adp_myjobs.ApplyURL(slug, j.ReqIDString())
				if *format == "json" {
					return cli.PrintJSON(map[string]any{
						"id":          j.ReqIDString(),
						"title":       j.Title(),
						"location":    j.PrimaryLocation(),
						"url":         url,
						"description": desc,
					})
				}
				fmt.Printf("%s\n%s\n%s\n\n%s\n", j.Title(), j.PrimaryLocation(), url, desc)
				return nil
			})
		})

	return cli.Run(root, "companies, filters, search, or get")
}
