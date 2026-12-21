package ats

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/join"
)

// joinCareersURLRE matches join.com company page URLs and captures the
// slug (first path segment after /companies/).
//
// Example (hostname + escaped path): join.com/companies/routinelabs
var joinCareersURLRE = regexp.MustCompile(`(?i)^join\.com/companies/(?P<slug>[^/]+)`)

// JoinAdapter serves join.com-hosted companies. The public GraphQL search
// endpoint has no server-side keyword search (see the provider's API.md),
// so Search fetches a company's whole job dump and filters it via
// searchDump, the same shape as Greenhouse. Unlike Greenhouse, the dump
// carries no description — join.com's search endpoint never populates
// one — so Detail is a separate SSR page scrape, and searchDump's
// full-text tier only ever matches title and category.
type JoinAdapter struct {
	dumpAdapter
	client *join.Client
}

func NewJoinAdapter(baseURL string, hc *http.Client, dumpCache *DumpCache) *JoinAdapter {
	a := &JoinAdapter{client: join.NewClient(baseURL, hc)}
	meta := newRosterMeta("join", join.Companies, join.CompaniesBySlug,
		func(c join.RosterCompany) string { return c.Slug },
		func(c join.RosterCompany) string { return c.Name },
		join.RosterCompany.CareersURL, true,
		// ParseCareersURL recognizes join.com company page URLs. There is no
		// public way to resolve an arbitrary slug's numeric companyId without a
		// network call (see the provider's API.md), and this method has no
		// context to make one with, so it only matches slugs already in the
		// curated roster.
		func(u *url.URL) (string, bool) {
			slug, ok := matchCareersSlug(joinCareersURLRE, u)
			if !ok {
				return "", false
			}
			c, ok := join.CompaniesBySlug[strings.ToLower(slug)]
			return c.Slug, ok
		})
	a.dumpAdapter = newSimpleDumpAdapter(meta, dumpCache, strings.ToLower, a.fetchDumpJobs)
	return a
}

func (a *JoinAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	c, ok := join.CompaniesBySlug[strings.ToLower(slug)]
	if !ok {
		return nil, fmt.Errorf("join: company %q not found in the curated roster", slug)
	}
	d, err := a.client.JobDetail(ctx, c.Slug, jobID)
	if err != nil {
		if errors.Is(err, join.ErrNotFound) {
			return nil, errJobNotFound("join", slug, jobID)
		}
		return nil, fmt.Errorf("join: fetch job %q for %q: %w", jobID, slug, err)
	}
	return &JobDetail{
		JobID:       d.IdParam,
		Title:       d.Title,
		Company:     c.Name,
		Location:    joinLocation(d.City, d.Country, d.WorkplaceType, d.RemoteType),
		PostedAt:    isoDate(d.CreatedAt),
		URL:         c.CareersURL() + "/" + d.IdParam,
		Description: d.Description,
	}, nil
}

func (a *JoinAdapter) fetchDumpJobs(ctx context.Context, slug string) ([]dumpJob, error) {
	c, ok := join.CompaniesBySlug[slug]
	if !ok {
		return nil, fmt.Errorf("join: company %q not found in the curated roster", slug)
	}
	jobs, err := a.client.Jobs(ctx, c.CompanyID)
	if err != nil {
		return nil, fmt.Errorf("join: list jobs for %q: %w", c.Slug, err)
	}
	out := make([]dumpJob, 0, len(jobs))
	for _, j := range jobs {
		fields := make(map[string][]string)
		setField(fields, "category", j.Category)
		setField(fields, "employment_type", j.EmploymentType)
		loc := joinLocation(j.City, j.Country, j.WorkplaceType, j.RemoteType)
		out = append(out, dumpJob{
			summary: JobSummary{
				JobID:    j.IdParam,
				Title:    j.Title,
				Location: loc,
				PostedAt: isoDate(j.CreatedAt),
				URL:      c.CareersURL() + "/" + j.IdParam,
			},
			sortKey: j.CreatedAt,
			orgUnit: j.Category,
			// description stays empty: join.com's search endpoint never
			// populates one (see the provider's API.md), so the
			// full-text search tier only ever matches title/orgUnit.
			locations: loc,
			fields:    fields,
			isRemote:  j.WorkplaceType == "REMOTE",
		})
	}
	return out, nil
}

// joinLocation renders a job's location for display and fuzzy search.
// Collapsing to a bare city would mislead for a REMOTE job — city/country
// still carry the employer's base location even when remoteType is
// ANYWHERE (no location restriction at all), and a country-scoped remote
// role (remoteType COUNTRY) would otherwise be invisible to a country-name
// search since its city alone doesn't mention the country restriction (see
// API.md's remoteType note). Non-REMOTE jobs get a plain "City, Country".
func joinLocation(city, country, workplaceType, remoteType string) string {
	base := joinNonEmpty(", ", city, country)
	if workplaceType != "REMOTE" {
		return base
	}
	switch remoteType {
	case "ANYWHERE":
		return joinNonEmpty(" · ", "Remote (Anywhere)", base)
	case "COUNTRY":
		if country != "" {
			return "Remote (" + country + ")"
		}
		return "Remote"
	default:
		return joinNonEmpty(" · ", "Remote", base)
	}
}
