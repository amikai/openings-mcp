package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/rippling"
)

// ripplingCareersURLRE matches Rippling board URLs and captures the board
// slug (first path segment).
//
// Examples (hostname + escaped path):
//   - ats.rippling.com/pythian/jobs
//   - ats.rippling.com/boom-supersonic/jobs/144f31c4-...
var ripplingCareersURLRE = regexp.MustCompile(`(?i)^ats\.rippling\.com/(?P<slug>[^/]+)`)

// RipplingAdapter serves Rippling-hosted companies. The Job Board API has
// no server-side search, so Search fetches the whole board and filters it
// via searchDump. The list carries no JD text and no timestamps, so query
// matching covers titles and departments only, and ordering falls back to
// job id. Detail uses the per-job endpoint, one light request.
type RipplingAdapter struct {
	dumpAdapter
	client *rippling.Client
}

func NewRipplingAdapter(baseURL string, hc *http.Client, dumpCache *DumpCache) (*RipplingAdapter, error) {
	c, err := rippling.NewClient(baseURL, rippling.WithClient(hc))
	if err != nil {
		return nil, err
	}
	a := &RipplingAdapter{client: c}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("rippling", rippling.Companies, rippling.CompaniesByBoardSlug,
		func(c rippling.Company) string { return c.BoardSlug },
		func(c rippling.Company) string { return c.Name },
		rippling.Company.CareersURL, true,
		// ParseCareersURL recognizes Rippling-hosted board URLs; the first path
		// segment is the board slug. Rippling mints lowercase slugs and its API is
		// case-sensitive, so the captured segment is lowercased before use.
		matchURLSlug(ripplingCareersURLRE, true)), dumpCache, nil, a.fetchDump)
	return a, nil
}

func (a *RipplingAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	res, err := a.client.GetJob(ctx, rippling.GetJobParams{BoardSlug: slug, JobUUID: jobID})
	if err != nil {
		return nil, fmt.Errorf("rippling: fetch job %q for %q: %w", jobID, slug, err)
	}
	switch r := res.(type) {
	case *rippling.JobDetail:
		return &JobDetail{
			JobID: jobID,
			Title: r.Name.Value,
			// The detail's own companyName is authoritative; the roster
			// name only covers boards the API leaves it empty for.
			Company:     cmp.Or(r.CompanyName.Value, rippling.CompaniesByBoardSlug[strings.ToLower(slug)].Name, slug),
			Location:    strings.Join(r.WorkLocations, "; "),
			PostedAt:    isoDate(r.CreatedOn.Or(time.Time{})),
			URL:         r.URL.Value.String(),
			Description: htmlToText(joinNonEmpty("\n\n", r.Description.Value.Company.Value, r.Description.Value.Role.Value)),
		}, nil
	case *rippling.JobNotFoundError:
		return nil, errJobNotFound("rippling", slug, jobID)
	default:
		return nil, fmt.Errorf("rippling: unexpected response type %T", res)
	}
}

func (a *RipplingAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	res, err := a.client.ListJobs(ctx, rippling.ListJobsParams{BoardSlug: slug})
	if err != nil {
		return nil, fmt.Errorf("rippling: list jobs for %q: %w", slug, err)
	}
	okJSON, ok := res.(*rippling.ListJobsOKApplicationJSON)
	if !ok {
		if _, nf := res.(*rippling.BoardNotFoundError); nf {
			return nil, errNotFoundUpstream("rippling", "board", slug)
		}
		return nil, fmt.Errorf("rippling: unexpected response type %T", res)
	}
	entries := []rippling.JobListEntry(*okJSON)
	byID := make(map[string]int, len(entries))
	jobs := make([]dumpJob, 0, len(entries))
	for _, e := range entries {
		loc := e.WorkLocation.Value.Label.Value
		if i, seen := byID[e.UUID.Value]; seen {
			// Duplicate row for a job already seen: merge its location.
			if loc != "" {
				jobs[i].locations += "; " + loc
				jobs[i].summary.Location = jobs[i].locations
			}
			continue
		}
		byID[e.UUID.Value] = len(jobs)
		fields := make(map[string][]string)
		dept := e.Department.Value.Label.Value
		setField(fields, "department", dept)
		// PostedAt and sortKey stay empty: the list carries no timestamps, and
		// detail-fetching every job would turn one dump call into N. searchDump's
		// ordering falls back to job id, which is still deterministic. isRemote stays
		// false: Rippling has no remote flag, and matchLocation's "remote" query
		// already falls back to substring-matching the locations text (e.g. "Remote
		// (United States)").
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    e.UUID.Value,
				Title:    e.Name.Value,
				Location: loc,
				URL:      e.URL.Value.String(),
			},
			orgUnit:   dept,
			locations: loc,
			fields:    fields,
		})
	}
	return jobs, nil
}
