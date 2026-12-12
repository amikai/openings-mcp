package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/icims"
)

var (
	_ Adapter = (*ICIMSAdapter)(nil)

	// icimsCareersHostRE matches *.icims.com hosts. login*, cdn*, api.*, and
	// www.icims.com are rejected after the match — they are not job boards.
	// Host labels must start and end alphanumeric (stricter than a bare
	// HasSuffix check); intentional, since iCIMS has no roster gate and the
	// host is the slug.
	//
	// Examples (hostname):
	//   - careers-peraton.icims.com
	//   - uscareers-example.icims.com
	icimsCareersHostRE = regexp.MustCompile(`(?i)^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?\.icims\.com$`)

	// JSON-LD datePosted is typically ISO-8601 with Z; listing cards carry
	// US-style timestamps in the date span's title attribute.
	icimsTimeLayouts = []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02T15:04:05.000Z",
		"2006-01-02",
		"1/2/2006 3:04 PM",
		"1/2/2006",
	}
)

// ICIMSAdapter serves public iCIMS career portals. Search and detail are
// server-rendered HTML (see internal/provider/icims/openapi.yaml). Roster
// slugs are lowercase portal hostnames (e.g. careers-peraton.icims.com).
// ParseCareersURL also accepts any *.icims.com host so uncurated tenants
// work when passed as a careers URL.
type ICIMSAdapter struct {
	metaAdapter
	hc      *http.Client
	baseURL func(host string) string
}

func NewICIMSAdapter(hc *http.Client) *ICIMSAdapter {
	return &ICIMSAdapter{
		metaAdapter: newRosterMeta("icims", icims.Companies, icims.CompaniesByHost,
			func(c icims.Company) string { return c.Host },
			func(c icims.Company) string { return c.Name },
			icims.Company.CareersURL, true,
			func(u *url.URL) (string, bool) {
				host := strings.ToLower(u.Hostname())
				if !icimsCareersHostRE.MatchString(host) || strings.HasPrefix(host, "login") ||
					strings.HasPrefix(host, "cdn") || strings.HasPrefix(host, "api.") || host == "www.icims.com" {
					return "", false
				}
				return host, true
			}),
		hc:      hc,
		baseURL: fmtBaseURL("https://%s"),
	}
}

func (a *ICIMSAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	host, _, err := a.resolveHost(slug)
	if err != nil {
		return nil, err
	}
	// Page is user-controlled with no schema maximum; reject values that
	// would overflow the start offset (same guard as the Workday adapter).
	page, start, err := checkPageOffset("icims", p.Page)
	if err != nil {
		return nil, err
	}
	client := icims.NewClient(a.baseURL(host), a.hc)
	keyword := strings.TrimSpace(p.Query)
	location := strings.TrimSpace(p.Location)
	// Probe pr=0 with the keyword only to learn the portal's select options
	// and, when no other constraint applies, the stable upstream page size.
	probe, err := client.Search(ctx, &icims.SearchRequest{Keyword: keyword, Page: 0})
	if err != nil {
		return nil, fmt.Errorf("icims: search %q: %w", host, err)
	}
	base := icims.SearchRequest{Keyword: keyword}
	base.Categories, base.PositionTypes, err = icimsResolveFilters(probe, p.Filters)
	if err != nil {
		return nil, err
	}
	if location != "" {
		locValues := icims.MatchLocationOptions(probe.Locations, location)
		if len(locValues) == 0 {
			// Encoded option values that are not free-text matches still work
			// when the caller already holds a portal token.
			if !icims.LooksLikeLocationValue(location) {
				return &SearchResult{Jobs: []JobSummary{}, Page: page}, nil
			}
			locValues = []string{location}
		}
		// Every match is kept: the server ORs repeated searchLocation values
		// in one paginated query, and the encoded options stay the source of
		// truth because listing-card text may omit country or state tokens.
		base.Locations = locValues
	}
	// Discover the tenant page size from pr=0 under the active filters.
	// When TotalPages > 1, pr=0 is always a full page.
	first := probe
	if len(base.Locations) > 0 || len(base.Categories) > 0 || len(base.PositionTypes) > 0 {
		first, err = client.Search(ctx, &base)
		if err != nil {
			return nil, fmt.Errorf("icims: search %q: %w", host, err)
		}
	}
	if first.PageSize == 0 {
		return &SearchResult{Jobs: []JobSummary{}, Page: page}, nil
	}
	fetchPage := func(pg int) ([]icims.Job, error) {
		r := base
		r.Page = pg
		res, err := client.Search(ctx, &r)
		if err != nil {
			return nil, fmt.Errorf("icims: search %q page %d: %w", host, pg, err)
		}
		return res.Jobs, nil
	}
	// Single upstream page: len(first.Jobs). Multi-page: (pages-1)*pageSize +
	// last page length, so a partial final page is not inflated to a full page.
	total := len(first.Jobs)
	if first.TotalPages > 1 {
		lastJobs, err := fetchPage(first.TotalPages - 1)
		if err != nil {
			return nil, err
		}
		total = (first.TotalPages-1)*first.PageSize + len(lastJobs)
	}
	if start >= total {
		return &SearchResult{
			Jobs:       []JobSummary{},
			TotalCount: total,
			Page:       page,
			TotalPages: totalPages(total),
		}, nil
	}
	correctPr := start / first.PageSize
	offsetInPage := start % first.PageSize
	firstJobs := first.Jobs
	if correctPr != 0 {
		firstJobs, err = fetchPage(correctPr)
		if err != nil {
			return nil, err
		}
	}
	// Stitch further upstream pages while the slice starts mid-page or the
	// tenant page size is smaller than the unified pageSize.
	selected, err := stitchOffsetPages(firstJobs, offsetInPage, correctPr, first.PageSize, total, fetchPage)
	if err != nil {
		return nil, err
	}
	return &SearchResult{
		Jobs: mapSlice(selected, func(j icims.Job) JobSummary {
			return JobSummary{
				JobID:    j.ID,
				Title:    j.Title,
				Location: j.Location,
				PostedAt: parseDateLayouts(j.PostedAt, j.PostedAt, icimsTimeLayouts...),
				URL:      icims.JobURL(host, j.ID),
			}
		}),
		TotalCount: total,
		Page:       page,
		TotalPages: totalPages(total),
	}, nil
}

// Filters reports the portal's category and position-type selects, resolved
// per tenant at call time. Tenants that do not render a select simply omit
// that dimension.
func (a *ICIMSAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	host, _, err := a.resolveHost(slug)
	if err != nil {
		return nil, err
	}
	probe, err := icims.NewClient(a.baseURL(host), a.hc).Search(ctx, &icims.SearchRequest{})
	if err != nil {
		return nil, fmt.Errorf("icims: filters %q: %w", host, err)
	}
	fs := FilterSet{}
	for _, d := range []struct {
		key     string
		options []icims.SelectOption
	}{
		{"category", probe.Categories},
		{"positionType", probe.PositionTypes},
	} {
		if len(d.options) > 0 {
			fs[d.key] = mapSlice(d.options, func(o icims.SelectOption) string { return o.Label })
		}
	}
	return fs, nil
}

// icimsResolveFilters turns unified filter labels into the encoded option
// values the upstream expects. Unknown keys and values are teaching errors:
// the upstream silently ignores unrecognized encoded values and returns
// unfiltered results, so nothing unresolved may pass through.
func icimsResolveFilters(probe *icims.SearchResponse, filters FilterSet) ([]string, []string, error) {
	if len(filters) == 0 {
		return nil, nil, nil
	}
	valid := make(map[string]bool)
	byKey := make(map[string][]icims.SelectOption)
	for _, d := range []struct {
		key     string
		options []icims.SelectOption
	}{
		{"category", probe.Categories},
		{"positionType", probe.PositionTypes},
	} {
		if len(d.options) > 0 {
			valid[d.key] = true
			byKey[d.key] = d.options
		}
	}
	resolved := make(map[string][]string, len(filters))
	for key, values := range filters {
		options, ok := byKey[key]
		if !ok {
			return nil, nil, errUnknownFilterKey(key, valid)
		}
		vals, err := resolveFilterItems(key, values, options,
			func(o icims.SelectOption) string { return o.Label },
			func(o icims.SelectOption, in string) bool { return o.Value == in },
			func(o icims.SelectOption) string { return o.Value },
			false)
		if err != nil {
			return nil, nil, err
		}
		resolved[key] = vals
	}
	return resolved["category"], resolved["positionType"], nil
}

func (a *ICIMSAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	host, companyName, err := a.resolveHost(slug)
	if err != nil {
		return nil, err
	}
	d, err := icims.NewClient(a.baseURL(host), a.hc).JobDetail(ctx, jobID)
	if errors.Is(err, icims.ErrJobNotFound) {
		return nil, errJobNotFound("icims", slug, jobID)
	}
	if err != nil {
		return nil, fmt.Errorf("icims: fetch job %q for %q: %w", jobID, slug, err)
	}
	return &JobDetail{
		JobID:       jobID,
		Title:       d.Title,
		Company:     cmp.Or(companyName, d.Employer),
		Location:    d.Location,
		PostedAt:    parseDateLayouts(d.PostedAtRaw, d.PostedAtRaw, icimsTimeLayouts...),
		URL:         icims.JobURL(host, jobID),
		Description: htmlToText(d.DescriptionHTML),
	}, nil
}

// resolveHost returns the portal host and a display name (empty when the
// host is not on the curated roster).
func (a *ICIMSAdapter) resolveHost(slug string) (string, string, error) {
	key := strings.ToLower(strings.TrimSpace(slug))
	if c, ok := icims.CompaniesByHost[key]; ok {
		return c.Host, c.Name, nil
	}
	// Careers-URL path: accept any *.icims.com host even if uncurated.
	if strings.HasSuffix(key, ".icims.com") && key != "icims.com" {
		return key, "", nil
	}
	return "", "", fmt.Errorf("icims: unknown company %q; pass a roster career-portal host or a *.icims.com careers URL", slug)
}
