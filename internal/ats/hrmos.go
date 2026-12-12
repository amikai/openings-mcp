package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/hrmos"
)

var (
	// hrmosRemoteMarkers are the substrings [hrmosIsRemote] checks the
	// sg-tag-location chip against (case-insensitive). Every tenant observed
	// yields false today — this documents a known gap rather than scanning
	// free JD prose, which this repo's soft-filter policy rejects.
	hrmosRemoteMarkers = []string{"リモート", "フルリモート", "在宅", "テレワーク", "remote"}

	// hrmosCareersURLRE matches hrmos.co tenant URLs and captures the slug: it
	// matches /pages/{slug}, /pages/{slug}/jobs, and /pages/{slug}/jobs/{id}
	// alike since only the prefix is anchored.
	//
	// Example (hostname + escaped path): hrmos.co/pages/moneyforward/jobs
	hrmosCareersURLRE = regexp.MustCompile(`(?i)^hrmos\.co/pages/(?P<slug>[^/]+)`)
)

// HrmosAdapter serves HRMOS 採用 (hrmos.co)-hosted companies. HRMOS has no
// server-side keyword search (?word=/?keyword=/?q= are byte-identical), so
// Search fetches a tenant's whole job dump and filters it via searchDump,
// the same shape as Lever and join.com.
type HrmosAdapter struct {
	dumpAdapter
	client *hrmos.Client
}

func NewHrmosAdapter(baseURL string, hc *http.Client, dumpCache *DumpCache) *HrmosAdapter {
	a := &HrmosAdapter{client: hrmos.NewClient(baseURL, hc)}
	meta := metaAdapter{
		name: "hrmos",
		roster: rosterInfos(hrmos.Companies,
			func(c hrmos.RosterCompany) string { return c.Slug },
			func(c hrmos.RosterCompany) string { return c.Name }),
		careers: func(slug string) (string, bool) {
			if u, ok := careersURL(hrmos.CompaniesBySlug, strings.ToLower(slug), hrmos.RosterCompany.CareersURL); ok {
				return u, true
			}
			if slug == "" {
				return "", false
			}
			return hrmos.RosterCompany{Slug: slug}.CareersURL(), true
		},
		// Any hrmos.co tenant URL is recognized, not just curated roster ones:
		// unlike join.com, a HRMOS slug is itself the identifier [Adapter.Search] and
		// [Adapter.Detail] need, so no companyId lookup gates it.
		parseURL: matchURLSlug(hrmosCareersURLRE, false),
	}
	a.dumpAdapter = newSimpleDumpAdapter(meta, dumpCache, nil, a.fetchDump)
	return a
}

func (a *HrmosAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	d, err := a.client.JobDetail(ctx, slug, jobID)
	if err != nil {
		if errors.Is(err, hrmos.ErrNotFound) {
			return nil, errJobNotFound("hrmos", slug, jobID)
		}
		return nil, fmt.Errorf("hrmos: fetch job %q for %q: %w", jobID, slug, err)
	}
	var parts []string
	for _, l := range d.Locations {
		parts = appendDistinct(parts, l.Region+l.Locality+l.Street)
	}
	return &JobDetail{
		JobID:       d.ID,
		Title:       d.Title,
		Company:     cmp.Or(hrmos.CompaniesBySlug[strings.ToLower(slug)].Name, d.Company),
		Location:    strings.Join(parts, "; "),
		PostedAt:    hrmosPostedAt(d.DatePosted),
		URL:         d.URL,
		Description: d.Description,
	}, nil
}

func (a *HrmosAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	resp, err := a.client.AllJobs(ctx, slug)
	if err != nil {
		if errors.Is(err, hrmos.ErrNotFound) {
			return nil, fmt.Errorf("hrmos: company %q not found", slug)
		}
		return nil, fmt.Errorf("hrmos: list jobs for %q: %w", slug, err)
	}
	// chipGroups classifies a chip label into every facet group that
	// claims it (label->group is not a function: a label can be in more than
	// one group, or in none at all). Built from the dump's own facet nav, so
	// Filters and Search agree by construction (the facet nav's own advertised
	// values are NOT the source of truth here — see distinctFilters).
	chipGroups := make(map[string][]string)
	for _, g := range resp.Facets {
		for _, opt := range g.Options {
			chipGroups[opt] = append(chipGroups[opt], g.Label)
		}
	}
	jobs := make([]dumpJob, 0, len(resp.Jobs))
	for _, j := range resp.Jobs {
		fields := make(map[string][]string)
		for _, chip := range j.Chips {
			// The location chip is classified separately (locations/isRemote below),
			// never as a generic facet dimension.
			if chip != "" && chip != j.Location {
				for _, group := range chipGroups[chip] {
					fields[group] = append(fields[group], chip)
				}
			}
		}
		jobs = append(jobs, dumpJob{
			// sortKey stays the zero time: the list page carries no posted date, so
			// searchDump's newest-first ordering falls back to rank, then JobID.
			summary: JobSummary{
				JobID:    j.ID,
				Title:    j.Title,
				Location: j.Location,
				URL:      j.URL,
			},
			description: j.Description,
			locations:   j.Location,
			fields:      fields,
			isRemote:    hrmosIsRemote(j.Location),
		})
	}
	return jobs, nil
}

// hrmosPostedAt trims a JSON-LD datePosted timestamp
// ("2021-06-02T13:25:56.000Z") down to its date component.
func hrmosPostedAt(raw string) string {
	date, _, _ := strings.Cut(raw, "T")
	return date
}

// hrmosIsRemote reports whether a job's sg-tag-location text matches one of
// [hrmosRemoteMarkers]. It never inspects JD prose (see [HrmosAdapter]).
func hrmosIsRemote(location string) bool { return containsAnyFold(location, hrmosRemoteMarkers) }
