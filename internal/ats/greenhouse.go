package ats

import (
	"cmp"
	"context"
	"fmt"
	"html"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/greenhouse"
)

// greenhouseCareersURLRE matches Greenhouse board URLs and captures the
// board token (first path segment), including EU data-residency hosts.
//
// Examples (hostname + escaped path):
//   - job-boards.greenhouse.io/acme
//   - boards.greenhouse.io/acme/jobs/123
//   - job-boards.eu.greenhouse.io/acme
var greenhouseCareersURLRE = regexp.MustCompile(`(?i)^(?:job-boards|boards)(?:\.eu)?\.greenhouse\.io/(?P<slug>[^/]+)`)

// GreenhouseAdapter serves Greenhouse-hosted companies. The Job Board API
// has no server-side search, so Search fetches the whole board — with
// content=true, since JD text and department/office dimensions only exist
// on the content variant — and filters it via searchDump. Detail uses the
// per-job endpoint, one light request.
type GreenhouseAdapter struct {
	dumpAdapter
	client *greenhouse.Client
}

func NewGreenhouseAdapter(baseURL string, hc *http.Client, dumpCache *DumpCache) (*GreenhouseAdapter, error) {
	c, err := greenhouse.NewClient(baseURL, greenhouse.WithClient(hc))
	if err != nil {
		return nil, err
	}
	a := &GreenhouseAdapter{client: c}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("greenhouse", greenhouse.Companies, greenhouse.CompaniesByBoardToken,
		func(c greenhouse.Company) string { return c.BoardToken },
		func(c greenhouse.Company) string { return c.Name },
		greenhouse.Company.CareersURL, true, matchURLSlug(greenhouseCareersURLRE, false)), dumpCache, nil, a.fetchDump)
	return a, nil
}

func (a *GreenhouseAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	// A malformed job id gets the same teaching error as an unknown one: the
	// LLM's fix is the same either way.
	id, err := strconv.Atoi(jobID)
	if err != nil {
		return nil, errJobNotFound("greenhouse", slug, jobID)
	}
	res, err := a.client.GetJob(ctx, greenhouse.GetJobParams{BoardToken: slug, JobID: id})
	if err != nil {
		return nil, fmt.Errorf("greenhouse: fetch job %q for %q: %w", jobID, slug, err)
	}
	switch r := res.(type) {
	case *greenhouse.JobDetail:
		return &JobDetail{
			JobID:       jobID,
			Title:       r.Title.Value,
			Company:     cmp.Or(greenhouse.CompaniesByBoardToken[strings.ToLower(slug)].Name, slug),
			Location:    r.Location.Value.Name.Value,
			PostedAt:    isoDate(r.FirstPublished.Or(time.Time{})),
			URL:         r.AbsoluteURL.Value.String(),
			Description: htmlToText(html.UnescapeString(r.Content.Value)),
		}, nil
	case *greenhouse.GetJobNotFound:
		return nil, errJobNotFound("greenhouse", slug, jobID)
	default:
		return nil, fmt.Errorf("greenhouse: unexpected response type %T", res)
	}
}

func (a *GreenhouseAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	res, err := a.client.ListJobs(ctx, greenhouse.ListJobsParams{BoardToken: slug, Content: greenhouse.NewOptBool(true)})
	if err != nil {
		return nil, fmt.Errorf("greenhouse: list jobs for %q: %w", slug, err)
	}
	list, ok := res.(*greenhouse.JobListResponse)
	if !ok {
		if _, nf := res.(*greenhouse.ListJobsNotFound); nf {
			return nil, errNotFoundUpstream("greenhouse", "board", slug)
		}
		return nil, fmt.Errorf("greenhouse: unexpected response type %T", res)
	}
	jobs := make([]dumpJob, 0, len(list.Jobs))
	for _, j := range list.Jobs {
		var depts, offices []string
		for _, d := range j.Departments {
			depts = appendDistinct(depts, d.Name.Value)
		}
		for _, o := range j.Offices {
			offices = appendDistinct(offices, o.Name.Value)
		}
		// A job can sit in several departments/offices; keep them all so
		// filters match secondary values and get_filters lists them.
		fields := make(map[string][]string)
		setField(fields, "department", depts...)
		setField(fields, "office", offices...)
		loc := j.Location.Value.Name.Value
		// isRemote stays false: Greenhouse has no remote field, and
		// matchLocation's "remote" query already falls back to
		// substring-matching the locations text (documented
		// best-effort in the unified-search spec).
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    strconv.Itoa(j.ID.Value),
				Title:    j.Title.Value,
				Location: loc,
				PostedAt: isoDate(j.FirstPublished.Or(time.Time{})),
				URL:      j.AbsoluteURL.Value.String(),
			},
			sortKey: j.FirstPublished.Value,
			orgUnit: strings.Join(depts, " "),
			// The content field is HTML that Greenhouse additionally entity-encodes.
			description: htmlToText(html.UnescapeString(j.Content.Value)),
			locations:   strings.Join(append([]string{loc}, offices...), "; "),
			fields:      fields,
		})
	}
	return jobs, nil
}
