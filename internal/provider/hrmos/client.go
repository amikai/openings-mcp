// Package hrmos reads public HRMOS 採用 (job posting) listings and posting
// details from https://hrmos.co. HRMOS publishes no official API; this
// surface was reverse-engineered from live traffic against several tenants
// (2026-07-28). Both endpoints are server-side rendered HTML with no auth,
// cookie, header, or fingerprint gate.
//
// # Search: /pages/{slug}/jobs, a full dump
//
// There is no server-side keyword search — ?word=/?keyword=/?q= all return
// byte-identical responses — so a search is a full-dump fetch (Client.
// AllJobs) followed by client-side filtering, one layer up in
// internal/ats. A page carries at most 100 cassettes; p.pg-count's
// "全 N 件中 M 件 を表示しています" gives the true total N. A page past the
// last one is HTTP 200 with zero cassettes and no p.pg-count — but
// nav.pg-pagenation is still present and still lists the real page range,
// which is why AllJobs trusts the pager as its stop condition rather than
// probing for an empty page.
//
// Each cassette (li.pg-list-cassette) already carries the FULL job
// description as flattened plain text, not a truncated summary — unusual
// among this repo's HTML-scrape providers.
//
// # Facet nav: tenant-defined, tenant-optional, and not a function
//
// nav.sg-job-filters holds one table row per tenant-defined facet group
// (moneyforward: 雇用形態/職種/勤務地/求人言語（Language）/職種（詳細）;
// visional: 雇用形態/求人カテゴリー; the hrmos tenant: none — the nav is
// entirely absent). It is tenant-global, not page-scoped: byte-identical
// across every page of a tenant's dump, unlike its hidden per-option job-ID
// lists, which ARE page-scoped and use a different, unrelated numeric ID
// space than cassette URLs — unusable for filtering or counting.
//
// A facet option label does not map to a single group: on moneyforward,
// プロダクトマネージャー is a value under BOTH 職種 and 職種（詳細）. And a
// cassette's own chip can carry no facet option at all (マーケティングアシスタント
// appears on a job but in no group). [internal/ats.HrmosAdapter] resolves
// this by classifying each chip into every group that claims it and
// dropping the rest — see that package for the resulting search semantics.
//
// # Location: the sg-tag-location chip, not the facet groups
//
// Every cassette carries exactly one ul.sg-tags > li.sg-tag-location chip
// (verified across all 298 jobs of five captured tenant pages) holding a full
// street address, sometimes prefixed with a bracketed office label
// (e.g. ［渋谷本社］) and sometimes suffixed with "他(N)" meaning N further
// worksites the list page does not name — those appear only on the detail
// page, so list-derived locations are a lower bound. The chip element is
// always present but its text is not always filled in: employers who left the
// address blank render as <li class="sg-tag-location"></li>, so a job can have
// no location at all and will not match any location search. The list page carries
// no posted date and no remote signal anywhere (zero <time> elements, zero
// リモート/在宅/テレワーク/remote matches in chips or the facet nav across
// every tenant observed); such wording occurs only inside free JD prose.
//
// # Detail: /pages/{slug}/jobs/{id}
//
// The detail page embeds exactly one schema.org JobPosting JSON-LD block,
// stable across every mid-career tenant observed:
// @context @type baseSalary datePosted description employmentType
// hiringOrganization identifier jobLocation title validThrough — notably no
// "url" key. jobLocation is always a list of Place{address: PostalAddress}.
// baseSalary is null when the tenant wrote 応相談 (negotiable) instead of a
// figure, otherwise a full MonetaryAmount{currency, value:{minValue,
// maxValue, unitText}}.
//
// section.pg-descriptions appears twice per detail page: the job's own
// condition table (職種/募集ポジション, 雇用形態, 給与, 勤務地, ...) and the
// employer's 会社情報 table. Client.JobDetail parses both into
// [JobDetailResponse.JobInfo] / [JobDetailResponse.CompanyInfo] so that
// data isn't lost even though [internal/ats.JobDetail] only surfaces a
// subset of it.
//
// # The sonar (新卒) surface has no JSON-LD
//
// HRMOS absorbed the sonar ATS (new-graduate hiring) in late 2025, and those
// postings are already served from these same /pages/{slug}/jobs/{id} URLs —
// e.g. raksul's 【28新卒/内定直結3days】 entry. They use the same page template
// but omit the JobPosting JSON-LD block entirely, so Client.JobDetail reads
// those fields from the surrounding markup instead: the title from
// h1.sg-corporate-name, the description from .pg-markdown, the employer from
// the 会社情報 table's 会社名 row, and the address from the 勤務地 row. Both
// pg-descriptions tables are present and parse normally.
//
// Two traps live here. The LAST sg-breadcrumbs entry is the posting title,
// not the employer — only the first is the company — and each 勤務地 entry
// ends with a "地図で確認" maps link that is not part of the address.
//
// The posting date comes from the #jsi-published-date-start hidden input,
// which carries the same instant as the JSON-LD's datePosted and is present
// on both page variants, so it covers this surface too.
//
// Treating a missing JSON-LD as an error would make every new-graduate
// posting on a mixed tenant unreachable.
//
// Unknown tenant slug and unknown job ID are both a clean HTTP 404.
package hrmos

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

// ErrNotFound is returned for an unknown tenant slug or job ID — both are a
// clean HTTP 404 upstream (fact 9).
var ErrNotFound = errors.New("hrmos: not found")

// maxEmptyPageGuard bounds AllJobs's page loop independently of the pager's
// advertised max page, in case a tenant's dump ever disagrees with its own
// pager (fact 14 says the pager is otherwise the reliable stop condition).
const maxEmptyPageGuard = 1000

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a Client. When httpClient is nil, http.DefaultClient is
// used. HRMOS needs no cookies, headers, or session warm-up (fact 10).
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    baseURL,
	}
}

// FacetGroup is one tenant-defined facet dimension from nav.sg-job-filters:
// Label is the group's <th> text (tenant-defined, varies — fact 4), Options
// are its non-"すべて" (all) values. A tenant may define zero groups.
type FacetGroup struct {
	Label   string
	Options []string
}

// Job is one search-result cassette.
type Job struct {
	ID string // e.g. "0000265" or "00000des01"; pass to Client.JobDetail
	// Title is the cassette's h2 text verbatim.
	Title string
	// Description is the cassette body's full job description as flattened
	// plain text (fact 2 — the list page carries the FULL JD, not a summary).
	Description string
	// Chips are every ul.sg-tags > li chip's text, in document order,
	// including the location chip. Facet classification happens one layer
	// up, where the tenant's label->group map is available.
	Chips []string
	// Location is the sg-tag-location chip's text verbatim: a street address,
	// sometimes prefixed with a bracketed office label and suffixed with
	// "他(N)" meaning N further worksites the list page does not name. It is
	// empty when the employer left the address blank, which happens — the
	// chip element is always present, its text is not always filled in.
	Location string
	URL      string
}

// JobsResponse is one search-results page.
type JobsResponse struct {
	// Total is the true match count across every page, read from
	// p.pg-count. It is 0 on a past-the-end page (fact 14), where p.pg-count
	// is absent.
	Total  int
	Jobs   []Job
	Facets []FacetGroup
	// MaxPage is the highest page number nav.pg-pagenation advertises. It is
	// 1 when the nav is absent (a single-page dump).
	MaxPage int
}

// JobDetailResponse is one posting's detail page: the JSON-LD JobPosting
// block plus both pg-descriptions tables (fact 15 — the job's own condition
// table and the employer's 会社情報 table), so no upstream field is dropped
// even when [ats.JobDetail] only surfaces a subset of it.
type JobDetailResponse struct {
	ID         string
	URL        string
	Title      string
	Company    string
	CompanyURL string
	// EmploymentType is schema.org's enum (e.g. FULL_TIME).
	EmploymentType string
	// DatePosted and ValidThrough are RFC 3339 timestamps as HRMOS writes
	// them (fractional seconds, "Z" suffix).
	DatePosted   string
	ValidThrough string
	Locations    []Location
	// SalaryCurrency/Min/Max/Unit come from JSON-LD baseSalary; all empty
	// when the tenant wrote 応相談 (negotiable) instead of a figure.
	SalaryCurrency string
	SalaryMin      string
	SalaryMax      string
	SalaryUnit     string
	// SalaryNote is the job-info table's 給与 row heading verbatim (e.g.
	// "応相談"), the only place that text survives when SalaryMin is empty.
	SalaryNote string
	// Description is the JSON-LD description, HTML flattened to plain text.
	Description string
	// JobInfo holds the first pg-descriptions table's other rows
	// (th text -> flattened td text), in document order.
	JobInfo []KV
	// CompanyInfo holds the second (会社情報) pg-descriptions table's rows,
	// in document order.
	CompanyInfo []KV
}

// KV is one label/value row from a pg-descriptions table.
type KV struct {
	Key   string
	Value string
}

// Location is one schema.org PostalAddress from a detail page's jobLocation.
type Location struct {
	PostalCode string
	Region     string // addressRegion, e.g. 東京都
	Locality   string // addressLocality, e.g. 港区 (visional prepends a
	// bracketed office label here instead, e.g. "［渋谷本社］東京都渋谷区" —
	// HRMOS's own data, passed through verbatim)
	Street string // streetAddress
}

// getPage fetches a tenant's jobs-listing page, or a posting's detail page
// when suffix is "/<jobID>". page <= 1 omits the query parameter, matching the
// site's own canonical page-1 URL. It returns the request URL alongside the
// document, since the JSON-LD carries no "url" key.
func (c *Client) getPage(ctx context.Context, slug, suffix string, page int) (*goquery.Document, string, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, "", fmt.Errorf("parse url %q: %w", c.baseURL, err)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/pages/" + slug + "/jobs" + suffix
	if page > 1 {
		q := u.Query()
		q.Set("page", fmt.Sprint(page))
		u.RawQuery = q.Encode()
	}
	rawURL := u.String()
	doc, err := httpx.GetHTML(ctx, c.httpClient, rawURL, nil)
	var se *httpx.StatusError
	if errors.As(err, &se) && se.Code == http.StatusNotFound {
		return nil, rawURL, ErrNotFound
	}
	return doc, rawURL, err
}

// Jobs returns one page of search results. A page past the last one returns
// zero jobs and Total 0, not an error (fact 14).
func (c *Client) Jobs(ctx context.Context, slug string, page int) (*JobsResponse, error) {
	doc, _, err := c.getPage(ctx, slug, "", page)
	if err != nil {
		return nil, fmt.Errorf("list jobs for %q page %d: %w", slug, page, err)
	}
	resp, err := parseJobsHTML(doc)
	if err != nil {
		return nil, fmt.Errorf("list jobs for %q page %d: %w", slug, page, err)
	}
	return resp, nil
}

// AllJobs fetches every page of a tenant's dump and concatenates the jobs.
// Facets come from page 1 only: nav.sg-job-filters is tenant-global, not
// page-scoped (fact 12). Total and MaxPage also come from page 1.
func (c *Client) AllJobs(ctx context.Context, slug string) (*JobsResponse, error) {
	all, err := c.Jobs(ctx, slug, 1)
	if err != nil {
		return nil, err
	}
	for page := 2; page <= all.MaxPage && page <= maxEmptyPageGuard; page++ {
		resp, err := c.Jobs(ctx, slug, page)
		if err != nil {
			return nil, err
		}
		// Empty-page guard (secondary bound, fact 14): stop even if MaxPage
		// claimed more, rather than trust a pager that disagrees with the
		// dump it describes.
		if len(resp.Jobs) == 0 {
			break
		}
		all.Jobs = append(all.Jobs, resp.Jobs...)
	}
	return all, nil
}

// JobDetail fetches one posting. jobID is the value from a [Job.ID].
func (c *Client) JobDetail(ctx context.Context, slug, jobID string) (*JobDetailResponse, error) {
	doc, rawURL, err := c.getPage(ctx, slug, "/"+jobID, 0)
	if err != nil {
		return nil, fmt.Errorf("job detail %q for %q: %w", jobID, slug, err)
	}
	detail, err := parseJobDetailHTML(doc, jobID, rawURL)
	if err != nil {
		return nil, fmt.Errorf("job detail %q for %q: %w", jobID, slug, err)
	}
	return detail, nil
}
