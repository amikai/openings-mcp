// Package mynavi reads public Mynavi Tenshoku (マイナビ転職) job listings and
// posting details from https://tenshoku.mynavi.jp. Mynavi publishes no
// official API; this surface was reverse-engineered from live traffic
// (2026-07-18). Both endpoints are server-side rendered HTML with no
// auth, cookie, or fingerprint gate; robots.txt allows both paths.
//
// # Search: the /list/ path-token DSL
//
// Filters are URL path segments, not query parameters, combinable in any
// order under /list/ (the client emits min/kw/pg to match the site's own
// URLs):
//
//   - kw{keywords} — free text; space-separated terms AND together,
//     Japanese and Latin terms both work. A literal "/" cannot be
//     expressed: its escaped form is HTTP 404 upstream, so the client
//     rejects it with a clearer error first.
//   - min{NNNN} — first-year-income (初年度年収) floor in units of 10,000
//     JPY, zero-padded to 4 digits. Only the fixed steps in [MinSalaries]
//     are valid; anything else is HTTP 404 upstream (also rejected
//     client-side).
//   - pg{N} — 1-based page. Page 1 is expressed by omitting the segment.
//     A page past the last one is HTTP 200 with zero cassettes, not an
//     error.
//
// A full page carries 50 job cassettes; the total match count is rendered
// on the page. A zero-hit search is HTTP 200 with count 0 and no
// cassettes (no recommend/PR cards are injected in their place).
//
// Unknown /list/ segments are a clean HTTP 404 — with one trap: an
// unknown path prefix (e.g. /tokyo/list/...) is HTTP 200 but silently
// serves an unfiltered legacy Shift_JIS page with different markup and
// all ~55k jobs. The parser guards against ever reading such a page as
// results by erroring when the result counter is missing.
//
// # Detail: /jobinfo-{a}-{b}-{c}-{d}/
//
// The four hyphen-separated numbers from a search result's [Job.ID] are
// the canonical posting ID; treat the whole string as opaque. The page
// embeds a complete schema.org JobPosting JSON-LD block (alongside a
// BreadcrumbList one — parsing selects by @type), so detail extraction is
// structured-data parsing, not CSS scraping. Postings expire:
// validThrough is typically ~4 weeks after datePosted, after which the
// URL is a clean HTTP 404.
//
// # Verified but deliberately unsupported
//
//   - Regional editions (/hokkaido/list/... and 11 more region slugs,
//     with prefecture p{NN} / city c{NNNNN} sub-tokens): functional, but
//     they render a separate legacy Shift_JIS template that would need a
//     second parser. Put place names in the keywords instead.
//   - Sort (?soff=ficf|pv): present in the results page's markup, but a
//     plain GET returns the identical default order (confirmed by
//     comparing full first pages), so it is not exposed.
//   - The /search/list/ POST form (structured filters): responds 302
//     into a session-backed flow; the stateless GET DSL above is the
//     robots-allowed surface.
package mynavi

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// minSalaries are the first-year annual-salary floors (初年度年収) the
// search accepts, in units of 10,000 JPY (万円) — the fixed steps of the
// site's own salary pulldown. Any other value is HTTP 404 upstream, so
// [Client.Jobs] rejects it client-side.
var minSalaries = []int{
	150, 200, 250, 300, 350, 400, 450, 500, 550, 600, 650, 700,
	800, 900, 1000, 1100, 1200, 1300, 1400, 1500,
}

var (
	jobIDPattern         = regexp.MustCompile(`^\d+-\d+-\d+-\d+$`)
	jobIDFromHrefPattern = regexp.MustCompile(`jobinfo-(\d+-\d+-\d+-\d+)`)
	blankLinePattern     = regexp.MustCompile(`\n{3,}`)
)

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a Client. When httpClient is nil, http.DefaultClient is
// used. Mynavi needs no cookies or session warm-up.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    baseURL,
	}
}

// JobsRequest describes one search-results page. Filters map to Mynavi
// Tenshoku's URL path-token DSL (see the package documentation).
type JobsRequest struct {
	Keywords  string // free text; space-separated terms AND together
	MinSalary int    // annual floor in units of 10,000 JPY, one of MinSalaries; 0 = no filter
	Page      int    // 1-based page of 50; 0 means page 1
}

type Job struct {
	ID        string // e.g. "348855-1-29-1"; pass to Client.JobDetail
	Title     string
	Company   string
	CatchCopy string // employer's tagline shown next to the company name
	// EmploymentStatus is one of the site's employment-type (雇用形態)
	// labels: 正社員, 契約社員, 業務委託, 人材紹介, パート・アルバイト,
	// 一般派遣, 紹介予定派遣, or FCオーナー.
	EmploymentStatus string
	// Conditions are tags from the small fixed vocabulary mirroring the
	// search form's boolean condition flags. Observed across ~250 live
	// cards: 職種・業種未経験OK (also its 職種未経験OK / 業種未経験OK
	// halves), 第二新卒歓迎, 転勤なし, 完全週休2日制, 学歴不問,
	// リモートワーク可, 上場.
	Conditions      []string
	Description     string // job-description (仕事内容) summary, server-truncated
	Target          string // target-applicant (対象となる方) summary, server-truncated
	Location        string // work-location (勤務地) summary, server-truncated
	Salary          string // salary (給与) summary, server-truncated
	FirstYearIncome string // first-year income (初年度年収) range, absent on some postings
	UpdatedDate     string // last-updated date (情報更新日), YYYY/MM/DD
	EndDate         string // listing end date (掲載終了予定日), YYYY/MM/DD
}

type JobsResponse struct {
	Total int // total matches across all pages
	Jobs  []Job
}

// Location is one posting work location (a prefecture, optionally narrowed
// to a city or ward).
type Location struct {
	Region   string // prefecture, e.g. 東京都
	Locality string // city or ward, e.g. 渋谷区; often empty
}

// JobDetailResponse carries every field of the detail page's schema.org
// JobPosting JSON-LD. HTML-valued fields are flattened to plain text.
type JobDetailResponse struct {
	ID         string
	URL        string
	Title      string
	Company    string
	CompanyURL string // the employer's own site
	// EmploymentType is schema.org's enum, mapped from the posting's
	// 雇用形態; observed live: FULL_TIME (正社員), CONTRACTOR (契約社員),
	// OTHER (業務委託, 一般派遣, 紹介予定派遣).
	EmploymentType         string
	Industry               string // ／-joined values from the site's fixed industry (業種) taxonomy
	OccupationalCategory   string // value from the site's fixed occupation (職種) taxonomy
	DatePosted             string // YYYY-MM-DD
	ValidThrough           string // YYYY-MM-DD; the posting 404s after this
	Locations              []Location
	SalaryCurrency         string // "JPY" on every observed posting
	SalaryMin              string // numeric string, e.g. "4200000"
	SalaryMax              string
	SalaryUnit             string // "YEAR" on every observed posting that carries a salary; empty otherwise
	Description            string
	ExperienceRequirements string
	WorkHours              string
	JobBenefits            string
}

func (c *Client) jobsURL(r *JobsRequest) (string, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return "", fmt.Errorf("parse url %q: %w", c.baseURL, err)
	}
	// Path-segment order mirrors the site's own URLs: min, kw, pg. The
	// site's canonical list URLs end with "/".
	segs := []string{"list"}
	if r.MinSalary != 0 {
		if !slices.Contains(minSalaries, r.MinSalary) {
			return "", fmt.Errorf("min salary %d万円 is not a value the site accepts; valid steps: %v", r.MinSalary, minSalaries)
		}
		segs = append(segs, fmt.Sprintf("min%04d", r.MinSalary))
	}
	if kw := strings.TrimSpace(r.Keywords); kw != "" {
		// An encoded "/" in the kw token is HTTP 404 upstream; fail with a
		// clearer message before sending.
		if strings.Contains(kw, "/") {
			return "", fmt.Errorf("keywords %q: the site's keyword search cannot express %q; drop it or split the term", kw, "/")
		}
		segs = append(segs, "kw"+kw)
	}
	if r.Page < 0 {
		return "", fmt.Errorf("page %d: pages are 1-based", r.Page)
	}
	if r.Page > 1 {
		segs = append(segs, fmt.Sprintf("pg%d", r.Page))
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/" + strings.Join(segs, "/") + "/"
	return u.String(), nil
}

// Jobs returns one page of up to 50 search results; [JobsResponse.Total]
// counts every match. A page past the last one returns zero jobs, not an
// error.
func (c *Client) Jobs(ctx context.Context, r *JobsRequest) (*JobsResponse, error) {
	rawURL, err := c.jobsURL(r)
	if err != nil {
		return nil, fmt.Errorf("build jobs url: %w", err)
	}
	doc, err := c.getHTML(ctx, rawURL)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	resp, err := parseJobsHTML(doc)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	return resp, nil
}

// JobDetail expects a [Job.ID] returned by [Client.Jobs]. An unknown or
// expired ID is an error (the site serves a clean 404 once a posting
// passes its listing end date).
func (c *Client) JobDetail(ctx context.Context, jobID string) (*JobDetailResponse, error) {
	if !jobIDPattern.MatchString(jobID) {
		return nil, fmt.Errorf("job id %q: want four numbers separated by hyphens, e.g. 348855-1-29-1", jobID)
	}
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse url %q: %w", c.baseURL, err)
	}
	u.Path = strings.TrimSuffix(u.Path, "/") + "/jobinfo-" + jobID + "/"
	doc, err := c.getHTML(ctx, u.String())
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	detail, err := parseJobDetailHTML(doc, jobID)
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	return detail, nil
}

func (c *Client) getHTML(ctx context.Context, rawURL string) (*goquery.Document, error) {
	data, code, err := httpx.Do(ctx, c.httpClient, http.MethodGet, rawURL, nil, map[string]string{
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "ja,en;q=0.9",
		"User-Agent":      httpx.BrowserUA,
	})
	if err != nil {
		return nil, err
	}
	if code == http.StatusNotFound {
		return nil, errors.New("HTTP 404: no such page — an expired/unknown job id, or a filter value the site does not accept")
	}
	if code != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", code)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("parse html: %w", err)
	}
	return doc, nil
}

// parseJobsHTML parses the total hit count and job cassettes out of a
// /list/ results page. A page with no result counter is not a results page
// at all (selector drift, or the legacy fallback page the site serves for
// malformed URL prefixes) and must error rather than read as zero results.
func parseJobsHTML(doc *goquery.Document) (*JobsResponse, error) {
	numText := strings.TrimSpace(doc.Find("p.result__num em").First().Text())
	if numText == "" {
		return nil, errors.New("unrecognized search response: no result counter on page")
	}
	total, err := strconv.Atoi(numText)
	if err != nil {
		return nil, fmt.Errorf("unrecognized search response: result counter %q is not a number", numText)
	}
	var jobs []Job
	for _, card := range doc.Find("div.cassetteRecruit__content").EachIter() {
		var job Job
		// h3.cassetteRecruit__name reads "{company name} | {catch copy}".
		co, cc, _ := strings.Cut(strings.TrimSpace(card.Find("h3.cassetteRecruit__name").First().Text()), " | ")
		job.Company = strings.TrimSpace(co)
		job.CatchCopy = strings.TrimSpace(cc)
		if a := card.Find("p.cassetteRecruit__copy a").First(); a.Length() > 0 {
			job.Title = strings.TrimSpace(a.Text())
			if m := jobIDFromHrefPattern.FindStringSubmatch(a.AttrOr("href", "")); m != nil {
				job.ID = m[1]
			}
		}
		job.EmploymentStatus = strings.TrimSpace(card.Find("span.labelEmploymentStatus").First().Text())
		for _, s := range card.Find("span.labelCondition").EachIter() {
			if t := strings.TrimSpace(s.Text()); t != "" {
				job.Conditions = append(job.Conditions, t)
			}
		}
		fields := map[string]*string{
			"仕事内容":   &job.Description,
			"対象となる方": &job.Target,
			"勤務地":    &job.Location,
			"給与":     &job.Salary,
			"初年度年収":  &job.FirstYearIncome,
		}
		for _, row := range card.Find("table.tableCondition tr").EachIter() {
			if dst := fields[strings.TrimSpace(row.Find("th.tableCondition__head").First().Text())]; dst != nil {
				*dst = strings.TrimSpace(row.Find("td.tableCondition__body").First().Text())
			}
		}
		job.UpdatedDate = strings.TrimSpace(card.Find("p.cassetteRecruit__updateDate span").First().Text())
		job.EndDate = strings.TrimSpace(card.Find("p.cassetteRecruit__endDate span").First().Text())
		if job.ID != "" && job.Title != "" {
			jobs = append(jobs, job)
		}
	}
	return &JobsResponse{Total: total, Jobs: jobs}, nil
}

// oneOrMany accepts both a bare JSON object and an array of them.
type oneOrMany[T any] []T

func (o *oneOrMany[T]) UnmarshalJSON(data []byte) error {
	if data = bytes.TrimSpace(data); len(data) > 0 && data[0] == '[' {
		return json.Unmarshal(data, (*[]T)(o))
	}
	var one T
	if err := json.Unmarshal(data, &one); err != nil {
		return err
	}
	*o = []T{one}
	return nil
}

// flexString accepts both a JSON string and a bare number.
type flexString string

func (f *flexString) UnmarshalJSON(data []byte) error {
	if data = bytes.TrimSpace(data); len(data) > 0 && data[0] == '"' {
		return json.Unmarshal(data, (*string)(f))
	}
	*f = flexString(data)
	return nil
}

// parseJobDetailHTML extracts the JobPosting JSON-LD from a detail page.
// The page carries a second JSON-LD block (a BreadcrumbList), so blocks are
// selected by @type, not position.
func parseJobDetailHTML(doc *goquery.Document, id string) (*JobDetailResponse, error) {
	// jobPostingLD mirrors the detail page's schema.org JobPosting JSON-LD.
	// String-or-number and object-or-array shapes use tolerant types so a
	// posting that serializes differently doesn't fail the whole parse.
	type jobPostingLD struct {
		Type               string `json:"@type"`
		Title              string `json:"title"`
		Description        string `json:"description"`
		EmploymentType     string `json:"employmentType"`
		Industry           string `json:"industry"`
		OccupationalCat    string `json:"occupationalCategory"`
		DatePosted         string `json:"datePosted"`
		ValidThrough       string `json:"validThrough"`
		URL                string `json:"url"`
		ExperienceRequired string `json:"experienceRequirements"`
		WorkHours          string `json:"workHours"`
		JobBenefits        string `json:"jobBenefits"`
		HiringOrganization struct {
			Name   string `json:"name"`
			SameAs string `json:"sameAs"`
		} `json:"hiringOrganization"`
		JobLocation oneOrMany[struct {
			Address struct {
				Region   string `json:"addressRegion"`
				Locality string `json:"addressLocality"`
			} `json:"address"`
		}] `json:"jobLocation"`
		BaseSalary struct {
			Currency string `json:"currency"`
			Value    struct {
				MinValue flexString `json:"minValue"`
				MaxValue flexString `json:"maxValue"`
				UnitText string     `json:"unitText"`
			} `json:"value"`
		} `json:"baseSalary"`
	}
	var p *jobPostingLD
	for _, script := range doc.Find(`script[type="application/ld+json"]`).EachIter() {
		var ld jobPostingLD
		if json.Unmarshal([]byte(script.Text()), &ld) == nil && ld.Type == "JobPosting" {
			p = &ld
			break
		}
	}
	if p == nil {
		return nil, errors.New("no JobPosting JSON-LD on page")
	}
	d := &JobDetailResponse{
		ID:                     id,
		URL:                    p.URL,
		Title:                  p.Title,
		Company:                p.HiringOrganization.Name,
		CompanyURL:             p.HiringOrganization.SameAs,
		EmploymentType:         p.EmploymentType,
		Industry:               p.Industry,
		OccupationalCategory:   p.OccupationalCat,
		DatePosted:             p.DatePosted,
		ValidThrough:           p.ValidThrough,
		SalaryCurrency:         p.BaseSalary.Currency,
		SalaryMin:              string(p.BaseSalary.Value.MinValue),
		SalaryMax:              string(p.BaseSalary.Value.MaxValue),
		SalaryUnit:             p.BaseSalary.Value.UnitText,
		Description:            htmlToText(p.Description),
		ExperienceRequirements: htmlToText(p.ExperienceRequired),
		WorkHours:              htmlToText(p.WorkHours),
		JobBenefits:            htmlToText(p.JobBenefits),
	}
	for _, place := range p.JobLocation {
		d.Locations = append(d.Locations, Location{Region: place.Address.Region, Locality: place.Address.Locality})
	}
	return d, nil
}

// htmlToText flattens an HTML-valued JSON-LD field to plain text: block
// elements and <br> become newlines, entities are decoded, runs of blank
// lines collapse. Some employers' section-divider lines carry a
// double-escaped "&amp;lt;br&amp;gt;" that survives one round of entity
// decoding as a literal "&lt;br&gt;"; those become newlines too. A field
// with no markup passes through unchanged.
func htmlToText(s string) string {
	if s == "" {
		return ""
	}
	body := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(s), body)
	if err != nil {
		return s
	}
	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			sb.WriteString(n.Data)
			return
		}
		isBlock := n.Type == html.ElementNode &&
			(n.Data == "h1" || n.Data == "h2" || n.Data == "h3" || n.Data == "h4" || n.Data == "h5" || n.Data == "p")
		if n.Type == html.ElementNode && (isBlock || n.Data == "li" || n.Data == "br") {
			sb.WriteByte('\n')
			if n.Data == "br" {
				return
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
		if isBlock {
			sb.WriteByte('\n')
		}
	}
	for _, n := range nodes {
		walk(n)
	}
	text := strings.ReplaceAll(sb.String(), "&lt;br&gt;", "\n")
	return strings.TrimSpace(blankLinePattern.ReplaceAllString(text, "\n\n"))
}
