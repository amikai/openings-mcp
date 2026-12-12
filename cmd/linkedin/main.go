package main

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/provider/linkedin"
)

func main() { os.Exit(run()) }

// run issues a single JobsRequest built entirely from flags. Job detail is
// fetched for at most -fetch-details jobs (default 0, i.e. none): LinkedIn's
// jobs/view/{id} endpoint is the most block-prone of the two, commonly
// 999-authwalling a cold request and rate-limiting a single IP after
// sustained use, so fetching every result's detail is opt-in, not default.
func run() int {
	fs := ff.NewFlagSet("linkedin")
	baseURL := fs.StringLong("base-url", "https://www.linkedin.com", "LinkedIn base URL")
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	keywords := fs.StringLong("keywords", "", "free-text search query")
	location := fs.StringLong("location", "", "location filter (LinkedIn searches globally)")
	workplaceType := fs.StringEnumLong("workplace-type", usageWithChoices("Workplace type", linkedin.WorkplaceTypeIDs),
		labels(linkedin.WorkplaceTypeIDs)...)
	jobType := fs.StringEnumLong("job-type", usageWithChoices("Job type", linkedin.JobTypeIDs), labels(linkedin.JobTypeIDs)...)
	companyIDs := fs.StringLong("company-ids", "", "comma-separated LinkedIn numeric company IDs")
	postedWithin := fs.DurationLong("posted-within", 0, "only jobs posted within this duration, e.g. 24h")
	start := fs.IntLong("start", linkedin.DefaultStart, "zero-based result offset for pagination")
	fetchDetails := fs.IntLong("fetch-details", 0, "fetch full JobDetail for this many results (0 = none)")
	if err := ff.Parse(fs, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Flags(fs))
		if errors.Is(err, ff.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "err:", err)
		return 1
	}

	req := &linkedin.JobsRequest{
		Keywords:            *keywords,
		Location:            *location,
		Start:               *start,
		WorkplaceType:       linkedin.WorkplaceTypeIDs[*workplaceType],
		JobType:             linkedin.JobTypeIDs[*jobType],
		PostedWithinSeconds: int(postedWithin.Seconds()),
	}
	for id := range strings.SplitSeq(*companyIDs, ",") {
		if id = strings.TrimSpace(id); id != "" {
			req.CompanyIDs = append(req.CompanyIDs, id)
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	client := linkedin.NewClient(*baseURL, nil)
	search, err := client.Jobs(ctx, req)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}

	details := make(map[string]*linkedin.JobDetailResponse)
	for _, job := range search.Jobs[:max(0, min(*fetchDetails, len(search.Jobs)))] {
		if d, err := client.JobDetail(ctx, job.ID); err != nil {
			fmt.Fprintf(os.Stderr, "job detail %s: %v\n", job.ID, err)
		} else {
			details[job.ID] = d
		}
	}

	fmt.Printf("LinkedIn Jobs Report\nKeywords: %s\nFound %d jobs\n\n", *keywords, len(search.Jobs))
	for i, job := range search.Jobs {
		fmt.Printf("%d. [%s] %s\nURL: %s/jobs/view/%s\n", i+1, job.ID, job.Title, *baseURL, job.ID)
		printKVs("Company", job.Company, "Location", job.Location, "Posted", job.PostedDate)
		if job.Remote {
			fmt.Println("Looks remote")
		}
		if d := details[job.ID]; d != nil {
			printKVs("Seniority level", d.SeniorityLevel, "Employment type", d.EmploymentType, "Industries",
				d.Industries, "Apply URL", d.ApplyURL, "Description", d.Description)
		}
		fmt.Println()
	}
	return 0
}

func printKVs(pairs ...string) {
	for i := 0; i < len(pairs); i += 2 {
		if pairs[i+1] != "" {
			fmt.Printf("%s: %s\n", pairs[i], pairs[i+1])
		}
	}
}

func labels(table map[string]string) []string {
	return append([]string{""}, slices.Sorted(maps.Keys(table))...)
}

func usageWithChoices(base string, table map[string]string) string {
	return fmt.Sprintf("%s, one of: %s", base, strings.Join(labels(table)[1:], " | "))
}
