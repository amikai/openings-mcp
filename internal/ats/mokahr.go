package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/sync/errgroup"

	"github.com/amikai/openings-mcp/internal/provider/mokahr"
)

var (
	// mokaHRCareersURLRE matches MokaHR careers-site URLs and captures
	// "<org>/<siteId>" as one slug. Both segments are required: a tenant can own
	// several sites with different job sets, so the tenant alone does not
	// identify one, and ParseCareersURL cannot follow the redirect that a bare
	// /social-recruitment/<org> URL answers with.
	//
	// Examples (hostname + escaped path):
	//   - app.mokahr.com/social-recruitment/high-flyer/140576
	//   - app.mokahr.com/social-recruitment/high-flyer/140576#/job/7dcd6fde-...
	//   - app.mokahr.com/campus_apply/moka/118263
	mokaHRCareersURLRE = regexp.MustCompile(
		`(?i)^app\.mokahr\.com/(?:social-recruitment|campus[_-](?:apply|recruitment))/(?P<slug>[^/]+/[0-9]+)`,
	)

	// mokaHRTimeLayouts are MokaHR's zone-less wall-clock stamps: seconds
	// precision on createdAt/publishedAt, minutes on openedAt.
	mokaHRTimeLayouts = []string{"2006-01-02T15:04:05", "2006-01-02T15:04"}
)

const (
	// mokaHRDumpPageSize is the largest page MokaHR serves; 60 is rejected.
	mokaHRDumpPageSize = 50
	// maxMokaHRCandidates bounds the local-search path. The largest roster
	// board is around 1300 postings, so real tenants fit; anything past this
	// is told to narrow with the server-side filters instead.
	maxMokaHRCandidates = 2000
	// mokaHRDumpConcurrency parallelizes the full-board read. The first page
	// reports the total, so every later offset is known at once and their
	// requests do not have to queue behind each other; on the slowest roster
	// tenant that is the difference between ~17s and ~4s.
	mokaHRDumpConcurrency = 8
)

// MokaHRAdapter serves MokaHR-hosted careers sites. Structured filters
// (city, category) run server-side. Text search does not: MokaHR's keyword
// parameter matches job titles only, so honoring the unified Query semantics
// means pulling the filtered board and matching locally. The list endpoint
// already carries every posting's full description, so that dump needs no
// per-job requests.
type MokaHRAdapter struct {
	metaAdapter
	client *mokahr.JobsClient
	// dumpPageSize is mokaHRDumpPageSize outside tests, which set it small so
	// the captured fixtures span several pages.
	dumpPageSize int
}

func NewMokaHRAdapter(baseURL string, hc *http.Client) (*MokaHRAdapter, error) {
	c, err := mokahr.NewJobsClient(baseURL, hc)
	if err != nil {
		return nil, err
	}
	return &MokaHRAdapter{
		metaAdapter: newRosterMeta("mokahr", mokahr.Companies, mokahr.CompaniesBySlug,
			func(c mokahr.Company) string { return strings.ToLower(c.Slug()) },
			func(c mokahr.Company) string { return c.Name },
			mokahr.Company.CareersURL, true, matchURLSlug(mokaHRCareersURLRE, true)),
		client:       c,
		dumpPageSize: mokaHRDumpPageSize,
	}, nil
}

// mokaHRSite is a resolved slug: the tenant and careers site to query, plus
// the display name to report. Sites outside the roster carry no name, so the
// tenant slug stands in.
type mokaHRSite struct {
	org  string
	site string
	name string
}

func resolveMokaHRSite(slug string) (mokaHRSite, error) {
	key := strings.ToLower(strings.TrimSpace(slug))
	if c, ok := mokahr.CompaniesBySlug[key]; ok {
		return mokaHRSite{
			org:  c.Org,
			site: c.Site,
			name: c.Name,
		}, nil
	}
	if org, site, ok := strings.Cut(key, "/"); ok && org != "" && site != "" {
		return mokaHRSite{
			org:  org,
			site: site,
			name: org,
		}, nil
	}
	return mokaHRSite{}, fmt.Errorf(
		"mokahr: unknown company %q; pass a roster slug or an app.mokahr.com careers URL including its site id, "+
			"e.g. https://app.mokahr.com/social-recruitment/high-flyer/140576",
		slug,
	)
}

func (a *MokaHRAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	site, err := resolveMokaHRSite(slug)
	if err != nil {
		return nil, err
	}
	facets, err := a.facets(ctx, site)
	if err != nil {
		if len(p.Filters) > 0 {
			return nil, err
		}
		facets = &mokaHRFacets{}
	}
	req := mokahr.ListJobsRequest{OrgId: site.org, SiteId: site.site}
	if err := facets.apply(p.Filters, &req); err != nil {
		return nil, err
	}
	query := strings.TrimSpace(p.Query)
	location := strings.TrimSpace(p.Location)
	// A place the site itself publishes is resolved upstream rather than
	// matched locally. That is exact, it narrows the board before it is
	// read, and it is the only thing that works on a tenant whose postings
	// carry no locations at all.
	if ids, ok := facets.locationIDsFor(location); ok {
		req.LocationIds = append(req.LocationIds, ids...)
		location = ""
	}
	// Cheap path when no local text matching is needed: one job request, and
	// the upstream total and pagination stay exact.
	if query == "" && location == "" {
		page, offset, err := checkPageOffset("mokahr", p.Page)
		if err != nil {
			return nil, err
		}
		req.Limit = mokahr.NewOptInt(pageSize)
		req.Offset = mokahr.NewOptInt(offset)
		req.NeedStat = mokahr.NewOptBool(true)
		list, err := a.client.ListJobs(ctx, req)
		if err != nil {
			return nil, mokaHRError(site, err)
		}
		total := list.JobStats.Value.Total.Or(len(list.Jobs))
		return &SearchResult{
			Jobs:       mapSlice(list.Jobs, func(j mokahr.Job) JobSummary { return mokaHRSummary(site, facets, j) }),
			TotalCount: total,
			Page:       page,
			TotalPages: totalPages(total),
		}, nil
	}
	// Pull the board left by the server-side filters and apply the unified
	// Query and Location semantics locally, because MokaHR's own keyword
	// parameter ignores descriptions.
	pages, err := a.readMokaHRBoard(ctx, site, req)
	if err != nil {
		return nil, err
	}
	var jobs []dumpJob
	located := false
	for _, pg := range pages {
		for _, j := range pg {
			jobs = append(jobs, mokaHRDumpJob(site, facets, j))
			located = located || len(j.Locations.Or(nil)) > 0
		}
	}
	// Some tenants keep workplaces off the list endpoint entirely. Matching a
	// location locally against a board that publishes none would answer "no
	// such jobs" when the truth is "this board cannot answer that here".
	if location != "" && !located && len(jobs) > 0 {
		return nil, fmt.Errorf(
			"mokahr: %q does not publish per-job locations in its listing, so it cannot be searched by location; "+
				"drop the location, or use a city filter if get_filters reports one",
			site.name,
		)
	}
	return searchDump(jobs, SearchParams{
		Query:    query,
		Location: location,
		Page:     p.Page,
	})
}

// readMokaHRBoard returns every posting the request selects, one slice per
// upstream page. The first page is fetched alone because only it reveals the
// board's size; the rest go out together, since offset paging makes each of
// them independent.
func (a *MokaHRAdapter) readMokaHRBoard(
	ctx context.Context,
	site mokaHRSite,
	req mokahr.ListJobsRequest,
) ([][]mokahr.Job, error) {
	ps := cmp.Or(a.dumpPageSize, mokaHRDumpPageSize)
	fetch := func(gCtx context.Context, off int) (*mokahr.JobList, error) {
		r := req
		r.Limit = mokahr.NewOptInt(ps)
		r.NeedStat = mokahr.NewOptBool(true)
		r.Offset = mokahr.NewOptInt(off)
		res, err := a.client.ListJobs(gCtx, r)
		if err != nil {
			return nil, mokaHRError(site, err)
		}
		return res, nil
	}
	first, err := fetch(ctx, 0)
	if err != nil {
		return nil, err
	}
	tooMany := func(n int) error {
		return fmt.Errorf(
			"mokahr: %q has %d postings, too many to text-search at once; narrow it first with a city or category filter",
			site.name, n,
		)
	}
	total, hasTotal := first.JobStats.Value.Total.Get()
	if hasTotal && total > maxMokaHRCandidates {
		return nil, tooMany(total)
	}
	// MokaHR answers with min(limit, remaining), so a short page is the last
	// one. Trusting that keeps every later offset a clean multiple of the
	// page size, with no gap to fall through if the total disagrees.
	if len(first.Jobs) < ps {
		return [][]mokahr.Job{first.Jobs}, nil
	}
	// Missing/zero total on a full page means unknown board size; walk sequentially rather than truncating.
	// A full page with no usable total says nothing about how much follows.
	// The schema makes the total optional, and dropping needStat degrades it
	// to 0 rather than omitting it, so both shapes have to mean "unknown" —
	// treating either as the board size would stop the read after one page
	// and silently answer from a fraction of the board.
	if !hasTotal || total <= 0 {
		pages := [][]mokahr.Job{first.Jobs}
		read := len(first.Jobs)
		for off := ps; ; off += ps {
			if read > maxMokaHRCandidates {
				return nil, tooMany(read)
			}
			list, err := fetch(ctx, off)
			if err != nil {
				return nil, err
			}
			if len(list.Jobs) == 0 {
				return pages, nil
			}
			pages = append(pages, list.Jobs)
			read += len(list.Jobs)
			if len(list.Jobs) < ps {
				return pages, nil
			}
		}
	}
	pages := make([][]mokahr.Job, mokaHRPageCount(total, ps))
	pages[0] = first.Jobs
	if len(pages) == 1 {
		return pages, nil
	}
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(mokaHRDumpConcurrency)
	for i := 1; i < len(pages); i++ {
		g.Go(func() error {
			list, err := fetch(gCtx, i*ps)
			if err == nil {
				pages[i] = list.Jobs
			}
			return err
		})
	}
	return pages, g.Wait()
}

// mokaHRPageCount is how many upstream pages a board of total postings
// occupies. It never returns zero: the first page has already been fetched by
// the time the count is needed, so there is always one page to hold it, even
// for an empty board or a total upstream declines to report.
func mokaHRPageCount(total, ps int) int {
	if total <= 0 || ps <= 0 {
		return 1
	}
	return max(1, (total+ps-1)/ps)
}

func (a *MokaHRAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	site, err := resolveMokaHRSite(slug)
	if err != nil {
		return nil, err
	}
	facets, err := a.facets(ctx, site)
	if err != nil {
		return nil, err
	}
	fs := FilterSet{}
	if len(facets.cityLabels) > 0 {
		fs["city"] = slices.Clone(facets.cityLabels)
	}
	if len(facets.categoryLabels) > 0 {
		fs["category"] = slices.Clone(facets.categoryLabels)
	}
	return fs, nil
}

func (a *MokaHRAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	site, err := resolveMokaHRSite(slug)
	if err != nil {
		return nil, err
	}
	// The same facets the search path uses, so a workplace the listing also
	// carries reads identically in both. On the tenants that keep workplaces
	// off the listing there is nothing to agree with: search shows no place
	// and this is the only call that knows one.
	facets, err := a.facets(ctx, site)
	if err != nil {
		facets = &mokaHRFacets{}
	}
	d, err := a.client.GetJob(ctx, mokahr.GetJobRequest{
		OrgId:  site.org,
		SiteId: site.site,
		JobId:  jobID,
	})
	if err != nil {
		var apiErr *mokahr.APIError
		if errors.As(err, &apiErr) && apiErr.Code == mokahr.CodeJobNotFound {
			return nil, errJobNotFound("mokahr", slug, jobID)
		}
		return nil, mokaHRError(site, err)
	}
	rawTime := d.OpenedAt.Or(d.PublishedAt.Or(d.CreatedAt.Or("")))
	return &JobDetail{
		JobID:       jobID,
		Title:       d.Title,
		Company:     site.name,
		Location:    mokaHRLocationDisplay(facets, d.Locations.Or(nil)),
		PostedAt:    parseDateLayouts(rawTime, rawTime, mokaHRTimeLayouts...),
		URL:         mokahr.JobURL(site.org, site.site, jobID),
		Description: htmlToText(d.JobDescription.Or("")),
	}, nil
}

// mokaHRFacets is one site's filter catalog: display labels, the upstream ids
// each maps to, and the reverse lookup from a posting's location id to the
// place it sits in. The reverse lookup is what makes a workplace render the
// same everywhere, since the facet honors the requested locale and the
// posting's own fields do not.
type mokaHRFacets struct {
	cityLabels     []string
	categoryLabels []string
	cityIDs        map[string][]int // lowercased label -> location ids
	categoryIDs    map[string][]int // lowercased label -> 职能 ids
	cityByLocation map[int]string   // location id -> city label
	provinceByLoc  map[int]string   // location id -> province label
	provinceIDs    map[string][]int // lowercased province label -> location ids
}

// locationIDsFor resolves a free-text place to the ids MokaHR filters on,
// matching a city first and then a province. It is what lets a location
// search work on a board whose postings carry no locations at all.
func (f *mokaHRFacets) locationIDsFor(place string) ([]int, bool) {
	key := strings.ToLower(strings.TrimSpace(place))
	if ids, ok := f.cityIDs[key]; ok {
		return ids, true
	}
	ids, ok := f.provinceIDs[key]
	return ids, ok
}

// facets fetches the catalog every read needs: it turns filter labels
// into the ids MokaHR takes, and it is the only thing that knows which city a
// posting's district sits in — a Hangzhou job reports "Gongshu" and nothing
// else. When no filter has to be resolved, a site that cannot report its
// facets still searches; it just falls back to district-level place names.
func (a *MokaHRAdapter) facets(ctx context.Context, site mokaHRSite) (*mokaHRFacets, error) {
	aggs, err := a.client.ListFilterAggregations(ctx, mokahr.SiteRef{OrgId: site.org, SiteId: site.site})
	if err != nil {
		return nil, mokaHRError(site, err)
	}
	f := &mokaHRFacets{
		cityIDs:        make(map[string][]int),
		categoryIDs:    make(map[string][]int),
		cityByLocation: make(map[int]string),
		provinceByLoc:  make(map[int]string),
		provinceIDs:    make(map[string][]int),
	}
	addLocRows := func(
		rawLabel string,
		rows []mokahr.LocationRow,
		idMap map[string][]int,
		byLoc map[int]string,
		labels *[]string,
	) {
		if label := strings.TrimSpace(rawLabel); label != "" {
			key := strings.ToLower(label)
			for _, row := range rows {
				if id, ok := row.ID.Get(); ok {
					if _, seen := idMap[key]; !seen && labels != nil {
						*labels = append(*labels, label)
					}
					idMap[key] = append(idMap[key], id)
					byLoc[id] = label
				}
			}
		}
	}
	sys := aggs.SystemFieldsAggregations.Value
	// A city covers several districts, so its filter value maps to every
	// location id underneath it. One with no ids is never offered: it could
	// only produce a filter that quietly matches the whole board.
	for _, city := range sys.LocationAggregation.Value.LocationList {
		addLocRows(city.Label.Or(city.ID.Or("")), city.LocationRows, f.cityIDs, f.cityByLocation, &f.cityLabels)
	}
	// Provinces come from their own aggregation. A municipality repeats
	// itself as both province and city, which the display dedupes.
	for _, prov := range sys.ProvinceAggregation.Value.ProvinceList {
		addLocRows(prov.Label.Or(prov.ID.Or("")), prov.LocationRows, f.provinceIDs, f.provinceByLoc, nil)
	}
	var walk func([]mokahr.ZhinengFacet)
	// 职能 is a two-level tree, and both levels are offered. A label that
	// appears at both collects every id it carries, which MokaHR ORs.
	walk = func(facets []mokahr.ZhinengFacet) {
		for _, z := range facets {
			if id, ok := z.ID.Get(); ok {
				if label := strings.TrimSpace(z.Label.Or("")); label != "" {
					key := strings.ToLower(label)
					if _, seen := f.categoryIDs[key]; !seen {
						f.categoryLabels = append(f.categoryLabels, label)
					}
					f.categoryIDs[key] = append(f.categoryIDs[key], id)
				}
			}
			walk(z.Children)
		}
	}
	walk(sys.ZhinengAggregation.Value.ZhinengList)
	slices.Sort(f.cityLabels)
	slices.Sort(f.categoryLabels)
	return f, nil
}

// apply maps filter labels onto the ids MokaHR takes. Values within a key OR
// together upstream, which is the unified semantics.
func (f *mokaHRFacets) apply(filters FilterSet, req *mokahr.ListJobsRequest) error {
	for key, values := range filters {
		ids, available, dst := f.cityIDs, f.cityLabels, &req.LocationIds
		switch key {
		case "city":
		case "category":
			ids, available, dst = f.categoryIDs, f.categoryLabels, &req.ZhinengIds
		default:
			return errUnknownFilterKey(key, map[string]bool{"city": true, "category": true})
		}
		for _, v := range values {
			matched, ok := ids[strings.ToLower(strings.TrimSpace(v))]
			if !ok {
				if len(available) == 0 {
					return fmt.Errorf("filter key %q has no values on this careers site; it publishes no filter dimensions at all", key)
				}
				return errFilterValueNotFound(key, v, available)
			}
			*dst = append(*dst, matched...)
		}
	}
	return nil
}

func mokaHRSummary(site mokaHRSite, facets *mokaHRFacets, j mokahr.Job) JobSummary {
	raw := j.OpenedAt.Or(j.CreatedAt.Or(""))
	return JobSummary{
		JobID:    j.ID,
		Title:    j.Title,
		Location: mokaHRLocationDisplay(facets, j.Locations.Or(nil)),
		PostedAt: parseDateLayouts(raw, raw, mokaHRTimeLayouts...),
		URL:      mokahr.JobURL(site.org, site.site, j.ID),
	}
}

func mokaHRDumpJob(site mokaHRSite, facets *mokaHRFacets, j mokahr.Job) dumpJob {
	fields := make(map[string][]string)
	var cities []string
	var searchParts []string
	for _, l := range j.Locations.Or(nil) {
		id := l.ID.Or(0)
		cities = appendDistinct(cities, cmp.Or(facets.cityByLocation[id], l.ProvinceName.Or(""), l.CityName.Or("")))
		for _, p := range []string{
			facets.cityByLocation[id],
			facets.provinceByLoc[id],
			l.CityName.Or(""),
			l.ProvinceName.Or(""),
			l.CountryDescription.Or(""),
			l.Country.Or(""),
		} {
			searchParts = appendDistinct(searchParts, p)
		}
	}
	setField(fields, "city", cities...)
	category := j.Zhineng.Value.Name.Or("")
	setField(fields, "category", category)
	posted, _ := parseTimeLayouts(j.OpenedAt.Or(j.CreatedAt.Or("")), mokaHRTimeLayouts...)
	return dumpJob{
		summary:     mokaHRSummary(site, facets, j),
		sortKey:     posted,
		orgUnit:     category,
		description: htmlToText(j.JobDescription.Or("")),
		locations:   strings.Join(searchParts, "; "),
		fields:      fields,
	}
}

// mokaHRLocationDisplay renders "City, Province, Country" per workplace,
// joined with "; ". Every component prefers the site's facet over the
// posting's own field, because the facet is the one source that answers the
// same way for a search hit and for the posting behind it.
func mokaHRLocationDisplay(facets *mokaHRFacets, locations []mokahr.Location) string {
	var places []string
	for _, l := range locations {
		id := l.ID.Or(0)
		var parts []string
		for _, p := range []string{
			cmp.Or(facets.cityByLocation[id], l.CityName.Or("")),
			cmp.Or(facets.provinceByLoc[id], l.ProvinceName.Or("")),
			// getJob answers with a Chinese country and the localized name
			// beside it; listJobs answers with only the localized one.
			cmp.Or(l.CountryDescription.Or(""), l.Country.Or("")),
		} {
			parts = appendDistinct(parts, p)
		}
		places = appendDistinct(places, strings.Join(parts, ", "))
	}
	// The two endpoints list a posting's workplaces in different orders, and
	// neither order carries meaning, so sorting is what makes one job read
	// the same way wherever it is rendered.
	slices.Sort(places)
	return strings.Join(places, "; ")
}

// mokaHRError names the site in errors from a provider that answers HTTP 200
// with a Chinese message for every failure, including unknown tenants.
func mokaHRError(site mokaHRSite, err error) error {
	var apiErr *mokahr.APIError
	if errors.As(err, &apiErr) && apiErr.Code == mokahr.CodeSiteNotFound {
		return fmt.Errorf("mokahr: careers site %s/%s not found upstream; check the org and site id in the careers URL", site.org, site.site)
	}
	return fmt.Errorf("mokahr: %q: %w", site.name, err)
}
