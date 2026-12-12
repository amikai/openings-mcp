// Command google searches Google Careers and fetches full posting details.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	google "github.com/amikai/openings-mcp/internal/provider/google"
)

func main() { os.Exit(run()) }

// run issues a single JobsRequest built entirely from flags, then fetches
// JobDetail for the first ten jobs the search returned.
func run() int {
	fs := ff.NewFlagSet("google")
	enumFlag := func(name, base string, choices ...string) *string {
		return fs.StringEnumLong(name, base+", one of: "+strings.Join(choices, " | "), append([]string{""}, choices...)...)
	}
	baseURL := fs.StringLong("base-url", "https://www.google.com/about/careers/applications", "Google Careers site base URL")
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	var f searchFlags
	fs.StringVar(&f.query, 0, "query", "", "free-text search query")
	fs.StringVar(&f.location, 0, "location", "", "location filter (city, region, or country)")
	fs.BoolVar(&f.hasRemote, 0, "has-remote", "only jobs marked Remote eligible")
	// Enum values mirror openapi.yaml's searchJobs parameters. The site silently
	// ignores unrecognized values, so the flags reject them up front.
	targetLevel := enumFlag("target-level", "Experience level", "EARLY", "MID", "ADVANCED", "INTERN_AND_APPRENTICE", "DIRECTOR_PLUS")
	fs.StringVar(&f.skills, 0, "skills", "", "free-text skills and qualifications filter")
	degree := enumFlag("degree", "Minimum education level", "PURSUING_DEGREE", "ASSOCIATE", "BACHELORS", "MASTERS", "PHD")
	employmentType := enumFlag("employment-type", "Job type", "FULL_TIME", "PART_TIME", "TEMPORARY", "INTERN")
	company := enumFlag("company", "Organization", "DeepMind", "GFiber", "Google", "Verily Life Sciences", "Waymo", "Wing", "YouTube")
	sortBy := enumFlag("sort-by", "Sort order", "relevance", "date")
	fs.IntVar(&f.page, 0, "page", 1, "1-based page number; 20 results per page")

	if err := ff.Parse(fs, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Flags(fs))
		if errors.Is(err, ff.ErrHelp) {
			return 0
		}
		fmt.Fprintln(os.Stderr, "err:", err)
		return 1
	}
	f.targetLevel, f.degree, f.employmentType, f.company, f.sortBy = *targetLevel, *degree, *employmentType, *company, *sortBy

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	client := google.NewClient(*baseURL, nil)
	search, err := client.Jobs(ctx, buildJobsRequest(f))
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	jobs := jobsForDetail(search.Jobs)
	details := make(map[string]*google.JobDetailResponse, len(jobs))
	for _, job := range jobs {
		if details[job.ID], err = client.JobDetail(ctx, job.ID); err != nil {
			fmt.Fprintf(os.Stderr, "job detail %s: %v\n", job.ID, err)
			return 1
		}
	}
	writeReport(os.Stdout, reportData{f.query, *baseURL, search, jobs, details})
	return 0
}

type searchFlags struct {
	query, location, targetLevel, skills, degree, employmentType, company, sortBy string
	hasRemote                                                                     bool
	page                                                                          int
}

func buildJobsRequest(f searchFlags) *google.JobsRequest {
	req := &google.JobsRequest{
		Query:     f.query,
		HasRemote: f.hasRemote,
		Skills:    f.skills,
		SortBy:    f.sortBy,
		Page:      f.page,
	}
	for dst, val := range map[*[]string]string{
		&req.Locations:      f.location,
		&req.TargetLevels:   f.targetLevel,
		&req.Degrees:        f.degree,
		&req.EmploymentType: f.employmentType,
		&req.Companies:      f.company,
	} {
		if val != "" {
			*dst = []string{val}
		}
	}
	return req
}

func jobsForDetail(jobs []google.Job) []google.Job { return jobs[:min(10, len(jobs))] }

// reportData carries the data writeReport renders.
type reportData struct {
	query, baseURL string
	search         *google.JobsResponse
	jobs           []google.Job
	details        map[string]*google.JobDetailResponse
}

func writeReport(w io.Writer, d reportData) {
	fmt.Fprintf(w, "Google Jobs Report\nQuery: %s\nFound %d jobs; showing %d\n\n", d.query, len(d.search.Jobs), len(d.jobs))
	writeOpt := func(kvs ...string) {
		for i := 0; i < len(kvs); i += 2 {
			if kvs[i+1] != "" {
				fmt.Fprintf(w, "%s: %s\n", kvs[i], kvs[i+1])
			}
		}
	}
	for i, job := range d.jobs {
		fmt.Fprintf(w, "%d. [%s] %s\nURL: %s/jobs/results/%s\n", i+1, job.ID, job.Title, d.baseURL, job.ID)
		writeOpt("Company", job.Company, "Location", job.Location)
		if job.Remote {
			fmt.Fprintln(w, "Remote eligible")
		}
		if det := d.details[job.ID]; det != nil {
			writeOpt("About", det.About, "Qualifications", det.Qualifications, "Responsibilities", det.Responsibilities)
		}
		fmt.Fprintln(w)
	}
}
