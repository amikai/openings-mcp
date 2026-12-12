// Package ats unifies the ATS-backed providers behind one company-parameterized search interface, so MCP
// clients name a company and never learn which ATS serves it.
package ats

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jaytaylor/html2text"
	"golang.org/x/sync/errgroup"
)

// pageSize is the fixed page size for every adapter. Workday caps limit at
// 20 on at least one tenant, so 20 is the largest safe uniform value.
const pageSize = 20

var _ = []Adapter{
	(*ADPMyJobsAdapter)(nil),
	(*AshbyAdapter)(nil),
	(*AvatureAdapter)(nil),
	(*BambooHRAdapter)(nil),
	(*DayforceAdapter)(nil),
	(*EightfoldAdapter)(nil),
	(*EngageAdapter)(nil),
	(*GreenhouseAdapter)(nil),
	(*HerpAdapter)(nil),
	(*HrmosAdapter)(nil),
	(*ICIMSAdapter)(nil),
	(*JoinAdapter)(nil),
	(*LeverAdapter)(nil),
	(*MokaHRAdapter)(nil),
	(*OracleAdapter)(nil),
	(*RecruiteeAdapter)(nil),
	(*RipplingAdapter)(nil),
	(*SmartRecruitersAdapter)(nil),
	(*SuccessFactorsAdapter)(nil),
	(*TeamtailorAdapter)(nil),
	(*UltiProAdapter)(nil),
	(*WorkableAdapter)(nil),
	(*WorkdayAdapter)(nil),
}

var commonReservedHosts = map[string]bool{
	"api": true, "app": true, "assets": true, "docs": true, "images": true,
	"integrations": true, "partner": true, "support": true, "trust": true, "www": true,
}

// Adapter is one ATS's implementation of the unified search interface.
// Methods address a company by slug: either one declared by [Adapter.Roster]
// and indexed by [Registry], or one the adapter itself minted via
// [Adapter.ParseCareersURL] for careers-URL input.
type Adapter interface {
	// Name reports the provider key used in registry diagnostics and URL guidance.
	Name() string
	// Roster lists every curated company on this ATS.
	Roster() []CompanyInfo
	// ParseCareersURL recognizes a careers URL for this ATS and returns a slug
	// accepted by [Adapter.Search], [Adapter.Filters], and [Adapter.Detail].
	// For curated companies, it returns [CompanyInfo.Slug]. For example,
	// Workday returns a canonical careers URL for unlisted tenants, since a
	// tenant name alone cannot identify its site. It returns ("", false) when
	// u is not a careers URL for this ATS.
	ParseCareersURL(u *url.URL) (slug string, ok bool)
	// CareersURL renders the public careers page for a curated company.
	// slug must come from [Adapter.Roster]; it returns ok=false when this ATS
	// has no stable public URL for that company.
	CareersURL(slug string) (url string, ok bool)
	// Search returns one page of jobs for the company identified by slug.
	// Pass a result's [JobSummary.JobID] and the same slug to [Adapter.Detail].
	Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error)
	// Filters returns the filter dimensions and values available for the company
	// identified by slug. Pass its keys and values through
	// [SearchParams.Filters] on a later call to [Adapter.Search].
	Filters(ctx context.Context, slug string) (FilterSet, error)
	// Detail returns the full posting identified by [JobSummary.JobID].
	// jobID must come from an [Adapter.Search] performed with the same slug.
	Detail(ctx context.Context, slug, jobID string) (*JobDetail, error)
}

// CompanyInfo is one company as the registry sees it: enough to resolve a
// user-supplied name to (adapter, slug). Connection config (Workday
// tenant/instance/site etc.) stays inside each adapter, looked up by slug.
type CompanyInfo struct {
	Slug string // unique key; the provider roster's tenant/site/board slug
	Name string // display name; the resolver also matches on it
}

// SearchParams are the unified search inputs. Semantics are identical
// across adapters; how each maps them upstream is the adapter's business.
type SearchParams struct {
	// Query searches titles, skills, and technology. It excludes locations.
	Query string
	// Location performs a fuzzy text match. Full-dump adapters use their remote
	// fields for "remote".
	Location string
	// Filters uses keys and values returned by [Adapter.Filters]. Values within
	// a key use OR semantics; different keys use AND semantics.
	Filters FilterSet
	// Page is 1-based. Values below 1 request page 1.
	Page int
}

type SearchResult struct {
	Jobs       []JobSummary
	TotalCount int
	Page       int
	TotalPages int
}

// JobSummary carries summary fields only; [Adapter.Detail] returns the full
// description, keeping search responses small for the LLM.
type JobSummary struct {
	// JobID is the provider-native value accepted by [Adapter.Detail], such as
	// a Workday externalPath, Lever UUID, or Ashby ID.
	JobID    string
	Title    string
	Location string
	// PostedAt is an ISO 8601 date when the upstream provides one; otherwise,
	// it is the upstream's raw text.
	PostedAt string
	// URL is the human-clickable posting page.
	URL string
}

// FilterSet maps a filter dimension to display labels accepted by
// [SearchParams.Filters]. Values are tenant-specific and discovered through
// [Adapter.Filters].
type FilterSet map[string][]string

// JobDetail is one full posting returned by [Adapter.Detail], with its
// description normalized to plain text.
type JobDetail struct {
	JobID       string
	Title       string
	Company     string
	Location    string
	PostedAt    string
	URL         string
	Description string
}

// clampPage and totalPages enforce 1-based pages, pageSize, and ceil-div
// totals.
func clampPage(p int) int { return max(p, 1) }

func totalPages(total int) int { return (total + pageSize - 1) / pageSize }

func checkPageOffset(provider string, page int) (int, int, error) {
	page = clampPage(page)
	if page-1 > math.MaxInt/pageSize {
		return 0, 0, fmt.Errorf("%s: page %d is too large; retry with a smaller page", provider, page)
	}
	return page, (page - 1) * pageSize, nil
}

// isoDate renders the unified PostedAt format for upstreams that provide a
// real timestamp.
func isoDate(t time.Time) string {
	if t.IsZero() {
		return ""
	}
	return t.UTC().Format("2006-01-02")
}

func parseTimeLayouts(raw string, layouts ...string) (time.Time, bool) {
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			return t, true
		}
	}
	return time.Time{}, false
}

func parseDateLayouts(raw, fallback string, layouts ...string) string {
	if t, ok := parseTimeLayouts(raw, layouts...); ok {
		return isoDate(t)
	}
	return fallback
}

func rosterInfos[T any](cs []T, slug, name func(T) string) []CompanyInfo {
	return mapSlice(cs, func(c T) CompanyInfo { return CompanyInfo{slug(c), name(c)} })
}

func careersURL[T any](idx map[string]T, key string, urlFn func(T) string) (string, bool) {
	if c, ok := idx[key]; ok {
		return urlFn(c), true
	}
	return "", false
}

func mapSlice[S, D any](in []S, fn func(S) D) []D {
	out := make([]D, len(in))
	for i, v := range in {
		out[i] = fn(v)
	}
	return out
}

type metaAdapter struct {
	name     string
	roster   []CompanyInfo
	careers  func(string) (string, bool)
	parseURL func(*url.URL) (string, bool)
}

func (m *metaAdapter) Name() string                              { return m.name }
func (m *metaAdapter) Roster() []CompanyInfo                     { return slices.Clone(m.roster) }
func (m *metaAdapter) CareersURL(s string) (string, bool)        { return m.careers(s) }
func (m *metaAdapter) ParseCareersURL(u *url.URL) (string, bool) { return m.parseURL(u) }

func newRosterMeta[T any](
	name string,
	cs []T,
	idx map[string]T,
	slug, cName, cURL func(T) string,
	lowerKey bool,
	parseURL func(*url.URL) (string, bool),
) metaAdapter {
	return metaAdapter{
		name:   name,
		roster: rosterInfos(cs, slug, cName),
		careers: func(s string) (string, bool) {
			if lowerKey {
				s = strings.ToLower(s)
			}
			return careersURL(idx, s, cURL)
		},
		parseURL: parseURL,
	}
}

type dumpAdapter struct {
	metaAdapter
	dumpCache       *DumpCache
	normSlug        func(string) string
	load            func(context.Context, string) ([]dumpJob, any, error)
	detailCompany   func(string) string
	useAllLocations bool
}

func newSimpleDumpAdapter(
	meta metaAdapter,
	cache *DumpCache,
	normSlug func(string) string,
	load func(context.Context, string) ([]dumpJob, error),
) dumpAdapter {
	return dumpAdapter{
		metaAdapter: meta,
		dumpCache:   cache,
		normSlug:    normSlug,
		load: func(ctx context.Context, slug string) ([]dumpJob, any, error) {
			jobs, err := load(ctx, slug)
			return jobs, nil, err
		},
	}
}

func (d *dumpAdapter) dump(ctx context.Context, slug string) ([]dumpJob, any, error) {
	if d.normSlug != nil {
		slug = d.normSlug(slug)
	}
	return d.dumpCache.getOrLoadDump(ctx, d.name, slug, func(ctx context.Context) ([]dumpJob, any, error) {
		return d.load(ctx, slug)
	})
}

func (d *dumpAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	jobs, _, err := d.dump(ctx, slug)
	if err != nil {
		return nil, err
	}
	return searchDump(jobs, p)
}

func (d *dumpAdapter) Filters(ctx context.Context, slug string) (FilterSet, error) {
	jobs, _, err := d.dump(ctx, slug)
	if err != nil {
		return nil, err
	}
	return distinctFilters(jobs), nil
}

func (d *dumpAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	jobs, _, err := d.dump(ctx, slug)
	if err != nil {
		return nil, err
	}
	return detailFromDump(jobs, d.name, slug, jobID, d.detailCompany(slug), d.useAllLocations)
}

func detailFromDump(jobs []dumpJob, provider, slug, jobID, company string, useAllLocations bool) (*JobDetail, error) {
	for _, j := range jobs {
		if j.summary.JobID != jobID {
			continue
		}
		loc := j.summary.Location
		if useAllLocations && j.locations != "" {
			loc = j.locations
		}
		return &JobDetail{
			JobID:       jobID,
			Title:       j.summary.Title,
			Company:     company,
			Location:    loc,
			PostedAt:    j.summary.PostedAt,
			URL:         j.summary.URL,
			Description: j.description,
		}, nil
	}
	return nil, errJobNotFound(provider, slug, jobID)
}

func enrichDumpDescriptions(
	ctx context.Context,
	jobs []dumpJob,
	limit int,
	fetch func(context.Context, string) (string, error),
) error {
	if len(jobs) == 0 {
		return nil
	}
	g, gCtx := errgroup.WithContext(ctx)
	g.SetLimit(limit)
	for i := range jobs {
		g.Go(func() error {
			desc, err := fetch(gCtx, jobs[i].summary.JobID)
			if err == nil {
				jobs[i].description = desc
			}
			return err
		})
	}
	return g.Wait()
}

func stitchOffsetPages[T any](
	first []T,
	offsetInPage, firstIdx, upSize, total int,
	fetch func(int) ([]T, error),
) ([]T, error) {
	var out []T
	if offsetInPage < len(first) {
		out = append(out, first[offsetInPage:]...)
	}
	for next := firstIdx + 1; len(out) < pageSize && next*upSize < total; next++ {
		more, err := fetch(next)
		if err != nil {
			return nil, err
		}
		out = append(out, more...)
	}
	return out[:min(len(out), pageSize)], nil
}

func errJobNotFound(provider, slug, jobID string) error {
	return fmt.Errorf("%s: job %q not found for company %q; pass a job_id exactly as returned by the job search", provider, jobID, slug)
}

func errNotFoundUpstream(provider, kind, slug string) error {
	return fmt.Errorf("%s: %s %q not found upstream", provider, kind, slug)
}

func htmlToText(s string) string {
	if s != "" {
		if text, err := html2text.FromString(s, html2text.Options{}); err == nil {
			return text
		}
	}
	return s
}

func htmlToTextErr(s string) (string, error) { return html2text.FromString(s, html2text.Options{}) }

func containsAnyFold(s string, needles []string) bool {
	s = strings.ToLower(s)
	return slices.ContainsFunc(needles, func(n string) bool { return strings.Contains(s, strings.ToLower(n)) })
}

func joinNonEmpty(sep string, parts ...string) string {
	var kept []string
	for _, p := range parts {
		if strings.TrimSpace(p) != "" {
			kept = append(kept, p)
		}
	}
	return strings.Join(kept, sep)
}

func appendDistinct(values []string, value string) []string {
	if value = strings.TrimSpace(value); value == "" || slices.Contains(values, value) {
		return values
	}
	return append(values, value)
}

func setField(fields map[string][]string, key string, vals ...string) {
	var kept []string
	for _, v := range vals {
		if v != "" {
			kept = append(kept, v)
		}
	}
	if len(kept) > 0 {
		fields[key] = kept
	}
}

func writeTextSection(b *strings.Builder, label, body string) {
	if strings.TrimSpace(body) == "" {
		return
	}
	if b.Len() > 0 {
		b.WriteString("\n\n")
	}
	b.WriteString(label + "\n" + body)
}

func matchHostSlugFn(re *regexp.Regexp, reserved map[string]bool) func(*url.URL) (string, bool) {
	return func(u *url.URL) (string, bool) {
		m := re.FindStringSubmatch(strings.ToLower(u.Hostname()))
		if m == nil {
			return "", false
		}
		if slug := namedGroup(re, m, "slug"); slug != "" && !reserved[slug] {
			return slug, true
		}
		return "", false
	}
}

func fmtBaseURL(tpl string) func(string) string {
	return func(s string) string { return fmt.Sprintf(tpl, s) }
}

func matchURLSlug(re *regexp.Regexp, lower bool) func(*url.URL) (string, bool) {
	return func(u *url.URL) (string, bool) {
		slug, ok := matchCareersSlug(re, u)
		if lower && ok {
			return strings.ToLower(slug), true
		}
		return slug, ok
	}
}
