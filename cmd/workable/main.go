package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"

	"github.com/amikai/openings-mcp/internal/cli"
	workable "github.com/amikai/openings-mcp/internal/provider/workable"
)

const apiBaseURL = "https://apply.workable.com"

func main() {
	root, rootFS, timeout, format := cli.NewRoot("workable", "workable --company COMPANY [FLAGS] <companies|search|get|filters> [FLAGS]")
	company := rootFS.StringLong("company", "", `Workable account subdomain from the careers URL, e.g. "blueground" in apply.workable.com/blueground`)

	withClient := func(cmd string, fn func(context.Context, string, *workable.Client) error) func(context.Context, []string) error {
		return func(ctx context.Context, args []string) error {
			if err := cli.NoArgs(cmd, args); err != nil {
				return err
			}
			if *company == "" {
				return errors.New("--company is required")
			}
			// --company must be --company to be a curated company — same policy
			// as cmd/smartrecruiters — and returns the roster's account subdomain.
			c, ok := workable.CompaniesByAccount[strings.ToLower(*company)]
			if !ok {
				return fmt.Errorf("company %q not found; run 'workable companies' to see supported companies", *company)
			}
			client, err := workable.NewClient(apiBaseURL)
			if err != nil {
				return err
			}
			ctx, cancel := context.WithTimeout(ctx, *timeout)
			defer cancel()
			return fn(ctx, c.Account, client)
		}
	}

	cli.Sub(root, "companies", "workable companies [--format text|json]",
		"list curated Workable companies (company name and account subdomain)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return func(_ context.Context, args []string) error {
				if err := cli.NoArgs("companies", args); err != nil {
					return err
				}
				return cli.PrintCompanies(*format, workable.Companies, func(c workable.RosterCompany) string {
					return fmt.Sprintf("%s (%s)", c.Name, c.Account)
				})
			}
		})

	// The search subcommand maps every flag onto the job board API's real server-side
	// filters. Pagination is cursor-only: rerun with --token set to the
	// previous output's next-page cursor.
	cli.Sub(root, "search",
		"workable --company COMPANY search [--keyword TEXT] [--country C] [--region R] [--city CITY] [--department ID] [--workplace W] [--worktype W] [--remote true|false] [--token CURSOR] [--format text|json]",
		"search jobs for a company (server-side filters, cursor pagination)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			keyword := fs.StringLong("keyword", "", "server-side keyword search over title and posting body text")
			country := fs.StringLong("country", "", `country name as the filters facets list it, e.g. "Greece"`)
			region := fs.StringLong("region", "", `state/region name, e.g. "Attica"`)
			city := fs.StringLong("city", "", "city name")
			department := fs.IntLong("department", 0, "numeric department id from 'workable filters' (not the display name)")
			workplace := fs.StringLong("workplace", "", "on_site, hybrid, or remote")
			worktype := fs.StringLong("worktype", "", "full, part, contract, or temporary")
			remote := fs.StringLong("remote", "", "true or false")
			token := fs.StringLong("token", "", "nextPage cursor from the previous page (page size is a fixed 10)")
			return withClient("search", func(ctx context.Context, account string, client *workable.Client) error {
				if *workplace != "" && !slices.Contains([]string{"on_site", "hybrid", "remote"}, *workplace) {
					return fmt.Errorf("--workplace must be on_site, hybrid, or remote, got %q", *workplace)
				}
				if *remote != "" && *remote != "true" && *remote != "false" {
					return fmt.Errorf("--remote must be true or false, got %q", *remote)
				}
				if *department < 0 {
					return fmt.Errorf("--department must be a positive facet id, got %d", *department)
				}
				opt := func(s string) workable.OptString { return workable.OptString{Value: s, Set: s != ""} }
				req := workable.SearchRequest{Query: opt(*keyword), Token: opt(*token)}
				if *country != "" || *region != "" || *city != "" {
					req.Location = []workable.LocationFilter{{
						Country: opt(*country),
						Region:  opt(*region),
						City:    opt(*city),
					}}
				}
				if *department > 0 {
					req.Department = []int{*department}
				}
				if *workplace != "" {
					req.Workplace = []workable.SearchRequestWorkplaceItem{workable.SearchRequestWorkplaceItem(*workplace)}
				}
				if *worktype != "" {
					req.Worktype = []string{*worktype}
				}
				if *remote != "" {
					req.Remote = []string{*remote}
				}
				res, err := client.SearchJobs(ctx, &req, workable.SearchJobsParams{Account: account})
				if err != nil {
					return err
				}
				page, ok := res.(*workable.SearchResponse)
				if !ok {
					return fmt.Errorf("company %q not found on Workable (account removed?)", account)
				}
				jobs := make([]jobSummaryJSON, len(page.Results))
				for i, j := range page.Results {
					jobs[i] = summarize(account, j)
				}
				if *format == "json" {
					return cli.PrintJSON(struct {
						Total     int              `json:"total"`
						Jobs      []jobSummaryJSON `json:"jobs"`
						NextToken string           `json:"nextToken,omitempty"`
					}{page.Total, jobs, page.NextPage.Value})
				}
				fmt.Printf("Workable Jobs Report (company: %s)\nFound %d jobs; showing %d\n\n", account, page.Total, len(jobs))
				for i, s := range jobs {
					fmt.Printf("%d. %s\n", i+1, s.Title)
					printOpt("Location", s.Location, "Workplace", s.Workplace, "Department", s.Department, "Posted", s.PostedAt)
					fmt.Printf("Shortcode: %s\nURL: %s\n\n", s.Shortcode, s.URL)
				}
				if v, ok := page.NextPage.Get(); ok {
					fmt.Printf("Next page: --token %s\n", v)
				}
				return nil
			})
		})

	// The get subcommand fetches one job in full via the v2 detail endpoint, which — unlike
	// search — 404s for an unknown shortcode.
	cli.Sub(root, "get", "workable --company COMPANY get --shortcode SHORTCODE [--format text|json]",
		"print one job in full (description, requirements, benefits, public URL)",
		func(fs *ff.FlagSet) func(context.Context, []string) error {
			shortcode := fs.StringLong("shortcode", "", "job shortcode from a search result")
			return withClient("get", func(ctx context.Context, account string, client *workable.Client) error {
				if *shortcode == "" {
					return errors.New("--shortcode is required (take it from a search result's Shortcode)")
				}
				res, err := client.GetJob(ctx, workable.GetJobParams{Account: account, Shortcode: *shortcode})
				if err != nil {
					return err
				}
				switch d := res.(type) {
				case *workable.JobDetail:
					return printDetail(account, d, *format)
				case *workable.NotFound:
					return fmt.Errorf("job %q not found for company %q", *shortcode, account)
				default:
					return fmt.Errorf("unexpected response type %T", res)
				}
			})
		})

	// The filters subcommand dumps the account's facets — most usefully the numeric
	// department ids that search's --department flag requires.
	cli.Sub(root, "filters", "workable --company COMPANY filters [--format text|json]",
		"list a company's search facets (locations, department ids, worktypes, workplaces)",
		func(_ *ff.FlagSet) func(context.Context, []string) error {
			return withClient("filters", func(ctx context.Context, account string, client *workable.Client) error {
				res, err := client.ListJobFilters(ctx, workable.ListJobFiltersParams{Account: account})
				if err != nil {
					return err
				}
				facets, ok := res.(*workable.FiltersResponse)
				if !ok {
					return fmt.Errorf("company %q not found on Workable (account removed?)", account)
				}
				if *format == "json" {
					return cli.PrintJSON(facets)
				}
				fmt.Printf("Facets (company: %s)\n\nDepartments:\n", account)
				for _, d := range facets.Departments {
					fmt.Printf("  %d  %s (%d jobs)\n", d.ID, d.Name, d.Count.Value)
				}
				fmt.Println("Locations:")
				for _, l := range facets.Locations {
					// display is account-inconsistent (see openapi.yaml); rebuild it
					// from the structured fields.
					label := l.Display.Or("")
					if label == "" {
						label = strings.Join(slices.DeleteFunc([]string{
							l.Country.Or(""),
							l.Region.Or(""),
							l.City.Or(""),
						}, func(s string) bool { return s == "" }), ", ")
					}
					fmt.Printf("  %s\n", label)
				}
				fmt.Printf("Worktypes: %s\nWorkplaces: %s\n", strings.Join(facets.Worktypes, ", "), strings.Join(facets.Workplaces, ", "))
				return nil
			})
		})

	os.Exit(cli.Run(root, "companies, search, get, or filters"))
}

type jobSummaryJSON struct {
	Shortcode  string `json:"shortcode"`
	Title      string `json:"title"`
	Location   string `json:"location,omitempty"`
	Department string `json:"department,omitempty"`
	Workplace  string `json:"workplace,omitempty"`
	PostedAt   string `json:"postedAt,omitempty"`
	URL        string `json:"url"`
}

// jobURL builds the human-clickable posting page; no API response field
// carries it.
func jobURL(account, shortcode string) string {
	return fmt.Sprintf("https://apply.workable.com/%s/j/%s/", account, shortcode)
}

func formatLocation(loc workable.Location) string {
	if d, ok := loc.Display.Get(); ok && d != "" {
		return d
	}
	return strings.Join(slices.DeleteFunc([]string{
		loc.City.Or(""),
		loc.Region.Or(""),
		loc.Country.Or(""),
	}, func(s string) bool { return s == "" }), ", ")
}

func parseDate(opt workable.OptString) string {
	v, ok := opt.Get()
	if !ok {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		return t.UTC().Format("2006-01-02")
	}
	return v
}

func summarize(account string, j workable.JobSummary) jobSummaryJSON {
	s := jobSummaryJSON{
		Shortcode:  j.Shortcode,
		Title:      j.Title,
		Workplace:  string(j.Workplace.Value),
		Department: strings.Join(j.Department, ", "),
		PostedAt:   parseDate(j.Published),
		URL:        jobURL(account, j.Shortcode),
	}
	if loc, ok := j.Location.Get(); ok {
		s.Location = formatLocation(loc)
	}
	return s
}

// printDetail renders one full job. JSON mode encodes the generated
// JobDetail as-is — detail is for seeing the whole record.
func printDetail(account string, d *workable.JobDetail, format string) error {
	if format == "json" {
		return cli.PrintJSON(d)
	}
	fmt.Println(d.Title)
	var companyName, locStr string
	if c, ok := workable.CompaniesByAccount[account]; ok {
		companyName = c.Name
	}
	if loc, ok := d.Location.Get(); ok {
		locStr = formatLocation(loc)
	}
	printOpt("Company", companyName, "Location", locStr, "Workplace", string(d.Workplace.Value), "Posted", parseDate(d.Published))
	fmt.Printf("URL: %s\n", jobURL(account, d.Shortcode))
	for _, sec := range []struct {
		title string
		opt   workable.OptString
	}{
		{"Description", d.Description}, {"Requirements", d.Requirements}, {"Benefits", d.Benefits},
	} {
		if html, ok := sec.opt.Get(); ok && html != "" {
			fmt.Printf("\n%s:\n%s\n", sec.title, cli.HTMLToText(html))
		}
	}
	return nil
}

func printOpt(kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Printf("%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}
