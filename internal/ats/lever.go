package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/lever"
)

// leverCareersURLRE matches Lever board URLs and captures the organization
// slug (first path segment), including the EU host.
//
// Examples (hostname + escaped path):
//   - jobs.lever.co/acme
//   - jobs.eu.lever.co/acme
//   - jobs.lever.co/acme/00000000-0000
var leverCareersURLRE = regexp.MustCompile(`(?i)^jobs(?:\.eu)?\.lever\.co/(?P<slug>[^/]+)`)

// LeverAdapter serves Lever-hosted companies. Lever's list endpoint dumps
// the whole board (its native filter params are exact-match only, verified
// useless for fuzzy search), so searching happens in searchDump.
type LeverAdapter struct {
	dumpAdapter
	client *lever.Client
}

func NewLeverAdapter(baseURL string, hc *http.Client, dumpCache *DumpCache) (*LeverAdapter, error) {
	c, err := lever.NewClient(baseURL, lever.WithClient(hc))
	if err != nil {
		return nil, err
	}
	a := &LeverAdapter{client: c}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("lever", lever.Companies, lever.CompaniesBySite,
		func(c lever.Company) string { return c.Site },
		func(c lever.Company) string { return c.Name },
		lever.Company.CareersURL, false, matchURLSlug(leverCareersURLRE, false)), dumpCache, nil, a.fetchDump)
	return a, nil
}

func (a *LeverAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	p, err := a.client.GetPosting(ctx, lever.GetPostingParams{Site: slug, PostingId: jobID})
	if err != nil {
		return nil, fmt.Errorf("lever: fetch posting %q for %q: %w", jobID, slug, err)
	}
	desc, err := leverDescription(p)
	if err != nil {
		return nil, err
	}
	cat := p.Categories.Value
	loc := cmp.Or(strings.Join(cat.AllLocations, "; "), cat.Location.Value)
	return &JobDetail{
		JobID:       p.ID,
		Title:       p.Text.Value,
		Company:     cmp.Or(lever.CompaniesBySite[slug].Name, slug),
		Location:    loc,
		PostedAt:    leverPostedAt(p),
		URL:         p.HostedUrl.Value,
		Description: desc,
	}, nil
}

func (a *LeverAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	postings, err := a.client.ListPostings(ctx, lever.ListPostingsParams{Site: slug, Mode: lever.ListPostingsModeJSON})
	if err != nil {
		return nil, fmt.Errorf("lever: list postings for %q: %w", slug, err)
	}
	jobs := make([]dumpJob, 0, len(postings))
	for _, p := range postings {
		description, err := leverDescription(&p)
		if err != nil {
			return nil, err
		}
		cat := p.Categories.Value
		fields := make(map[string][]string)
		setField(fields, "team", cat.Team.Value)
		setField(fields, "department", cat.Department.Value)
		setField(fields, "commitment", cat.Commitment.Value)
		setField(fields, "workplaceType", p.WorkplaceType.Value)
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    p.ID,
				Title:    p.Text.Value,
				Location: cat.Location.Value,
				PostedAt: leverPostedAt(&p),
				URL:      p.HostedUrl.Value,
			},
			sortKey:     time.UnixMilli(p.CreatedAt.Value).UTC(),
			orgUnit:     cat.Team.Value + " " + cat.Department.Value,
			description: description,
			locations:   cat.Location.Value + " " + strings.Join(cat.AllLocations, " "),
			fields:      fields,
			isRemote:    strings.EqualFold(p.WorkplaceType.Value, "remote"),
		})
	}
	return jobs, nil
}

// leverDescription assembles the full plain-text JD from Lever's sectioned
// fields: opening+body (descriptionPlain), then each list section (its
// content is HTML), then the closing (additionalPlain).
func leverDescription(p *lever.Posting) (string, error) {
	parts := []string{strings.TrimSpace(p.DescriptionPlain.Value)}
	for _, l := range p.Lists {
		content, err := htmlToTextErr(l.Content.Value)
		if err != nil {
			return "", fmt.Errorf("lever: convert list section %q: %w", l.Text.Value, err)
		}
		parts = append(parts, l.Text.Value+"\n"+content)
	}
	parts = append(parts, strings.TrimSpace(p.AdditionalPlain.Value))
	return joinNonEmpty("\n\n", parts...), nil
}

func leverPostedAt(p *lever.Posting) string {
	if v, ok := p.CreatedAt.Get(); ok {
		return isoDate(time.UnixMilli(v))
	}
	return ""
}
