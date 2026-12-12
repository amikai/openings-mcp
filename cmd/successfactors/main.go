package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/successfactors"
)

func main() {
	root, rootFS, timeout, format := cli.NewRoot("successfactors", "successfactors --company COMPANY [FLAGS] <companies|search|facets|detail> [FLAGS]")
	company := rootFS.StringLong("company", "", `curated company name or career-site host, e.g. "SAP" or "jobs.sap.com"`)

	withClient := func(
		cmd string,
		fn func(context.Context, successfactors.Company, *successfactors.Client) error,
	) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			c, err := resolveCompany(*company)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, c, successfactors.NewClient("https://"+c.Host, nil))
		}
	}

	cli.Sub(root, "companies", "successfactors companies [--format text|json]",
		"list curated SuccessFactors companies (company name and career-site host)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, successfactors.Companies, func(c successfactors.Company) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Host)
				})
			}
		})

	cli.Sub(root, "search",
		"successfactors --company COMPANY search [--keyword TEXT] [--location TEXT] [--filter NAME=VALUE]... [--department VALUE] [--career-status VALUE] [--country CC] [--start-row N] [--format text|json]",
		"search postings for a company (server-side filters)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "free-text keyword search across title and description")
			location := fs.StringLong("location", "", "free-text fuzzy location match")
			department := fs.StringLong("department", "", "department facet raw value from 'facets' (not the translated label)")
			careerStatus := fs.StringLong("career-status", "", "career-status facet raw value from 'facets'")
			country := fs.StringLong("country", "", "ISO 3166-1 alpha-2 country code, e.g. DE")
			filters := fs.StringListLong("filter", "tenant facet as name=value (repeatable; run 'facets' for valid names and values)")
			startRow := fs.IntLong("start-row", 0, "zero-based result offset")
			return withClient("search", func(ctx context.Context, c successfactors.Company, client *successfactors.Client) error {
				if *startRow < 0 {
					return fmt.Errorf("--start-row must be >= 0, got %d", *startRow)
				}
				built, err := buildSearchFilters(searchFlags{
					department:   *department,
					careerStatus: *careerStatus,
					country:      *country,
					filters:      *filters,
				})
				if err != nil {
					return err
				}
				res, err := client.Search(ctx, &successfactors.SearchRequest{
					Query:          *keyword,
					LocationSearch: *location,
					Filters:        built,
					StartRow:       *startRow,
				})
				if err != nil {
					return err
				}
				jobs := make([]jobSummaryJSON, len(res.Jobs))
				for i, j := range res.Jobs {
					jobs[i] = jobSummaryJSON{ID: j.ID, Title: j.Title, Location: j.Location}
				}
				if *format == "json" {
					return cli.PrintJSON(struct {
						Total int              `json:"total"`
						Jobs  []jobSummaryJSON `json:"jobs"`
					}{res.TotalCount, jobs})
				}
				fmt.Printf("SuccessFactors Jobs Report (company: %s)\nFound %d jobs; showing %d\n\n", c.Name, res.TotalCount, len(jobs))
				for i, j := range jobs {
					fmt.Printf("%d. %s\n", i+1, j.Title)
					if j.Location != "" {
						fmt.Printf("Location: %s\n", j.Location)
					}
					fmt.Printf("ID: %s\n\n", j.ID)
				}
				return nil
			})
		})

	cli.Sub(root, "facets", "successfactors --company COMPANY facets [--keyword TEXT] [--format text|json]",
		"list this company's filter dimensions and live option counts",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "narrow facet counts to this keyword, same as search --keyword")
			return withClient("facets", func(ctx context.Context, _ successfactors.Company, client *successfactors.Client) error {
				res, err := client.FacetValues(ctx, &successfactors.SearchRequest{Query: *keyword})
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(res.Facets)
				}
				if len(res.Facets) == 0 {
					fmt.Println("no filter dimensions configured for this query")
					return nil
				}
				for dim, options := range res.Facets {
					fmt.Printf("%s:\n", dim)
					for _, o := range options {
						label := o.Translated
						if label == "" {
							label = o.Name
						}
						fmt.Printf("  %s (%s): %d\n", label, o.Name, o.Count)
					}
				}
				return nil
			})
		})

	cli.Sub(root, "detail", "successfactors --company COMPANY detail --id JOB-ID [--format text|json]",
		"print one posting in full (description and best-effort location/employer/posted date)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "numeric job id from a search result")
			return withClient("detail", func(ctx context.Context, c successfactors.Company, client *successfactors.Client) error {
				if *jobID == "" {
					return errors.New("--id is required (take it from a search result's ID)")
				}
				d, err := client.JobDetail(ctx, *jobID)
				if err != nil {
					return err
				}
				if *format == "json" {
					return cli.PrintJSON(d)
				}
				fmt.Println(d.Title)
				for _, kv := range [][2]string{{"Company", d.Employer}, {"Location", d.Location}, {"Posted", d.PostedAtRaw}} {
					if kv[1] != "" {
						fmt.Printf("%s: %s\n", kv[0], kv[1])
					}
				}
				fmt.Printf("URL: https://%s/job/%s/%s/\n", c.Host, *jobID, *jobID)
				if text := cli.HTMLToText(d.DescriptionHTML); text != "" {
					fmt.Printf("\n%s\n", text)
				}
				return nil
			})
		})

	os.Exit(cli.Run(root, "companies, search, facets, or detail"))
}

// resolveCompany accepts a curated company name or its career-site host
// directly, and returns the Company record — the CLI's --company mirrors
// what a caller could otherwise only get by reading companies.yaml.
func resolveCompany(company string) (successfactors.Company, error) {
	if company == "" {
		return successfactors.Company{}, errors.New("--company is required")
	}
	if c, ok := successfactors.CompaniesByHost[strings.ToLower(company)]; ok {
		return c, nil
	}
	for _, c := range successfactors.Companies {
		if strings.EqualFold(c.Name, company) {
			return c, nil
		}
	}
	return successfactors.Company{}, fmt.Errorf("company %q not found; run 'successfactors companies' to see supported companies", company)
}

type jobSummaryJSON struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Location string `json:"location,omitempty"`
}

type searchFlags struct {
	department, careerStatus, country string
	filters                           []string
}

func buildSearchFilters(f searchFlags) (map[string]string, error) {
	filters := make(map[string]string, len(f.filters)+3)
	for _, raw := range f.filters {
		name, value, ok := strings.Cut(raw, "=")
		name, value = strings.TrimSpace(name), strings.TrimSpace(value)
		if !ok || name == "" || value == "" {
			return nil, fmt.Errorf("--filter %q must be name=value", raw)
		}
		if _, exists := filters[name]; exists {
			return nil, fmt.Errorf("filter %q was specified more than once", name)
		}
		filters[name] = value
	}
	for _, leg := range []struct{ name, value, flag string }{
		{"department", f.department, "--department"},
		{"customfield3", f.careerStatus, "--career-status"},
		{"country", f.country, "--country"},
	} {
		if leg.value == "" {
			continue
		}
		if _, exists := filters[leg.name]; exists {
			return nil, fmt.Errorf("filter %q conflicts with %q", leg.name, leg.flag)
		}
		filters[leg.name] = leg.value
	}
	return filters, nil
}
