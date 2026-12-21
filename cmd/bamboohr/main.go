package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	"github.com/amikai/openings-mcp/internal/provider/bamboohr"
)

func main() { os.Exit(run()) }

func run() int {
	root, rootFlags, timeout, format := cli.NewRoot("bamboohr", "bamboohr --company SLUG [FLAGS] <companies|search|get> [FLAGS]")
	company := rootFlags.StringLong("company", "", "curated BambooHR subdomain slug, e.g. concept2 (see 'bamboohr companies' for the full list)")

	withTenant := func(cmd string, fn func(context.Context, *bamboohr.Client, string) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *company == "" {
				return errors.New("--company is required")
			}
			slug := strings.ToLower(*company)
			if _, ok := bamboohr.CompaniesBySlug[slug]; !ok {
				return fmt.Errorf("company %q not found; run 'bamboohr companies' to see supported companies", *company)
			}
			// Disable redirect-following so unknown tenants surface as 302 rather than marketing HTML.
			hc := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			client, err := bamboohr.NewClient("https://"+slug+".bamboohr.com", bamboohr.WithClient(hc))
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, client, slug)
		}
	}

	cli.Sub(root, "companies",
		"bamboohr companies [--format text|json]",
		"list curated BambooHR careers sites (company name and subdomain slug)",
		func(*ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, bamboohr.Companies, func(c bamboohr.Company) string { return fmt.Sprintf("%s (%s)", c.Name, c.Slug) })
			}
		})

	// The search subcommand fetches the whole board and prints summaries, optionally
	// filtered by a case-insensitive substring match on the title. There is no
	// pagination - the API returns everything in one response.
	cli.Sub(root, "search",
		"bamboohr --company SLUG search [--keyword TEXT] [--format text|json]",
		"list a careers site's jobs as summaries (client-side keyword filter)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "case-insensitive substring filter on job titles (empty lists every job)")
			return withTenant("search", func(ctx context.Context, client *bamboohr.Client, slug string) error {
				res, err := client.ListJobs(ctx)
				if err != nil {
					return err
				}
				list, ok := res.(*bamboohr.ListResponse)
				if !ok {
					if _, isFound := res.(*bamboohr.ListJobsFound); isFound {
						return fmt.Errorf("tenant %q not found upstream (redirected to the marketing site)", slug)
					}
					return fmt.Errorf("unexpected response type %T", res)
				}
				matched := make([]jobSummaryJSON, 0, len(list.Result))
				for _, j := range list.Result {
					if !cli.ContainsFold(j.JobOpeningName, *keyword) {
						continue
					}
					// Prefer the structured `location`, falling back to `atsLocation` (which
					// alone carries the country) when the former is all-null.
					loc := joinNonEmpty(j.Location.City.Or(""), j.Location.State.Or(""))
					if loc == "" {
						loc = joinNonEmpty(j.AtsLocation.City.Or(""), j.AtsLocation.State.Or(""), j.AtsLocation.Country.Or(""))
					}
					matched = append(matched, jobSummaryJSON{
						ID:               j.ID,
						Title:            j.JobOpeningName,
						Department:       j.DepartmentLabel.Or(""),
						Location:         loc,
						WorkMode:         bamboohr.WorkModeLabel(j.LocationType.Or("")),
						EmploymentStatus: j.EmploymentStatusLabel,
						URL:              fmt.Sprintf("https://%s.bamboohr.com/careers/%s", slug, j.ID),
					})
				}
				if *format == "json" {
					return cli.PrintJSON(map[string]any{"total": list.Meta.TotalCount, "jobs": matched})
				}
				fmt.Printf("BambooHR Jobs Report\nFound %d jobs; showing %d\n\n", list.Meta.TotalCount, len(matched))
				for i, s := range matched {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printFields("Department", s.Department, "Location", s.Location, "Workplace", s.WorkMode,
						"Employment", s.EmploymentStatus, "URL", s.URL, "ID", s.ID)
					fmt.Println()
				}
				return nil
			})
		})

	// The get subcommand fetches one posting from the per-job detail endpoint and prints it
	// in full.
	cli.Sub(root, "get",
		"bamboohr --company SLUG get --id ID [--format text|json]",
		"print one job in full (description and compensation)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			jobID := fs.StringLong("id", "", "job opening id from search results")
			return withTenant("get", func(ctx context.Context, client *bamboohr.Client, slug string) error {
				if *jobID == "" {
					return errors.New("--id is required")
				}
				res, err := client.GetJobDetail(ctx, bamboohr.GetJobDetailParams{ID: *jobID})
				if err != nil {
					return err
				}
				switch r := res.(type) {
				case *bamboohr.DetailResponse:
					jo := &r.Result.JobOpening
					if *format == "json" {
						return cli.PrintJSON(jo)
					}
					fmt.Println(jo.JobOpeningName)
					printFields(
						"Department", jo.DepartmentLabel.Or(""),
						"Location", joinNonEmpty(jo.Location.City.Or(""), jo.Location.State.Or(""), jo.Location.AddressCountry.Or("")),
						"Workplace", bamboohr.WorkModeLabel(jo.LocationType.Or("")),
						"Employment", jo.EmploymentStatusLabel, "Experience", jo.MinimumExperience.Or(""),
						"Compensation", jo.Compensation.Or(""), "Posted", jo.DatePosted.Or(""),
						"URL", fmt.Sprintf("https://%s.bamboohr.com/careers/%s", slug, *jobID),
					)
					if text := cli.HTMLToText(jo.Description); text != "" {
						fmt.Printf("\nDescription:\n%s\n", text)
					}
					return nil
				case *bamboohr.NotFoundError:
					return fmt.Errorf("job %q not found for company %q", *jobID, slug)
				case *bamboohr.GetJobDetailFound:
					return fmt.Errorf("tenant %q not found upstream (redirected to the marketing site)", slug)
				default:
					return fmt.Errorf("unexpected response type %T", res)
				}
			})
		})

	return cli.Run(root, "companies, search, or get")
}

// jobSummaryJSON is the --format json shape for one search result: the
// compact fields a listing needs. The list feed carries no posting date -
// that lives on the detail endpoint only.
type jobSummaryJSON struct {
	ID               string `json:"id"`
	Title            string `json:"title"`
	Department       string `json:"department,omitempty"`
	Location         string `json:"location,omitempty"`
	WorkMode         string `json:"workMode,omitempty"`
	EmploymentStatus string `json:"employmentStatus,omitempty"`
	URL              string `json:"url"`
}

func joinNonEmpty(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), ", ")
}

func printFields(pairs ...string) {
	for i := 0; i+1 < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}
