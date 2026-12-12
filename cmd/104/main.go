package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/peterbourgon/ff/v4"
	"github.com/peterbourgon/ff/v4/ffhelp"

	"github.com/amikai/openings-mcp/internal/provider/job104"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// run issues a single SearchJobs request built entirely from flags, then
// fetches GetJobDetail for every job the search returned.
func run() error {
	fs := ff.NewFlagSet("104")
	var f searchFlags
	timeout := fs.DurationLong("timeout", 60*time.Second, "request timeout")
	fs.StringVar(&f.keyword, 0, "keyword", "", "free-text keyword search")
	enumFlag(fs, &f.area, "area", "Area", job104.AreaIDs)
	enumFlag(fs, &f.ro, "ro", "Job type", job104.RoIDs)
	enumFlag(fs, &f.order, "order", "Sort order", job104.OrderIDs)
	fs.IntVar(&f.page, 0, "page", 0, "1-based page number (0 = unset, server default)")
	setFlag(fs, &f.edu, "edu", "Education (repeatable)", job104.EduIDs)
	enumFlag(fs, &f.remoteWork, "remote-work", "Remote work", job104.RemoteWorkIDs)
	setFlag(fs, &f.s9, "s9", "Shift type (repeatable)", job104.S9IDs)
	setFlag(fs, &f.jobexp, "jobexp", "Years of experience (repeatable)", job104.JobExpIDs)

	if err := ff.Parse(fs, os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, ffhelp.Flags(fs))
		if errors.Is(err, ff.ErrHelp) {
			return nil
		}
		return fmt.Errorf("err: %w", err)
	}
	params, err := buildSearchParams(f)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	client, err := job104.NewClient("https://www.104.com.tw", job104.WithClient(&http.Client{Transport: job104.BrowserTransport{}}))
	if err != nil {
		return err
	}
	search, err := client.SearchJobs(ctx, params)
	if err != nil {
		return err
	}
	p := search.Metadata.Pagination
	fmt.Printf("104 Jobs Report\nFound %d jobs (page %d/%d); showing %d\n\n", p.Total.Value, p.CurrentPage.Value, p.LastPage.Value, len(search.Data))
	for i, job := range search.Data {
		code := job104.JobCodeFromURL(job.Link.Job)
		fmt.Printf("%d. [%s] %s\nCompany: %s\n", i+1, code, job.JobName.Value, job.CustName.Value)
		if job.JobAddrNoDesc.Value != "" {
			fmt.Printf("Location: %s\n", job.JobAddrNoDesc.Value)
		}
		// ro/remoteWork are soft filters server-side — the true match count
		// is search.Metadata.Pagination.Total, but individual entries here
		// can fail to match what was asked for. Surface the raw values so
		// that's visible instead of silently assumed.
		fmt.Printf("jobRo=%d remoteWorkType=%d\n", job.JobRo.Value, job.RemoteWorkType.Value)
		if code != "" {
			if detail, err := client.GetJobDetail(ctx, job104.GetJobDetailParams{JobCode: code}); err != nil {
				fmt.Fprintf(os.Stderr, "job detail %s: %v\n", code, err)
			} else {
				writeDetail(os.Stdout, detail)
			}
		}
		fmt.Println()
	}
	return nil
}

type searchFlags struct {
	keyword, area, ro, order, remoteWork string
	edu, s9, jobexp                      []string
	page                                 int
}

// buildSearchParams resolves each flag's human label to its job104 request
// value via the lookup tables above. Labels are already validated against
// the flag's enum at parse time. An empty label (flag not set) leaves that
// field unset (unfiltered); page 0 leaves Page unset.
func buildSearchParams(f searchFlags) (job104.SearchJobsParams, error) {
	p := job104.SearchJobsParams{
		Area:       optLookup(f.area, job104.AreaIDs, job104.NewOptSearchJobsArea),
		Ro:         optLookup(f.ro, job104.RoIDs, job104.NewOptSearchJobsRo),
		Order:      optLookup(f.order, job104.OrderIDs, job104.NewOptSearchJobsOrder),
		RemoteWork: optLookup(f.remoteWork, job104.RemoteWorkIDs, job104.NewOptSearchJobsRemoteWork),
	}
	if f.keyword != "" {
		p.Keyword = job104.NewOptString(f.keyword)
	}
	if f.page != 0 {
		p.Page = job104.NewOptInt(f.page)
	}
	var err error
	setList(&p.Edu, job104.EduIDs, f.edu, "--edu", &err)
	setList(&p.S9, job104.S9IDs, f.s9, "--s9", &err)
	setList(&p.Jobexp, job104.JobExpIDs, f.jobexp, "--jobexp", &err)
	return p, err
}

func optLookup[T, O any](key string, table map[string]T, wrap func(T) O) O {
	if key == "" {
		var zero O
		return zero
	}
	return wrap(table[key])
}

func setList[T any](dst *[]T, table map[string]T, values []string, flag string, errp *error) {
	if *errp != nil || len(values) == 0 {
		return
	}
	out := make([]T, 0, len(values))
	for _, v := range values {
		item, ok := table[v]
		if !ok {
			*errp = fmt.Errorf("%s: unknown value %q (see job104 label tables)", flag, v)
			return
		}
		out = append(out, item)
	}
	*dst = out
}

func writeDetail(w io.Writer, detail *job104.JobDetailResponse) {
	d, jd := detail.Data, detail.Data.JobDetail
	if jd.Salary.Set {
		fmt.Fprintf(w, "Salary: %s\n", jd.Salary.Value)
	}
	if d.Condition.WorkExp.Set || d.Condition.Edu.Set {
		fmt.Fprintf(w, "Experience: %s | Education: %s\n", d.Condition.WorkExp.Value, d.Condition.Edu.Value)
	}
	if jd.JobDescription.Set && jd.JobDescription.Value != "" {
		fmt.Fprintf(w, "Description:\n%s\n", strings.TrimSpace(jd.JobDescription.Value))
	}
}

func enumFlag[T any](fs *ff.FlagSet, p *string, name, desc string, table map[string]T) {
	cs := slices.Sorted(maps.Keys(table))
	// Prefix "" so unset stays valid under ffval.Enum.
	fs.StringEnumVar(p, 0, name, fmt.Sprintf("%s, one of: %s", desc, strings.Join(cs, " | ")), append([]string{""}, cs...)...)
}

func setFlag[T any](fs *ff.FlagSet, p *[]string, name, desc string, table map[string]T) {
	cs := slices.Sorted(maps.Keys(table))
	fs.StringSetVar(p, 0, name, fmt.Sprintf("%s, one of: %s", desc, strings.Join(cs, " | ")))
}
