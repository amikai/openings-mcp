package ats

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ogen-go/ogen/validate"

	"github.com/amikai/openings-mcp/internal/provider/eightfold"
)

// eightfoldCareersHostRE matches Eightfold career-site hosts and captures
// the tenant subdomain. Roster membership is still required after the match.
//
// Examples (hostname):
//   - eaton.eightfold.ai
var eightfoldCareersHostRE = regexp.MustCompile(`(?i)^(?P<slug>.+)\.eightfold\.ai$`)

// upstreamPageSize is Eightfold's fixed search page size: every observed
// tenant returns exactly 10 positions per request regardless of any
// num/limit/size/count/pageSize query parameter tried, so Search fetches
// two consecutive upstream pages to fill one unified pageSize (20) page.
const upstreamPageSize = 10

// EightfoldAdapter serves Eightfold-hosted career sites
// (<tenant>.eightfold.ai). Search runs server-side: query and location are
// plain fuzzy-text parameters, but named facet filters (businessarea,
// employmenttype, city, ...) are tenant-specific, their query value often
// differs from the display label only in case, and the set of valid
// filters is unknowable ahead of time — so a filtered Search first probes
// an unfiltered search to resolve requested labels to values (mirrors
// Workday's GUID-facet probe, minus the GUIDs).
//
// Some tenants have the pcsx API this all otherwise runs on disabled
// (403 "PCSX is not enabled for this user.") and serve postings exclusively
// through the newer, unfiltered-only v2 API instead; Search and Detail fall
// back to it on that specific error (see openapi.yaml's v2 tag). Filters
// and filtered Search still require pcsx and simply fail for v2-only
// tenants — narrower than not supporting them at all, since plain search
// still works.
//
// Roster membership is required, unlike Workday/Greenhouse/Lever: every
// PCSX request needs the tenant's registered `domain` value alongside its
// subdomain, and that value can't be derived from a careers URL alone or
// safely guessed — a wrong domain gets the site's HTML shell back, not a
// clean error (see companies.yaml and provider/eightfold/openapi.yaml).
type EightfoldAdapter struct {
	metaAdapter
	hc      *http.Client
	baseURL func(tenant string) string
}

// NewEightfoldAdapter takes an *http.Client already wrapped in
// eightfold.BrowserTransport — Eightfold's edge 403s Go's default
// User-Agent instead of returning JSON.
func NewEightfoldAdapter(hc *http.Client) *EightfoldAdapter {
	parseHost := matchHostSlugFn(eightfoldCareersHostRE, nil)
	return &EightfoldAdapter{
		metaAdapter: newRosterMeta("eightfold", eightfold.Companies, eightfold.CompaniesByTenant,
			func(c eightfold.RosterCompany) string { return c.Tenant },
			func(c eightfold.RosterCompany) string { return c.Name },
			eightfold.RosterCompany.CareersURL, true,
			func(u *url.URL) (string, bool) {
				tenant, ok := parseHost(u)
				if !ok {
					return "", false
				}
				_, ok = eightfold.CompaniesByTenant[tenant]
				return tenant, ok
			}),
		hc:      hc,
		baseURL: fmtBaseURL("https://%s.eightfold.ai"),
	}
}

func (a *EightfoldAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	c, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	page := clampPage(p.Page)
	start := (page - 1) * pageSize
	params := eightfold.SearchParams{Domain: c.Domain, Start: eightfold.NewOptInt(start)}
	if p.Query != "" {
		params.Query = eightfold.NewOptString(p.Query)
	}
	if loc := strings.TrimSpace(p.Location); loc != "" {
		params.Location = eightfold.NewOptString(loc)
	}
	var filterValues map[string][]string
	if len(p.Filters) > 0 {
		filterValues, err = a.resolveFilters(ctx, c, p.Filters)
		if err != nil {
			return nil, err
		}
	}
	jobs, total, err := a.searchPage(ctx, c, params, filterValues)
	if err != nil {
		return nil, err
	}
	// Fill the unified 20-job page with a second upstream page, only when
	// the first page was full and more results actually remain.
	if len(jobs) == upstreamPageSize && total > start+upstreamPageSize {
		params.Start = eightfold.NewOptInt(start + upstreamPageSize)
		more, _, err := a.searchPage(ctx, c, params, filterValues)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, more...)
	}
	return &SearchResult{
		Jobs:       jobs,
		TotalCount: total,
		Page:       page,
		TotalPages: totalPages(total),
	}, nil
}

// searchPage runs one upstream page through pcsx, falling back to the v2
// API on pcsx's "not enabled for this user" 403 — but only for unfiltered
// requests, since v2 has no facet-filter equivalent here.
func (a *EightfoldAdapter) searchPage(
	ctx context.Context,
	c eightfold.RosterCompany,
	params eightfold.SearchParams,
	filterValues map[string][]string,
) ([]JobSummary, int, error) {
	res, err := a.fetchSearch(ctx, c, params, filterValues)
	if err != nil {
		if len(filterValues) > 0 || !isPCSXDisabled(err) {
			return nil, 0, err
		}
		client, err := eightfold.NewClient(a.baseURL(c.Tenant), eightfold.WithClient(a.hc))
		if err != nil {
			return nil, 0, err
		}
		v2, err := client.SearchV2(ctx, eightfold.SearchV2Params{
			Domain:   c.Domain,
			Query:    params.Query,
			Location: params.Location,
			Start:    params.Start,
		})
		if err != nil {
			return nil, 0, fmt.Errorf("eightfold: search %q (v2): %w", c.Tenant, err)
		}
		return mapSlice(v2.Positions, func(p eightfold.V2Position) JobSummary {
			return JobSummary{
				JobID:    strconv.FormatInt(p.ID, 10),
				Title:    p.Name,
				Location: strings.Join(p.Locations, "; "),
				PostedAt: isoDate(time.Unix(p.TCreate, 0)),
				URL:      p.CanonicalPositionUrl,
			}
		}), v2.Count, nil
	}
	base := a.baseURL(c.Tenant)
	return mapSlice(res.Data.Positions, func(p eightfold.Position) JobSummary {
		return JobSummary{
			JobID:    strconv.FormatInt(p.ID, 10),
			Title:    p.Name,
			Location: strings.Join(p.Locations, "; "),
			PostedAt: isoDate(time.Unix(int64(p.PostedTs), 0)),
			URL:      base + p.PositionUrl,
		}
	}), res.Data.Count, nil
}

// isPCSXDisabled reports whether err is the 403 pcsx returns for tenants
// that only serve postings through the v2 API.
func isPCSXDisabled(err error) bool {
	var sc *validate.UnexpectedStatusCodeError
	return errors.As(err, &sc) && sc.StatusCode == http.StatusForbidden
}

func (a *EightfoldAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	c, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	res, err := a.fetchSearch(ctx, c, eightfold.SearchParams{Domain: c.Domain}, nil)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]map[string]struct{})
	for _, sf := range eightfold.MergedFacets(res.Data.FilterDef) {
		// Non-list facets (e.g. Morgan Stanley's "include_remote"
		// toggle) carry a boolean, not a value to pick from.
		for _, o := range sf.Options {
			addFilterOption(seen, sf.FilterName, o.Label)
		}
	}
	return toFilterSet(seen), nil
}

func (a *EightfoldAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	c, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	id, err := strconv.ParseInt(jobID, 10, 64)
	if err != nil {
		return nil, fmt.Errorf("eightfold: invalid job_id %q; pass a job_id exactly as returned by the job search", jobID)
	}
	client, err := eightfold.NewClient(a.baseURL(c.Tenant), eightfold.WithClient(a.hc))
	if err != nil {
		return nil, err
	}
	buildDetail := func(title, descHTML, jobURL string, locs []string, ts int64) (*JobDetail, error) {
		desc, err := htmlToTextErr(descHTML)
		if err != nil {
			return nil, fmt.Errorf("eightfold: convert job description: %w", err)
		}
		return &JobDetail{
			JobID:       jobID,
			Title:       title,
			Company:     c.Name,
			Location:    strings.Join(locs, "; "),
			PostedAt:    isoDate(time.Unix(ts, 0)),
			URL:         jobURL,
			Description: desc,
		}, nil
	}
	res, err := client.PositionDetails(ctx, eightfold.PositionDetailsParams{PositionID: id, Domain: c.Domain})
	if err != nil {
		if !isPCSXDisabled(err) {
			return nil, fmt.Errorf("eightfold: fetch job %q for %q: %w", jobID, slug, err)
		}
		v2Res, v2Err := client.PositionDetailsV2(ctx, eightfold.PositionDetailsV2Params{ID: id, Domain: c.Domain})
		if v2Err != nil {
			return nil, fmt.Errorf("eightfold: fetch job %q for %q (v2): %w", jobID, slug, v2Err)
		}
		switch d := v2Res.(type) {
		case *eightfold.V2PositionDetail:
			return buildDetail(d.Name, d.JobDescription, d.CanonicalPositionUrl, d.Locations, d.TCreate)
		case *eightfold.V2ErrorResponse:
			return nil, errJobNotFound("eightfold", slug, jobID)
		default:
			return nil, fmt.Errorf("eightfold: unexpected response type %T", v2Res)
		}
	}
	switch d := res.(type) {
	case *eightfold.PositionDetailsResponse:
		// Prefer publicUrl when the tenant sent a non-null absolute URL; otherwise
		// compose origin + site-relative positionUrl. Several tenants (NetApp,
		// Houston ISD) return publicUrl: null while still filling positionUrl.
		u, ok := d.Data.PublicUrl.Get()
		if (!ok || u == "") && d.Data.PositionUrl != "" {
			u = strings.TrimRight(a.baseURL(c.Tenant), "/") + d.Data.PositionUrl
		}
		return buildDetail(d.Data.Name, d.Data.JobDescription, u, d.Data.Locations, int64(d.Data.PostedTs))
	case *eightfold.PositionNotFoundResponse:
		return nil, errJobNotFound("eightfold", slug, jobID)
	default:
		return nil, fmt.Errorf("eightfold: unexpected response type %T", res)
	}
}

func (a *EightfoldAdapter) resolveSlug(slug string) (eightfold.RosterCompany, error) {
	if c, ok := eightfold.CompaniesByTenant[strings.ToLower(slug)]; ok {
		return c, nil
	}
	return eightfold.RosterCompany{}, fmt.Errorf("eightfold: unknown company %q; pass a roster tenant slug", slug)
}

// fetchSearch runs one upstream page: the generated typed client when no
// facet filters are resolved, eightfold.SearchFiltered (hand-built
// filter_<name> query params) otherwise — see SearchFiltered's doc for why
// facet filters can't go through the generated client.
func (a *EightfoldAdapter) fetchSearch(
	ctx context.Context,
	c eightfold.RosterCompany,
	params eightfold.SearchParams,
	filterValues map[string][]string,
) (*eightfold.SearchResponse, error) {
	base := a.baseURL(c.Tenant)
	if len(filterValues) > 0 {
		res, err := eightfold.SearchFiltered(ctx, eightfold.FilteredSearch{
			HTTPClient: a.hc,
			BaseURL:    base,
			Params:     params,
			Filters:    filterValues,
		})
		if err != nil {
			return nil, fmt.Errorf("eightfold: search %q: %w", c.Tenant, err)
		}
		return res, nil
	}
	client, err := eightfold.NewClient(base, eightfold.WithClient(a.hc))
	if err != nil {
		return nil, err
	}
	res, err := client.Search(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("eightfold: search %q: %w", c.Tenant, err)
	}
	return res, nil
}

// resolveFilters turns unified filter labels (as reported by Filters())
// into the API's filter_<facetName>=<value> values, probing one unfiltered
// search to learn the tenant's current facet definitions. The probe is
// deliberately unscoped by query/location (mirrors Workday's
// probeFacets) — narrower facets aren't needed just to resolve labels.
func (a *EightfoldAdapter) resolveFilters(
	ctx context.Context,
	c eightfold.RosterCompany,
	filters map[string][]string,
) (map[string][]string, error) {
	probe, err := a.fetchSearch(ctx, c, eightfold.SearchParams{Domain: c.Domain}, nil)
	if err != nil {
		return nil, err
	}
	facets := eightfold.MergedFacets(probe.Data.FilterDef)
	byName := make(map[string]eightfold.SmartFilter, len(facets))
	valid := make(map[string]bool, len(facets))
	for _, sf := range facets {
		if sf.Options == nil {
			continue
		}
		key := strings.ToLower(sf.FilterName)
		if existing, ok := byName[key]; ok {
			// Same facet name in both smartFilters and allFilters
			// (unobserved but not ruled out): merge rather than let
			// the later list silently shadow the earlier one's options.
			existing.Options = append(existing.Options, sf.Options...)
			byName[key] = existing
			continue
		}
		byName[key] = sf
		valid[sf.FilterName] = true
	}
	resolved := make(map[string][]string, len(filters))
	for key, values := range filters {
		sf, ok := byName[strings.ToLower(key)]
		if !ok {
			return nil, errUnknownFilterKey(key, valid)
		}
		ids, err := resolveFilterItems(key, values, sf.Options,
			func(o eightfold.SmartFilterOption) string { return o.Label },
			nil,
			func(o eightfold.SmartFilterOption) string { return o.Value },
			false)
		if err != nil {
			return nil, err
		}
		resolved[sf.FilterName] = ids
	}
	return resolved, nil
}
