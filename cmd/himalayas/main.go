package main

import (
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	himalayas "github.com/amikai/openings-mcp/internal/provider/himalayas"
)

func main() {
	root, _, timeout, format := cli.NewRoot("himalayas", "himalayas [FLAGS] <browse|search> [FLAGS]")
	withClient := func(ctx context.Context, cmd string, args []string, fn func(context.Context, *himalayas.Client) error) error {
		if err := cli.NoArgs(cmd, args); err != nil {
			return err
		}
		c, err := himalayas.NewClient("https://himalayas.app")
		if err != nil {
			return err
		}
		ctx, cancel := context.WithTimeout(ctx, *timeout)
		defer cancel()
		return fn(ctx, c)
	}

	cli.Sub(root, "browse", "himalayas browse [--limit N] [--offset N] [--format text|json]",
		"page through the full unfiltered remote jobs feed",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			limit := fs.IntLong("limit", 20, "page size, 1-20")
			offset := fs.IntLong("offset", 0, "zero-based result offset")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "browse", args, func(ctx context.Context, c *himalayas.Client) error {
					if *limit < 1 || *limit > 20 || *offset < 0 {
						return fmt.Errorf("invalid paging: limit=%d offset=%d", *limit, *offset)
					}
					res, err := c.BrowseJobs(ctx, himalayas.BrowseJobsParams{
						Limit:  himalayas.NewOptInt(*limit),
						Offset: himalayas.NewOptInt(*offset),
					})
					if err != nil {
						return err
					}
					return printJobs(res.TotalCount, res.Jobs, *format, "Himalayas Remote Jobs Feed")
				})
			}
		})

	// The search subcommand maps every flag directly onto the search endpoint's real
	// server-side filters. Note the API rejects unrecognized --country,
	// --timezone, and --company values as 400 errors rather than returning
	// empty results.
	cli.Sub(root, "search",
		"himalayas search [--keyword TEXT] [--country CC] [--worldwide] [--seniority LEVELS] [--employment-type TYPES] [--company SLUG] [--timezone TZ] [--sort ORDER] [--page N] [--format text|json]",
		"search remote jobs with server-side filters",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			var kw, co, sen, emp, comp, tz string
			var ww, exWW bool
			var page int
			s := func(dst *string, name, usage string) { fs.StringVar(dst, 0, name, "", usage) }
			s(&kw, "keyword", "free-text query")
			s(&co, "country", "ISO alpha-2 or country name")
			fs.BoolVar(&ww, 0, "worldwide", "limit to worldwide-friendly jobs")
			fs.BoolVar(&exWW, 0, "exclude-worldwide", "exclude worldwide matches when --country is set")
			s(&sen, "seniority", "seniority filters CSV")
			s(&emp, "employment-type", "employment types CSV")
			s(&comp, "company", "company slug CSV")
			s(&tz, "timezone", "timezone filter, e.g. UTC-5")
			sortOrder := fs.StringEnumLong("sort", "sort order", "relevant", "recent", "salaryAsc", "salaryDesc", "nameAToZ", "nameZToA", "jobs")
			fs.IntVar(&page, 0, "page", 1, "1-based page (20 per page)")
			return func(ctx context.Context, args []string) error {
				return withClient(ctx, "search", args, func(ctx context.Context, c *himalayas.Client) error {
					if page < 1 {
						return fmt.Errorf("--page must be >= 1, got %d", page)
					}
					params := himalayas.SearchJobsParams{
						Sort: himalayas.NewOptSearchJobsSort(himalayas.SearchJobsSort(*sortOrder)), Page: himalayas.NewOptInt(page),
					}
					for dst, val := range map[*himalayas.OptString]string{
						&params.Q:              kw,
						&params.Country:        co,
						&params.Seniority:      sen,
						&params.EmploymentType: emp,
						&params.Company:        comp,
						&params.Timezone:       tz,
					} {
						if val != "" {
							*dst = himalayas.NewOptString(val)
						}
					}
					if ww {
						params.Worldwide = himalayas.NewOptBool(true)
					}
					if exWW {
						params.ExcludeWorldwide = himalayas.NewOptBool(true)
					}
					res, err := c.SearchJobs(ctx, params)
					if err != nil {
						return err
					}
					switch d := res.(type) {
					case *himalayas.JobsResponse:
						return printJobs(d.TotalCount, d.Jobs, *format, "Himalayas Remote Jobs Search")
					case *himalayas.SearchError:
						return fmt.Errorf("himalayas rejected the search: %s", d.Errors)
					default:
						return fmt.Errorf("unexpected response type %T", res)
					}
				})
			}
		})

	os.Exit(cli.Run(root, "browse or search"))
}

// jobSummaryJSON is the --format json shape for one job: the compact
// fields a listing needs, no description. The guid doubles as the job's
// public himalayas.app posting URL.
type jobSummaryJSON struct {
	GUID           string   `json:"guid"`
	Title          string   `json:"title"`
	Company        string   `json:"company"`
	CompanySlug    string   `json:"companySlug"`
	EmploymentType string   `json:"employmentType"`
	Seniority      []string `json:"seniority,omitempty"`
	Salary         string   `json:"salary,omitempty"`
	Locations      []string `json:"locations,omitempty"`
	PostedAt       string   `json:"postedAt"`
}

// formatSalary renders the disclosed salary range, e.g. "USD 120000-180000
// annual". A null currency means no salary line at all, since the currency
// is required to render either bound meaningfully.
func formatSalary(j himalayas.Job) string {
	if j.Currency.Null {
		return ""
	}
	lo, hasMin := j.MinSalary.Value, j.MinSalary.Set && !j.MinSalary.Null
	hi, hasMax := j.MaxSalary.Value, j.MaxSalary.Set && !j.MaxSalary.Null
	var b string
	switch {
	case hasMin && hasMax:
		b = fmt.Sprintf("%.0f-%.0f", lo, hi)
	case hasMin:
		b = fmt.Sprintf("from %.0f", lo)
	case hasMax:
		b = fmt.Sprintf("up to %.0f", hi)
	default:
		return ""
	}
	return fmt.Sprintf("%s %s %s", j.Currency.Value, b, j.SalaryPeriod)
}

func printJobs(total int, raw []himalayas.Job, format, heading string) error {
	jobs := make([]jobSummaryJSON, len(raw))
	for i, j := range raw {
		s := jobSummaryJSON{
			GUID:           j.GUID,
			Title:          j.Title,
			Company:        j.CompanyName,
			CompanySlug:    j.CompanySlug,
			EmploymentType: string(j.EmploymentType),
			Salary:         formatSalary(j),
			Locations:      j.LocationRestrictions,
			PostedAt:       time.Unix(j.PubDate, 0).UTC().Format("2006-01-02"),
		}
		for _, lvl := range j.Seniority {
			s.Seniority = append(s.Seniority, string(lvl))
		}
		jobs[i] = s
	}
	if format == "json" {
		return cli.PrintJSON(map[string]any{"total": total, "jobs": jobs})
	}
	fmt.Printf("%s\nFound %d jobs; showing %d\n\n", heading, total, len(jobs))
	for i, s := range jobs {
		fmt.Printf("%d. %s\nCompany: %s (%s)\nType: %s", i+1, s.Title, s.Company, s.CompanySlug, s.EmploymentType)
		if len(s.Seniority) > 0 {
			fmt.Printf(" (%s)", strings.Join(s.Seniority, ", "))
		}
		fmt.Println()
		if s.Salary != "" {
			fmt.Printf("Salary: %s\n", s.Salary)
		}
		locs := "Worldwide"
		if len(s.Locations) > 0 {
			locs = strings.Join(s.Locations, ", ")
		}
		fmt.Printf("Locations: %s\nPosted: %s\nURL: %s\n\n", locs, s.PostedAt, s.GUID)
	}
	return nil
}
