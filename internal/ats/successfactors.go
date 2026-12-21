package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/successfactors"
)

// successFactorsDateLayout matches java.util.Date#toString, the format
// SuccessFactors emits for itemprop="datePosted" (e.g.
// "Mon Jul 13 00:00:00 UTC 2026").
const successFactorsDateLayout = "Mon Jan 2 15:04:05 MST 2006"

// SuccessFactorsAdapter serves SAP SuccessFactors Career Site Builder
// tenants. Search and detail are server-rendered HTML pages (see
// internal/provider/successfactors/openapi.yaml); slugs are lowercase
// career-site hostnames rather than a shared-host tenant token, since every
// tenant has its own custom domain.
type SuccessFactorsAdapter struct {
	metaAdapter
	hc      *http.Client
	baseURL func(host string) string
}

func NewSuccessFactorsAdapter(hc *http.Client) *SuccessFactorsAdapter {
	return &SuccessFactorsAdapter{
		metaAdapter: newRosterMeta("successfactors", successfactors.Companies, successfactors.CompaniesByHost,
			func(c successfactors.Company) string { return c.Host },
			func(c successfactors.Company) string { return c.Name },
			successfactors.Company.CareersURL, true,
			// ParseCareersURL only recognizes curated hosts: unlike Teamtailor's shared
			// *.teamtailor.com suffix, every SuccessFactors CSB tenant uses its own
			// custom domain with no common pattern to match uncurated tenants against,
			// so recognition is a roster lookup rather than a URL regex.
			func(u *url.URL) (string, bool) {
				host := strings.ToLower(u.Hostname())
				_, ok := successfactors.CompaniesByHost[host]
				return host, ok
			}),
		hc:      hc,
		baseURL: fmtBaseURL("https://%s"),
	}
}

func (a *SuccessFactorsAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	c, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	filterValues, err := a.resolveFilters(ctx, c, p.Filters)
	if err != nil {
		return nil, err
	}
	page := clampPage(p.Page)
	res, err := successfactors.NewClient(a.baseURL(c.Host), a.hc).Search(ctx, &successfactors.SearchRequest{
		Query:          p.Query,
		LocationSearch: strings.TrimSpace(p.Location),
		Filters:        filterValues,
		StartRow:       (page - 1) * pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("successfactors: search %q: %w", c.Host, err)
	}
	// The upstream table always returns (up to) 25 rows regardless of
	// startRow (see openapi.yaml); trim to the unified pageSize.
	jobs := res.Jobs
	if len(jobs) > pageSize {
		jobs = jobs[:pageSize]
	}
	return &SearchResult{
		Jobs: mapSlice(jobs, func(j successfactors.Job) JobSummary {
			return JobSummary{
				JobID:    j.ID,
				Title:    j.Title,
				Location: j.Location,
				URL:      fmt.Sprintf("https://%s/job/%s/%s/", c.Host, j.ID, j.ID),
			}
		}),
		TotalCount: res.TotalCount,
		Page:       page,
		TotalPages: totalPages(res.TotalCount),
	}, nil
}

func (a *SuccessFactorsAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	c, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	res, err := successfactors.NewClient(a.baseURL(c.Host), a.hc).FacetValues(ctx, &successfactors.SearchRequest{})
	if err != nil {
		return nil, fmt.Errorf("successfactors: facets %q: %w", c.Host, err)
	}
	return mapToFilterSet(res.Facets, func(dim string) string { return dim }, displayLabel), nil
}

func (a *SuccessFactorsAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	c, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	d, err := successfactors.NewClient(a.baseURL(c.Host), a.hc).JobDetail(ctx, jobID)
	if errors.Is(err, successfactors.ErrJobNotFound) {
		return nil, errJobNotFound("successfactors", slug, jobID)
	}
	if err != nil {
		return nil, fmt.Errorf("successfactors: fetch job %q for %q: %w", jobID, slug, err)
	}
	return &JobDetail{
		JobID:       jobID,
		Title:       d.Title,
		Company:     c.Name,
		Location:    d.Location,
		PostedAt:    parseDateLayouts(d.PostedAtRaw, d.PostedAtRaw, successFactorsDateLayout),
		URL:         fmt.Sprintf("https://%s/job/%s/%s/", c.Host, jobID, jobID),
		Description: htmlToText(d.DescriptionHTML),
	}, nil
}

func (a *SuccessFactorsAdapter) resolveSlug(slug string) (successfactors.Company, error) {
	c, ok := successfactors.CompaniesByHost[strings.ToLower(slug)]
	if !ok {
		return successfactors.Company{}, fmt.Errorf("successfactors: unknown company %q; pass a roster career-site host", slug)
	}
	return c, nil
}

// resolveFilters turns unified filter labels (as reported by Filters())
// into the upstream's raw facet values, probing one unfiltered facetValues
// call to learn the tenant's current options — mirrors Workday's
// probeFacets and Eightfold's resolveFilters. The probe is deliberately
// unscoped by query/location; narrower facets aren't needed just to
// resolve labels.
//
// Each optionsFacetsDD_<dimension> query param is a single-select dropdown
// upstream. For several values in one dimension, this deliberately omits
// that dimension rather than fanning out: the resulting complete result set
// is a superset of the requested OR selection, which callers can filter
// locally. Other single-value dimensions still apply.
func (a *SuccessFactorsAdapter) resolveFilters(
	ctx context.Context,
	c successfactors.Company,
	filters FilterSet,
) (map[string]string, error) {
	hasSingle := false
	for _, values := range filters {
		if len(values) == 1 {
			hasSingle = true
			break
		}
	}
	if !hasSingle {
		return nil, nil
	}
	probe, err := successfactors.NewClient(a.baseURL(c.Host), a.hc).FacetValues(ctx, &successfactors.SearchRequest{})
	if err != nil {
		return nil, fmt.Errorf("successfactors: facets %q: %w", c.Host, err)
	}
	valid := make(map[string]bool, len(probe.Facets))
	for dim, opts := range probe.Facets {
		if len(opts) > 0 {
			valid[dim] = true
		}
	}
	resolved := make(map[string]string, len(filters))
	for key, values := range filters {
		if len(values) > 1 {
			continue
		}
		options := probe.Facets[key]
		if len(options) == 0 {
			return nil, errUnknownFilterKey(key, valid)
		}
		if len(values) == 0 {
			continue
		}
		vals, err := resolveFilterItems(key, values, options, displayLabel, nil,
			func(o successfactors.FacetOption) string { return o.Name }, false)
		if err != nil {
			return nil, err
		}
		resolved[key] = vals[0]
	}
	return resolved, nil
}

func displayLabel(o successfactors.FacetOption) string { return cmp.Or(o.Translated, o.Name) }
