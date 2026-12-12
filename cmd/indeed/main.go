// Command indeed searches Indeed and optionally fetches posting details.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/provider/indeed"
)

func main() { os.Exit(run()) }

// run issues a single JobsRequest built entirely from flags, then optionally
// fetches full JobDetail for the first -fetch-details results (default 0,
// i.e. none) via a second call per job.
func run() int {
	fs := ff.NewFlagSet("indeed")
	choices := slices.Sorted(maps.Keys(indeed.JobTypeIDs))
	apiURL := fs.StringLong("api-url", "https://apis.indeed.com/graphql", "Indeed GraphQL API URL")
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	keywords := fs.StringLong("keywords", "", "free-text search query")
	location := fs.StringLong("location", "", "free-text location, e.g. 'Taipei'")
	country := fs.StringLong("country", indeed.DefaultCountryName, "country name")
	radius := fs.IntLong("radius", 25, "search radius in miles")
	limit := fs.IntLong("limit", 25, "results per page, max 100")
	cursor := fs.StringLong("cursor", "", "pagination cursor")
	hoursOld := fs.IntLong("hours-old", 0, "only jobs posted within this many hours")
	jobType := fs.StringEnumLong("job-type", "Job type, one of: "+strings.Join(choices, " | "), append([]string{""}, choices...)...)
	remote := fs.BoolLong("remote", "only remote jobs")
	easyApply := fs.BoolLong("easy-apply", "only Easy Apply jobs")
	fetchDetail := fs.IntLong("fetch-details", 0, "fetch full JobDetail for this many results")
	if err := ff.Parse(fs, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Flags(fs))
		if errors.Is(err, ff.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "err:", err)
		return 1
	}

	req := &indeed.JobsRequest{
		Keywords:    *keywords,
		Location:    *location,
		Country:     *country,
		RadiusMiles: radius,
		Limit:       *limit,
		Cursor:      *cursor,
		HoursOld:    *hoursOld,
		Remote:      *remote,
		EasyApply:   *easyApply,
		JobType:     indeed.JobTypeIDs[*jobType],
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	client := indeed.NewClient(*apiURL, nil)
	search, err := client.Jobs(ctx, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	details := map[string]*indeed.JobDetail{}
	for _, job := range search.Jobs[:max(0, min(*fetchDetail, len(search.Jobs)))] {
		if d, err := client.JobDetail(ctx, *country, job.Key); err != nil {
			fmt.Fprintf(os.Stderr, "job detail %s: %v\n", job.Key, err)
		} else {
			details[job.Key] = d
		}
	}
	writeReport(os.Stdout, *keywords, search, details)
	return 0
}

func writeOpt(w io.Writer, kvs ...string) {
	for i := 0; i < len(kvs); i += 2 {
		if kvs[i+1] != "" {
			fmt.Fprintf(w, "%s: %s\n", kvs[i], kvs[i+1])
		}
	}
}

func writeReport(w io.Writer, keywords string, search *indeed.JobsResponse, details map[string]*indeed.JobDetail) {
	fmt.Fprintf(w, "Indeed Jobs Report\nKeywords: %s\nFound %d jobs\n", keywords, len(search.Jobs))
	writeOpt(w, "Next cursor", search.NextCursor)
	fmt.Fprintln(w)
	for i, job := range search.Jobs {
		fmt.Fprintf(w, "%d. [%s] %s\nURL: %s\n", i+1, job.Key, job.Title, job.JobURL)
		writeOpt(w, "Company", job.Company, "Location", job.Location, "Posted", job.PostedDate)
		if len(job.JobTypes) > 0 {
			fmt.Fprintf(w, "Job types: %v\n", job.JobTypes)
		}
		if job.Compensation != nil {
			fmt.Fprintf(w, "Compensation: %s\n", formatCompensation(job.Compensation))
		}
		if d := details[job.Key]; d != nil {
			writeOpt(w, "Source", d.Source, "Date indexed", d.DateIndexed, "Industry", d.CompanyIndustry,
				"Company size", d.CompanyEmployees, "Company revenue", d.CompanyRevenue)
			if len(d.CompanyAddresses) > 0 {
				fmt.Fprintf(w, "Company addresses: %v\n", d.CompanyAddresses)
			}
			writeOpt(w, "Company CEO", d.CompanyCEO, "Detailed salary", d.DetailedSalary,
				"Work schedule", d.WorkSchedule, "Apply URL", d.ApplyURL, "Description", d.Description)
		}
		fmt.Fprintln(w)
	}
}

// formatCompensation renders one-sided and exact salaries without a
// spurious zero bound (e.g. AtLeast → ">= 20", AtMost → "<= 30", Exactly
// a single number, Range as "min-max").
func formatCompensation(c *indeed.Compensation) string {
	var amount string
	switch {
	case c.MinAmount != 0 && c.MaxAmount != 0 && c.MinAmount == c.MaxAmount:
		amount = fmt.Sprintf("%g", c.MinAmount)
	case c.MinAmount != 0 && c.MaxAmount != 0:
		amount = fmt.Sprintf("%g-%g", c.MinAmount, c.MaxAmount)
	case c.MinAmount != 0:
		amount = fmt.Sprintf(">= %g", c.MinAmount)
	case c.MaxAmount != 0:
		amount = fmt.Sprintf("<= %g", c.MaxAmount)
	default:
		amount = "undisclosed"
	}
	return fmt.Sprintf("%s %s (%s)", amount, c.Currency, c.Interval)
}
