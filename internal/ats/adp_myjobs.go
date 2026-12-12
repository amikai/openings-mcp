package ats

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/amikai/openings-mcp/internal/provider/adp_myjobs"
)

var (
	_ Adapter = (*ADPMyJobsAdapter)(nil)
	// adpMyJobsCareersURLRE matches public MyJobs board URLs and captures the
	// tenant slug (first path segment).
	//
	// Examples (host + path):
	//   - myjobs.adp.com/guitarcenterexternal
	//   - myjobs.adp.com/guitarcenterexternal/cx/job/123
	adpMyJobsCareersURLRE = regexp.MustCompile(`(?i)^myjobs\.adp\.com/(?P<slug>[^/]+)`)
)

// ADPMyJobsAdapter serves public ADP MyJobs career boards (myjobs.adp.com).
// Keyword search uses the upstream OData $search parameter with server-side
// pagination, and filters use the tenant's own dimensions, both applied in the
// same request. Nothing is matched locally and no board dump is needed.
//
// The dimensions are whatever the tenant configured — State and City on one
// board, Store or Brand or Compensation Range on another — so [Adapter.Filters]
// reports them per company and [SearchParams.Location] is not supported: a
// board that files its jobs by store cannot answer a free-text place.
// Workforce Now (workforcenow.adp.com) is out of scope (future adp_wfn).
type ADPMyJobsAdapter struct {
	metaAdapter
	hc          *http.Client
	careerBase  string
	listingBase string
	dumpCache   *DumpCache
}

// NewADPMyJobsAdapter builds an adapter using the shared HTTP client.
// dumpCache is reused to hold each board's filter catalog rather than any board
// dump (see facets); nil disables that caching without changing behaviour.
func NewADPMyJobsAdapter(hc *http.Client, dumpCache *DumpCache) *ADPMyJobsAdapter {
	if hc == nil {
		hc = http.DefaultClient
	}
	return &ADPMyJobsAdapter{
		metaAdapter: newRosterMeta("adp_myjobs", adp_myjobs.Companies, adp_myjobs.CompaniesBySlug,
			func(c adp_myjobs.Company) string { return c.Slug },
			func(c adp_myjobs.Company) string { return c.Name },
			adp_myjobs.Company.CareersURL, true, func(u *url.URL) (string, bool) {
				slug, ok := matchCareersSlug(adpMyJobsCareersURLRE, u)
				if !ok || strings.EqualFold(slug, "public") {
					return "", false
				}
				return strings.ToLower(slug), true
			}),
		hc:          hc,
		careerBase:  adp_myjobs.DefaultCareerSiteBase,
		listingBase: adp_myjobs.DefaultListingBase,
		dumpCache:   dumpCache,
	}
}

func (a *ADPMyJobsAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	slug = strings.ToLower(slug)
	// Every board files its jobs by its own dimensions, and several file them
	// by store rather than by place, so there is nothing a free-text location
	// could be matched against without reading the whole board.
	if loc := strings.TrimSpace(p.Location); loc != "" {
		return nil, fmt.Errorf(
			"adp_myjobs: location is not supported; call get_filters_by_company and pass one of its dimensions through filters instead (location %q)",
			loc,
		)
	}
	var customFilters []adp_myjobs.CustomFilter
	if len(p.Filters) > 0 {
		facets, err := a.facets(ctx, slug)
		if err != nil {
			return nil, err
		}
		if customFilters, err = facets.resolve(p.Filters); err != nil {
			return nil, err
		}
	}
	page := clampPage(p.Page)
	res, err := a.client().ListJobRequisitions(ctx, slug, adp_myjobs.ListParams{
		Search:        strings.TrimSpace(p.Query),
		CustomFilters: customFilters,
		Skip:          (page - 1) * pageSize,
		Top:           pageSize,
	})
	if err != nil {
		return nil, fmt.Errorf("adp_myjobs: search %q: %w", slug, err)
	}
	var jobs []JobSummary
	for _, r := range res.JobRequisitions {
		if id := r.ReqIDString(); id != "" {
			t, _ := r.PostedTime()
			jobs = append(jobs, JobSummary{
				JobID:    id,
				Title:    r.Title(),
				Location: r.PrimaryLocation(),
				PostedAt: isoDate(t),
				URL:      adp_myjobs.ApplyURL(slug, id),
			})
		}
	}
	return &SearchResult{
		Jobs:       jobs,
		TotalCount: res.Count,
		Page:       page,
		TotalPages: totalPages(res.Count),
	}, nil
}

func (a *ADPMyJobsAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	facets, err := a.facets(ctx, strings.ToLower(slug))
	if err != nil {
		return nil, err
	}
	return maps.Clone(facets.labels), nil
}

// adpFacets is one board's filter dimensions, in both directions: the labels
// and values published to callers, and the slot code plus canonical spelling
// each of them has to be translated back into before it can be sent upstream.
type adpFacets struct {
	fields map[string]string            // key -> slot code ("FIELD1")
	labels FilterSet                    // key -> published values
	values map[string]map[string]string // key -> lowercased value -> canonical value
}

// resolve turns caller-supplied filters into upstream clauses, rejecting
// anything it cannot translate. Both rejections matter: an unknown slot code is
// answered with the whole unfiltered board, and a value whose case is off is
// answered with no jobs at all, so neither may be forwarded unchecked.
func (f *adpFacets) resolve(filters FilterSet) ([]adp_myjobs.CustomFilter, error) {
	valid := make(map[string]bool, len(f.labels))
	for key := range f.labels {
		valid[key] = true
	}
	out := make([]adp_myjobs.CustomFilter, 0, len(filters))
	for _, key := range slices.Sorted(maps.Keys(filters)) {
		if !valid[key] {
			return nil, errUnknownFilterKey(key, valid)
		}
		values := filters[key]
		// Upstream has no OR: "a || b" matches nothing and "(a or b)" is
		// dropped in favour of the whole board, so a second value cannot be
		// expressed and must not be silently ignored either.
		if len(values) > 1 {
			return nil, fmt.Errorf(
				"adp_myjobs: filter %q takes one value per search, got %d (%s); search each separately",
				key, len(values), strings.Join(values, ", "),
			)
		}
		canonical, ok := f.values[key][strings.ToLower(strings.TrimSpace(values[0]))]
		if !ok {
			return nil, errFilterValueNotFound(key, values[0], f.labels[key])
		}
		out = append(out, adp_myjobs.CustomFilter{Field: f.fields[key], Value: canonical})
	}
	return out, nil
}

// facets returns the board's cached filter catalog, fetching it once per slug.
// It borrows [DumpCache] only for the per-slug keying, TTL and size bound and
// stores the catalog in the side channel with nil jobs; no board is dumped.
// --dump-cache-ttl therefore also governs how often the catalog is refetched.
// A miss or eviction just refetches, and a nil cache is fine.
func (a *ADPMyJobsAdapter) facets(ctx context.Context, slug string) (*adpFacets, error) {
	_, side, err := a.dumpCache.getOrLoadDump(ctx, a.name, slug, func(ctx context.Context) ([]dumpJob, any, error) {
		catalog, err := a.client().GetCustomFilters(ctx, slug)
		if err != nil {
			return nil, nil, err
		}
		f := &adpFacets{
			fields: make(map[string]string),
			labels: FilterSet{},
			values: make(map[string]map[string]string),
		}
		for _, category := range catalog.FilterList {
			if strings.TrimSpace(category.Category) == "" || len(category.FilterList) == 0 {
				continue
			}
			baseKey := adpFilterKey(category.CategoryLabel, category.Category)
			key := baseKey
			// A board may configure two dimensions under one label, and they are
			// not interchangeable -- Guitar Center's second "Location" carries 188
			// stores the first one never lists -- so the later one is suffixed
			// rather than dropped.
			for n := 2; f.fields[key] != ""; n++ {
				key = fmt.Sprintf("%s_%d", baseKey, n)
			}
			var labels []string
			canonical := make(map[string]string, len(category.FilterList))
			for _, v := range category.FilterList {
				value := strings.TrimSpace(v.Value)
				if value == "" {
					continue
				}
				label := cmp.Or(strings.TrimSpace(v.Label), value)
				labels = append(labels, label)
				canonical[strings.ToLower(value)] = value
				canonical[strings.ToLower(label)] = value
			}
			if len(labels) > 0 {
				f.fields[key] = category.Category
				f.labels[key] = labels
				f.values[key] = canonical
			}
		}
		return nil, f, nil
	})
	if err != nil {
		return nil, err
	}
	facets, ok := side.(*adpFacets)
	if !ok {
		return nil, fmt.Errorf("adp_myjobs: filter cache for %q has an invalid value", slug)
	}
	return facets, nil
}

// adpFilterKey normalizes a tenant's display label into a filter key, falling
// back to the slot code for a label that normalizes to nothing.
func adpFilterKey(label, category string) string {
	key := strings.Map(func(r rune) rune {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return unicode.ToLower(r)
		}
		return '_'
	}, strings.TrimSpace(label))
	for strings.Contains(key, "__") {
		key = strings.ReplaceAll(key, "__", "_")
	}
	return cmp.Or(strings.Trim(key, "_"), strings.ToLower(category))
}

func (a *ADPMyJobsAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	slug = strings.ToLower(slug)
	r, err := a.client().GetJobRequisition(ctx, slug, strings.TrimSpace(jobID))
	if err != nil {
		return nil, err
	}
	t, _ := r.PostedTime()
	return &JobDetail{
		JobID:       r.ReqIDString(),
		Title:       r.Title(),
		Company:     cmp.Or(adp_myjobs.CompaniesBySlug[slug].Name, slug),
		Location:    r.PrimaryLocation(),
		PostedAt:    isoDate(t),
		URL:         adp_myjobs.ApplyURL(slug, r.ReqIDString()),
		Description: htmlToText(joinNonEmpty("\n", r.JobDescription, r.JobQualifications)),
	}, nil
}

func (a *ADPMyJobsAdapter) client() *adp_myjobs.Client {
	return adp_myjobs.NewClient(adp_myjobs.Config{
		HTTPClient:     a.hc,
		CareerSiteBase: a.careerBase,
		ListingBase:    a.listingBase,
	})
}
