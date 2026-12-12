package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/ashby"
)

// ashbyCareersURLRE matches Ashby board URLs and captures the organization
// slug (first path segment; URL-decoded — org names may contain spaces).
//
// Examples (hostname + escaped path):
//   - jobs.ashbyhq.com/acme
//   - jobs.ashbyhq.com/Acme%20Inc
//   - jobs.ashbyhq.com/acme/application/job-id
var ashbyCareersURLRE = regexp.MustCompile(`(?i)^jobs\.ashbyhq\.com/(?P<slug>[^/]+)`)

// AshbyAdapter serves Ashby-hosted companies. Ashby's public API is a
// single full-board endpoint — no server-side search and no per-job
// endpoint (returns 401) — so Search filters the dump via searchDump and
// Detail scans the same dump. When the process-local dump cache is enabled,
// Search/Filters/Detail for one board share a single upstream fetch.
type AshbyAdapter struct {
	dumpAdapter
	client *ashby.Client
}

func NewAshbyAdapter(baseURL string, hc *http.Client, dumpCache *DumpCache) (*AshbyAdapter, error) {
	c, err := ashby.NewClient(baseURL, ashby.WithClient(hc))
	if err != nil {
		return nil, err
	}
	a := &AshbyAdapter{client: c}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("ashby", ashby.Companies, ashby.CompaniesByBoard,
		func(c ashby.Company) string { return c.Board },
		func(c ashby.Company) string { return c.Name },
		ashby.Company.CareersURL, true, matchURLSlug(ashbyCareersURLRE, false)), dumpCache, nil, a.fetchDump)
	a.detailCompany = func(slug string) string {
		return cmp.Or(ashby.CompaniesByBoard[strings.ToLower(slug)].Name, slug)
	}
	a.useAllLocations = true
	return a, nil
}

func (a *AshbyAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	res, err := a.client.GetJobBoard(ctx, ashby.GetJobBoardParams{JobBoardName: slug})
	if err != nil {
		return nil, fmt.Errorf("ashby: fetch board %q: %w", slug, err)
	}
	board, ok := res.(*ashby.JobBoardResponse)
	if !ok {
		if _, nf := res.(*ashby.GetJobBoardNotFound); nf {
			return nil, errNotFoundUpstream("ashby", "board", slug)
		}
		return nil, fmt.Errorf("ashby: unexpected response type %T", res)
	}
	jobs := make([]dumpJob, 0, len(board.Jobs))
	for _, j := range board.Jobs {
		if !j.IsListed.Value {
			continue
		}
		fields := make(map[string][]string)
		setField(fields, "department", j.Department.Value)
		setField(fields, "team", j.Team.Value)
		setField(fields, "employmentType", string(j.EmploymentType.Value))
		// Real boards send null for workplaceType/isRemote (see provider
		// fixture board_nulls_rsp.json); treat null as unspecified.
		if wt, ok := j.WorkplaceType.Get(); ok {
			setField(fields, "workplaceType", string(wt))
		}
		parts := append([]string{j.Location.Value}, mapSlice(j.SecondaryLocations, func(s ashby.SecondaryLocation) string {
			return s.Location.Value
		})...)
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    j.ID.Value,
				Title:    j.Title.Value,
				Location: j.Location.Value,
				PostedAt: ashbyPostedAt(j.PublishedAt),
				URL:      j.JobUrl.Value,
			},
			sortKey:     j.PublishedAt.Value,
			orgUnit:     j.Department.Value + " " + j.Team.Value,
			description: j.DescriptionPlain.Value,
			locations:   strings.Join(parts, "; "),
			fields:      fields,
			isRemote:    j.IsRemote.Or(false),
		})
	}
	return jobs, nil
}

// ashbyPostedAt guards against a present-but-null publishedAt: NilDateTime's
// zero Value would otherwise format as a fake date instead of the true
// "unknown" state.
func ashbyPostedAt(t ashby.NilDateTime) string { return isoDate(t.Or(time.Time{})) }
