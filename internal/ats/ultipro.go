package ats

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/ultipro"
)

var (
	// ultiproLocationTypeCodes maps the location_type filter's display values
	// to LoadSearchResults' fieldName-37 codes (verified live — see
	// internal/provider/ultipro/openapi.yaml).
	ultiproLocationTypeCodes = map[string]string{"hybrid": "0", "onsite": "1", "remote": "2"}

	ultiproLocationTypeLabels = []string{"Hybrid", "Onsite", "Remote"}
)

// UltiProAdapter serves UltiPro (UKG Pro Recruiting) career boards. Search
// and its filter catalogs are server-side JSON; job detail is HTML with the
// posting embedded as a JSON object literal (see
// internal/provider/ultipro/openapi.yaml). Roster slugs are lowercase
// company codes (e.g. "tec1006teser"); ParseCareersURL mints a canonical
// board URL as the slug for non-roster boards, since a company code alone
// cannot carry the host and board id a non-roster board also needs.
type UltiProAdapter struct {
	metaAdapter
	hc *http.Client
	// baseURL derives the CXS-equivalent base URL for a resolved board;
	// tests point it at a mock.
	baseURL func(ultipro.CareersSite) string
}

func NewUltiProAdapter(hc *http.Client) *UltiProAdapter {
	return &UltiProAdapter{
		metaAdapter: newRosterMeta("ultipro", ultipro.Companies, ultipro.CompaniesByCode,
			func(c ultipro.Company) string { return strings.ToLower(c.CompanyCode) },
			func(c ultipro.Company) string { return c.Name },
			ultipro.Company.CareersURL, true,
			// ParseCareersURL recognizes UltiPro career-board URLs. A roster company
			// folds back to its roster slug only when host, company code, AND board id
			// all match the curated entry — UltiPro addresses a board with all three,
			// so a same-coded tenant's *other* board must not collapse onto the
			// curated one. Anything else (including a same-code URL with a different
			// host or board id) gets the canonical URL as a self-describing slug.
			func(u *url.URL) (string, bool) {
				site, ok := ultipro.ParseCareersURL(u)
				if !ok {
					return "", false
				}
				c, ok := ultipro.CompaniesByCode[strings.ToLower(site.CompanyCode)]
				if ok && c.Host == site.Host && c.BoardID == site.BoardID {
					return strings.ToLower(site.CompanyCode), true
				}
				return site.CanonicalURL(), true
			}),
		hc:      hc,
		baseURL: ultipro.CareersSite.BaseURL,
	}
}

// resolveSlug maps a slug to its board: roster company code first, then
// the canonical-URL form ParseCareersURL hands out for non-roster boards.
// name feeds JobDetail.Company; site addresses the board for [ultipro.NewClient].
func (a *UltiProAdapter) resolveSlug(slug string) (string, ultipro.CareersSite, error) {
	if c, ok := ultipro.CompaniesByCode[slug]; ok {
		return c.Name, ultipro.CareersSite{
			Host:        c.Host,
			CompanyCode: c.CompanyCode,
			BoardID:     c.BoardID,
		}, nil
	}
	if u, ok := parseCareersInput(slug); ok {
		if s, ok := ultipro.ParseCareersURL(u); ok {
			return s.CompanyCode, s, nil
		}
	}
	return "", ultipro.CareersSite{}, fmt.Errorf(
		"ultipro: unknown company %q; pass a roster slug or a recruiting.ultipro.com JobBoard URL", slug,
	)
}

func (a *UltiProAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	_, site, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	client := ultipro.NewClient(a.baseURL(site), a.hc)
	page, offset, err := checkPageOffset("ultipro", p.Page)
	if err != nil {
		return nil, err
	}
	// Validate and resolve the caller's filters before applying any
	// location=remote special-casing below, so an invalid location_type
	// value or an unknown filter key always surfaces its teaching error —
	// short-circuiting on raw, unvalidated location_type strings let bad
	// input silently fall through as "excludes remote" instead.
	filters, err := buildUltiProFilters(ctx, client, p.Filters)
	if err != nil {
		return nil, err
	}
	// "remote" is handled entirely through the (now-validated) location_type
	// filter (field 37), not the physical location catalog (field 4) —
	// verified live, the two return different job sets (a literal "Remote"
	// physical location vs. the JobLocationType=Remote flag). An explicit
	// location_type filter is a separate, ANDed criterion, not something
	// "remote" ORs into: a resolved location_type filter that excludes
	// remote makes the combination impossible (short-circuit rather than
	// round-trip a query guaranteed to be empty), and one that includes
	// remote alongside other values (e.g. Remote+Hybrid) must narrow to
	// remote only — verified live, leaving Hybrid in place turned 2 Remote
	// jobs into 10 Remote-or-Hybrid jobs.
	location := strings.TrimSpace(p.Location)
	if strings.EqualFold(location, "remote") {
		var possible bool
		filters, possible = ultiproIntersectRemote(filters)
		if !possible {
			return &SearchResult{Page: page}, nil
		}
		location = ""
	}
	if location != "" {
		ids, err := resolveUltiProLocationValues(ctx, client, location)
		if err != nil {
			return nil, err
		}
		filters = append(filters, ultipro.SearchFilter{FieldName: 4, Values: ids})
	}
	res, err := client.Search(ctx, ultipro.SearchRequest{
		Query:   p.Query,
		Top:     pageSize,
		Skip:    offset,
		Filters: filters,
	})
	if err != nil {
		return nil, fmt.Errorf("ultipro: search %q: %w", slug, err)
	}
	var jobs []JobSummary
	for _, o := range res.Opportunities {
		if o.ID == "" {
			continue
		}
		loc := ""
		if len(o.Locations) > 0 {
			loc = o.Locations[0].Display()
		}
		jobs = append(jobs, JobSummary{
			JobID:    o.ID,
			Title:    o.Title,
			Location: loc,
			PostedAt: ultiproPostedAt(o.PostedDate),
			URL:      ultiproDetailURL(site, o.ID),
		})
	}
	return &SearchResult{
		Jobs:       jobs,
		TotalCount: res.TotalCount,
		Page:       page,
		TotalPages: totalPages(res.TotalCount),
	}, nil
}

// ultiproIntersectRemote narrows an already-validated filter list to
// location_type=Remote only, operating on resolved fieldName-37 codes
// (not raw display labels — callers must validate via buildUltiProFilters
// first). possible is false when a resolved location_type filter excludes
// remote entirely (a remote-location search combined with it can only ever
// be empty); otherwise out replaces any existing fieldName-37 filter with
// exactly {Values: ["2"]}, or appends one if none was present.
func ultiproIntersectRemote(filters []ultipro.SearchFilter) ([]ultipro.SearchFilter, bool) {
	out := make([]ultipro.SearchFilter, 0, len(filters)+1)
	found := false
	for _, f := range filters {
		if f.FieldName != 37 {
			out = append(out, f)
			continue
		}
		found = true
		if !slices.Contains(f.Values, "2") {
			return nil, false
		}
		out = append(out, ultipro.SearchFilter{FieldName: 37, Values: []string{"2"}})
	}
	if !found {
		out = append(out, ultipro.SearchFilter{FieldName: 37, Values: []string{"2"}})
	}
	return out, true
}

// buildUltiProFilters maps the unified department/location_type filter keys
// onto LoadSearchResults' fieldName codes. Every value for one key resolves into
// a single SearchFilter's Values slice — UltiPro ANDs separate filter
// objects for the same fieldName (verified live: two field-5 objects for
// Finance and IT independently returned 0 results; both ids in one Values
// array returned the union, 4), so splitting per value would silently turn
// the unified "OR within a key" contract into an impossible AND. FieldName
// 6 (schedule) is deliberately unsupported — see
// internal/provider/ultipro/openapi.yaml.
func buildUltiProFilters(
	ctx context.Context,
	client *ultipro.Client,
	filters FilterSet,
) ([]ultipro.SearchFilter, error) {
	var out []ultipro.SearchFilter
	for key, values := range filters {
		switch key {
		case "department":
			catalog, err := client.Categories(ctx)
			if err != nil {
				return nil, fmt.Errorf("ultipro: fetch %s catalog: %w", key, err)
			}
			ids, err := resolveFilterItems(key, values, catalog,
				func(c ultipro.FilterCatalog) string { return c.Label },
				func(c ultipro.FilterCatalog, in string) bool { return c.ID == in },
				func(c ultipro.FilterCatalog) string { return c.ID }, true)
			if err != nil {
				return nil, err
			}
			out = append(out, ultipro.SearchFilter{FieldName: 5, Values: ids})
		case "location_type":
			vals, err := resolveEnumFilter(key, values, ultiproLocationTypeLabels)
			if err != nil {
				return nil, err
			}
			codes := mapSlice(vals, func(v string) string { return ultiproLocationTypeCodes[v] })
			out = append(out, ultipro.SearchFilter{FieldName: 37, Values: codes})
		default:
			return nil, errUnknownFilterKey(key, map[string]bool{"department": true, "location_type": true})
		}
	}
	return out, nil
}

// resolveUltiProLocationValues fuzzy-matches free text against every
// catalog location's display label (substring, case-insensitive) and
// returns every match as one OR'd id set, mirroring how the Workday and
// iCIMS adapters resolve free-text location input against a tenant's
// option catalog. A raw catalog id is also accepted and passed through
// unchanged.
func resolveUltiProLocationValues(ctx context.Context, client *ultipro.Client, input string) ([]string, error) {
	catalog, err := client.Locations(ctx)
	if err != nil {
		return nil, fmt.Errorf("ultipro: fetch location catalog: %w", err)
	}
	for _, c := range catalog {
		if c.ID == input {
			return []string{c.ID}, nil
		}
	}
	lower := strings.ToLower(input)
	var ids []string
	for _, c := range catalog {
		if strings.Contains(strings.ToLower(c.Label), lower) {
			ids = append(ids, c.ID)
		}
	}
	if len(ids) == 0 {
		labels := mapSlice(catalog, func(c ultipro.FilterCatalog) string { return c.Label })
		return nil, fmt.Errorf("no location matching %q; available: %s", input, joinTruncated(labels))
	}
	return ids, nil
}

func ultiproDetailURL(site ultipro.CareersSite, id string) string {
	return site.CanonicalURL() + "OpportunityDetail?opportunityId=" + url.QueryEscape(id)
}

func ultiproPostedAt(raw string) string {
	if len(raw) < len("2006-01-02") {
		return raw
	}
	return raw[:len("2006-01-02")]
}

func (a *UltiProAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	_, site, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	categories, err := ultipro.NewClient(a.baseURL(site), a.hc).Categories(ctx)
	if err != nil {
		return nil, fmt.Errorf("ultipro: filters %q: %w", slug, err)
	}
	fs := FilterSet{"location_type": ultiproLocationTypeLabels}
	if len(categories) > 0 {
		fs["department"] = mapSlice(categories, func(c ultipro.FilterCatalog) string { return c.Label })
	}
	return fs, nil
}

func (a *UltiProAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	name, site, err := a.resolveSlug(slug)
	if err != nil {
		return nil, err
	}
	d, err := ultipro.NewClient(a.baseURL(site), a.hc).Detail(ctx, jobID)
	if err != nil {
		if errors.Is(err, ultipro.ErrJobNotFound) {
			return nil, errJobNotFound("ultipro", slug, jobID)
		}
		return nil, fmt.Errorf("ultipro: fetch job %q for %q: %w", jobID, slug, err)
	}
	loc := ""
	if len(d.Locations) > 0 {
		loc = d.Locations[0].Display()
	}
	return &JobDetail{
		JobID:       d.ID,
		Title:       d.Title,
		Company:     name,
		Location:    loc,
		PostedAt:    ultiproPostedAt(d.PostedDate),
		URL:         ultiproDetailURL(site, d.ID),
		Description: htmlToText(d.Description),
	}, nil
}
