// Package engage is a client for en-gage.net, エン・ジャパン's free ATS. Every
// tenant gets a hosted careers site at en-gage.net/<slug>/; there is no
// login and no browser required for any surface this package uses. See
// API.md for the cross-tenant aggregator search reverse-engineering.
//
// Surface:
//
//   - GET /<slug>/ — one tenant's board: each employment-type category (e.g.
//     中途採用, アルバイト・パート採用) renders as its own dl.jobList, holding one
//     dt.category label followed by its dd.dataArea listings — a
//     multi-category board carries multiple sibling dl.jobList elements, not
//     one dl with several dt.category children. An unknown slug 404s.
//   - GET /<slug>/work_<id>/ — one posting, carrying exactly one
//     application/ld+json schema.org JobPosting. An unknown id 404s.
//
// Quirks:
//
//   - The board is dump-shaped but capped, not paginable: each dt.category
//     truncates at [CategoryCap] jobs, and ?page/?p/?offset/?limit are all
//     no-ops returning a byte-identical id set (verified by hashing the
//     sorted id list). The truncation is a contiguous id window — jobs exist
//     outside it once a category exceeds the cap (measured on cookbiz_jobs:
//     its board covers a ~350-id range while the aggregator returns six
//     cookbiz_jobs ids entirely outside that window, all resolving 200).
//     [Category.AtCap] surfaces this per category so callers can present
//     board counts as a lower bound instead of an exact total.
//   - A 200 board that parses to zero jobs is [ErrEmptyBoard], not an empty
//     result. 641 slugs drawn from the company sitemap were fetched live:
//     every one returned 200 with dl.jobList present and at least one job.
//     The sitemap only enumerates tenants with a published posting, so a
//     genuinely job-less tenant isn't reachable through this surface at all
//     — a 200 with zero parsed jobs means selector drift.
//   - Detail pages render every description sub-section (仕事内容, 応募資格・条件,
//     募集人数・募集背景, 勤務地, 勤務時間, 給与, 休日休暇, 福利厚生, ...) both inside the
//     JSON-LD's single "description" HTML string and, separately, as
//     h2.item / dd.data blocks in the surrounding page. [JobDetail.Sections]
//     exposes the latter for callers that want one section in isolation
//     rather than re-splitting Description.
//   - baseSalary is a single MonetaryAmount object on most postings, but an
//     array of them on tenants that publish both an annual and a monthly
//     figure for the same posting (observed on cookbiz_jobs). Its
//     minValue/maxValue are JSON strings, not numbers, and maxValue is
//     frequently absent (open-ended pay). See [JobDetail.Salaries].
//   - hiringOrganization.sameAs (the employer's own site) is present on
//     larger tenants but absent on small storefronts with no company URL on
//     file.
package engage

import (
	"bytes"
	"cmp"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/roster"
)

const userAgent = "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/126.0.0.0 Safari/537.36"

// CategoryCap is the per-employment-category ceiling engage imposes on a
// tenant board (verified live across cookbiz_jobs, nkk-group_jobs,
// nova_career, aspark-tokyo). There is no pagination to raise it: a category
// that reaches CategoryCap is silently truncated, and jobs exist outside the
// returned id window (see the package doc).
const CategoryCap = 100

var (
	// ErrBoardNotFound indicates the tenant slug does not exist (upstream 404 on
	// GET /<slug>/).
	ErrBoardNotFound = errors.New("engage: board not found")
	// ErrJobNotFound indicates the work_id does not exist on the given tenant
	// (upstream 404 on GET /<slug>/work_<id>/).
	ErrJobNotFound = errors.New("engage: job not found")
	// ErrEmptyBoard indicates a 200 board response parsed to zero jobs. engage
	// serves no empty boards (verified across 641 slugs drawn from its company
	// sitemap; see the package doc), so this means selector drift, not an empty
	// tenant.
	ErrEmptyBoard = errors.New("engage: board parsed to zero jobs (selector drift suspected)")

	htmlHeaders = map[string]string{
		"User-Agent": userAgent,
		"Accept":     "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
	}
	// workIDPathRE matches a posting link's /<slug>/work_<id>/ path and captures
	// the numeric id. The link also carries a "?via_recruit_page=1" query string
	// on the board, which this pattern ignores.
	workIDPathRE = regexp.MustCompile(`/work_(\d+)/`)
)

type (
	// Job is one listing on a tenant board (dd.dataArea entry).
	Job struct {
		// WorkID is the numeric id from the posting's /<slug>/work_<id>/ link,
		// the same value [Client.Job] takes.
		WorkID string
		Title  string
		// Salary and Area are the board's own display text (e.g.
		// "年俸　3,600,000円～", "北海道札幌市"), not normalized into a structured
		// amount or address.
		Salary string
		Area   string
		// LastUpdated is parsed from the board's "最終更新日：2026/7/16" line. It is
		// the zero time when the line is missing or unparsable.
		LastUpdated time.Time
		// EmploymentType is the enclosing dt.category label (e.g. 中途採用,
		// アルバイト・パート採用), the board's only filter dimension.
		EmploymentType string
	}

	// Category is one dt.category block: an employment type and the jobs listed
	// under it.
	Category struct {
		Name string
		Jobs []Job
		// AtCap reports whether this category returned exactly [CategoryCap]
		// jobs. When true, the category's true size is larger than Jobs; the
		// board offers no way to see the rest (see the package doc).
		AtCap bool
	}

	// Board is one tenant's full listing page.
	Board struct {
		Slug       string
		Categories []Category
	}

	// Organization is a detail page's hiringOrganization.
	Organization struct {
		Name string
		// Logo and SameAs (the employer's own site) are best-effort: SameAs is
		// absent on some tenants (e.g. small storefronts with no company URL on
		// file).
		Logo   string
		SameAs string
	}

	// Salary is one baseSalary entry. engage's JSON-LD represents baseSalary as
	// either a single object or, for tenants that publish both an annual and a
	// monthly figure for the same posting, an array of them (see the package
	// doc).
	Salary struct {
		Currency string
		// UnitText is schema.org's pay period (YEAR, MONTH, HOUR, ...).
		UnitText string
		// MinValue and MaxValue are the JSON-LD's own string-typed numbers, passed
		// through as-is (engage sometimes carries only MinValue).
		MinValue string
		MaxValue string
	}

	// Location is a detail page's jobLocation.address.
	Location struct {
		Country    string
		Region     string
		Locality   string
		Street     string
		PostalCode string
	}

	// Section is one h2.item / dd.data block on a detail page (仕事内容,
	// 応募資格・条件, 勤務時間, ...). The JSON-LD description already concatenates
	// every section engage renders, but callers that want them separately, or
	// need a section the JSON-LD's own top-level fields don't surface, can read
	// Sections directly instead of re-splitting Description.
	Section struct {
		Heading string
		Text    string
	}

	// JobDetail is one posting's detail page, built from its embedded
	// schema.org JobPosting JSON-LD plus the HTML section fallback (see the
	// package doc).
	JobDetail struct {
		WorkID          string
		Title           string
		DescriptionHTML string
		EmploymentType  string
		DatePosted      time.Time
		Organization    Organization
		Salaries        []Salary
		Location        Location
		DirectApply     bool
		Sections        []Section
	}

	// CompanyRecord is one aggregator search result, carrying a verified
	// slug/name/id pair for roster curation. It is not a job listing in the
	// adapter sense (see API.md).
	CompanyRecord struct {
		Slug string
		// Name and OfficialName are usually identical; OfficialName is the
		// aggregator's own "official_corporate_name" field, kept separate since
		// they diverge for a handful of tenants.
		Name         string
		OfficialName string
		WorkID       string
		CompanyID    int64
	}

	// CompaniesPage is one page of the aggregator search.
	CompaniesPage struct {
		// TotalCount is the aggregator's own count across all tenants, unrelated
		// to any one company. Callers stitching pages must pass it back as the
		// next call's prevTotal (see [Client.Companies]).
		TotalCount int
		Records    []CompanyRecord
		HasMore    bool
	}

	// Client talks to en-gage.net's public tenant boards, tenant detail pages,
	// and the cross-tenant aggregator search (roster tooling only; see API.md).
	Client struct {
		baseURL    string
		httpClient *http.Client
	}
)

// Jobs flattens every category's jobs into one slice, in board order.
func (b *Board) Jobs() []Job {
	var all []Job
	for _, cat := range b.Categories {
		all = append(all, cat.Jobs...)
	}
	return all
}

// AnyAtCap reports whether any category hit [CategoryCap], meaning the board
// as a whole is a lower bound on the tenant's true job count.
func (b *Board) AnyAtCap() bool {
	return slices.ContainsFunc(b.Categories, func(c Category) bool { return c.AtCap })
}

// NewClient builds a Client against baseURL (e.g. "https://en-gage.net").
// When httpClient is nil, http.DefaultClient is used.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		baseURL:    strings.TrimRight(baseURL, "/"),
		httpClient: cmp.Or(httpClient, http.DefaultClient),
	}
}

// getHTML issues one GET and parses the body as HTML. A 404 maps to notFound
// so callers get a typed error instead of a bare status.
func (c *Client) getHTML(ctx context.Context, path string, notFound error, label string) (*goquery.Document, error) {
	doc, err := httpx.GetHTML(ctx, c.httpClient, c.baseURL+path, htmlHeaders)
	if err != nil {
		var se *httpx.StatusError
		if errors.As(err, &se) && se.Code == http.StatusNotFound {
			return nil, fmt.Errorf("engage: %s: %w", label, notFound)
		}
		return nil, fmt.Errorf("engage: %s: %w", label, err)
	}
	return doc, nil
}

// Board fetches slug's tenant career page and parses every category's
// listings. Each category is capped at [CategoryCap] jobs; see
// [Category.AtCap] and the package doc. A 200 response that parses to zero
// jobs returns [ErrEmptyBoard] rather than an empty Board.
func (c *Client) Board(ctx context.Context, slug string) (*Board, error) {
	doc, err := c.getHTML(ctx, "/"+slug+"/", ErrBoardNotFound, fmt.Sprintf("board %q", slug))
	if err != nil {
		return nil, err
	}
	board, err := parseBoard(doc)
	if err != nil {
		return nil, fmt.Errorf("engage: board %q: %w", slug, err)
	}
	board.Slug = slug
	return board, nil
}

// Job fetches one posting's detail page and parses its embedded schema.org
// JobPosting JSON-LD, falling back to the page's own section headings for
// fields the JSON-LD omits (see the package doc).
func (c *Client) Job(ctx context.Context, slug, workID string) (*JobDetail, error) {
	if workID = strings.TrimSpace(workID); workID == "" {
		return nil, errors.New("engage: empty work id")
	}
	label := fmt.Sprintf("job %q/%q", slug, workID)
	doc, err := c.getHTML(ctx, "/"+slug+"/work_"+workID+"/", ErrJobNotFound, label)
	if err != nil {
		return nil, err
	}
	detail, err := parseJobDetail(doc)
	if err != nil {
		return nil, fmt.Errorf("engage: %s: %w", label, err)
	}
	detail.WorkID = cmp.Or(detail.WorkID, workID)
	return detail, nil
}

// Companies pages the cross-tenant aggregator search, returning verified
// slug/name/id triples for roster curation; it is not a per-company job
// search (see API.md). page is 1-indexed. prevTotal must be the TotalCount
// observed on the previous call (0 for the first page): engage's own
// pagination requires it to reproduce the same result set on later pages.
func (c *Client) Companies(ctx context.Context, page, prevTotal int) (*CompaniesPage, error) {
	page = max(page, 1)
	u := fmt.Sprintf("%s/user/api/search/result_work_list/?p_t=%d&f_t=0&page=%d", c.baseURL, prevTotal, page)
	// The result_work_list wire shape, trimmed to the fields this package reads
	// (see API.md).
	type aggRsp struct {
		Result       string `json:"result"`
		ErrorMessage string `json:"error_message"`
		TotalCount   int    `json:"totalCount"`
		Paginator    struct {
			HasMorePages bool `json:"hasMorePages"`
		} `json:"paginator"`
		SearchResult []struct {
			WorkID                int64  `json:"work_id"`
			CompanyID             int64  `json:"company_id"`
			CompanyURLRootDir     string `json:"company_url_root_dir"`
			CompanyName           string `json:"company_name"`
			OfficialCorporateName string `json:"official_corporate_name"`
		} `json:"searchResult"`
	}
	wire, err := httpx.GetJSON[aggRsp](ctx, c.httpClient, u, map[string]string{
		"User-Agent": userAgent,
		"Accept":     "application/json",
	})
	if err != nil {
		return nil, fmt.Errorf("engage: companies page %d: %w", page, err)
	}
	if wire.Result != "success" {
		return nil, fmt.Errorf("engage: companies page %d: result %q: %s", page, wire.Result, wire.ErrorMessage)
	}
	records := make([]CompanyRecord, len(wire.SearchResult))
	for i, r := range wire.SearchResult {
		records[i] = CompanyRecord{
			Slug:         r.CompanyURLRootDir,
			Name:         r.CompanyName,
			OfficialName: r.OfficialCorporateName,
			CompanyID:    r.CompanyID,
			WorkID:       strconv.FormatInt(r.WorkID, 10),
		}
	}
	return &CompaniesPage{TotalCount: wire.TotalCount, Records: records, HasMore: wire.Paginator.HasMorePages}, nil
}

// parseBoard extracts every dt.category / dd.dataArea pair from a tenant
// board page. Each employment-type category renders as its own
// dl.jobList: a page with N categories carries N separate dl.jobList
// elements, not one dl holding every dt.category, so this walks all of
// them, not just the first. Returns [ErrEmptyBoard] when no dl.jobList is
// present or every category parses to zero jobs.
func parseBoard(doc *goquery.Document) (*Board, error) {
	var categories []Category
	for _, list := range doc.Find("dl.jobList").EachIter() {
		for _, s := range list.Children().EachIter() {
			switch {
			case s.Is("dt.category"):
				categories = append(categories, Category{Name: normSpace(s.Text())})
			case s.Is("dd.dataArea") && len(categories) > 0:
				cur := &categories[len(categories)-1]
				a := s.Find("a.linkKoma").First()
				if m := workIDPathRE.FindStringSubmatch(a.AttrOr("href", "")); m != nil {
					cur.Jobs = append(cur.Jobs, Job{
						WorkID:         m[1],
						Title:          normSpace(a.Find("h2.catch").First().Text()),
						Salary:         normSpace(a.Find("dt.label--income").First().Next().Text()),
						Area:           normSpace(a.Find("dt.label--area").First().Next().Text()),
						LastUpdated:    parseBoardDate(strings.TrimPrefix(normSpace(a.Find("div.date").First().Text()), "最終更新日：")),
						EmploymentType: cur.Name,
					})
				}
			}
		}
	}
	total := 0
	for i := range categories {
		categories[i].AtCap = len(categories[i].Jobs) == CategoryCap
		total += len(categories[i].Jobs)
	}
	if total == 0 {
		return nil, ErrEmptyBoard
	}
	return &Board{Categories: categories}, nil
}

// parseBoardDate parses the board's "2026/7/16" style date (no zero
// padding). An unparsable or empty value yields the zero time rather than an
// error: a malformed date on one listing shouldn't fail the whole board.
func parseBoardDate(s string) time.Time {
	t, _ := time.Parse("2006/1/2", s)
	return t
}

// parseJobDetail extracts a posting from its detail page's application/ld+json
// script, falling back to the page's h2.item / dd.data sections for
// structured content the JSON-LD doesn't carry (see the package doc).
func parseJobDetail(doc *goquery.Document) (*JobDetail, error) {
	script := doc.Find(`script[type="application/ld+json"]`).First()
	if script.Length() == 0 {
		// A minority of postings render the normal detail page without the
		// JSON-LD block (~1 in 34 sampled across tenants, e.g.
		// aspark-tokyo/work_17068421). The HTML carries the same content, so
		// fall back to it rather than failing the posting.
		return parseJobDetailHTML(doc)
	}
	var p struct {
		Type               string          `json:"@type"`
		DatePosted         string          `json:"datePosted"`
		Description        string          `json:"description"`
		Title              string          `json:"title"`
		EmploymentType     string          `json:"employmentType"`
		DirectApply        bool            `json:"directApply"`
		BaseSalary         json.RawMessage `json:"baseSalary"`
		HiringOrganization Organization    `json:"hiringOrganization"`
		Identifier         struct {
			Value string `json:"value"`
		} `json:"identifier"`
		JobLocation struct {
			Address struct {
				AddressCountry  string `json:"addressCountry"`
				AddressRegion   string `json:"addressRegion"`
				AddressLocality string `json:"addressLocality"`
				StreetAddress   string `json:"streetAddress"`
				PostalCode      string `json:"postalCode"`
			} `json:"address"`
		} `json:"jobLocation"`
	}
	if err := json.Unmarshal([]byte(script.Text()), &p); err != nil {
		return nil, fmt.Errorf("parse JobPosting JSON-LD: %w", err)
	}
	if p.Type != "JobPosting" {
		return nil, fmt.Errorf("unexpected JSON-LD @type %q, want JobPosting", p.Type)
	}
	salaries, err := parseSalaries(p.BaseSalary)
	if err != nil {
		return nil, fmt.Errorf("parse baseSalary: %w", err)
	}
	dp, _ := time.Parse(time.RFC3339, p.DatePosted)
	a := p.JobLocation.Address
	return &JobDetail{
		WorkID:          p.Identifier.Value,
		Title:           p.Title,
		DescriptionHTML: p.Description,
		DatePosted:      dp,
		EmploymentType:  p.EmploymentType,
		Organization:    p.HiringOrganization,
		Salaries:        salaries,
		Location:        Location{a.AddressCountry, a.AddressRegion, a.AddressLocality, a.StreetAddress, a.PostalCode},
		DirectApply:     p.DirectApply,
		Sections:        parseSections(doc),
	}, nil
}

// parseSalaries decodes baseSalary, which engage renders as either a single
// MonetaryAmount object (the common case) or an array of them (tenants that
// publish both an annual and a monthly figure for one posting, e.g.
// cookbiz_jobs). A missing or null field yields a nil slice, not an error.
// minValue/maxValue arrive as JSON strings, not numbers, on every tenant
// observed.
func parseSalaries(raw json.RawMessage) ([]Salary, error) {
	if raw = bytes.TrimSpace(raw); len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	if raw[0] != '[' {
		raw = append(append([]byte{'['}, raw...), ']')
	}
	var wire []struct {
		Currency string `json:"currency"`
		Value    struct {
			UnitText string `json:"unitText"`
			MinValue string `json:"minValue"`
			MaxValue string `json:"maxValue"`
		} `json:"value"`
	}
	if err := json.Unmarshal(raw, &wire); err != nil {
		return nil, err
	}
	out := make([]Salary, len(wire))
	for i, w := range wire {
		out[i] = Salary{w.Currency, w.Value.UnitText, w.Value.MinValue, w.Value.MaxValue}
	}
	return out, nil
}

// parseJobDetailHTML builds a posting from the detail page's own markup, for
// the postings engage renders without a JSON-LD block. The page layout is
// identical either way, so the headline, employer, and section bodies are all
// recoverable; the machine-readable extras the JSON-LD carries (datePosted,
// employmentType, structured salary bounds, and the postal address) have no
// HTML equivalent and stay zero. The salary and location text survive as
// sections.
//
// The h1 is rendered as "<job title> / <company name>"; the company table is
// the fallback for a page whose h1 carries no company half.
func parseJobDetailHTML(doc *goquery.Document) (*JobDetail, error) {
	sections := parseSections(doc)
	title, company, ok := strings.Cut(normSpace(doc.Find("h1").First().Text()), "/")
	title, company = normSpace(title), normSpace(company)
	if !ok {
		company = ""
	}
	if title == "" && len(sections) == 0 {
		return nil, errors.New("no application/ld+json script and no parsable detail markup: not a recognized detail page")
	}
	if company == "" {
		for _, th := range doc.Find("th").EachIter() {
			if normSpace(th.Text()) == "会社名" {
				company = normSpace(th.Next().Text())
				break
			}
		}
	}
	return &JobDetail{Title: title, Organization: Organization{Name: company}, Sections: sections}, nil
}

// parseSections reads every dl.dataSet block that carries an h2.item
// heading: the detail page's own rendering of description sub-sections
// (仕事内容, 応募資格・条件, 勤務時間, ...). Board-page dl.dataSet blocks
// (salary/area) have no h2.item and are skipped.
func parseSections(doc *goquery.Document) []Section {
	var sections []Section
	for _, dl := range doc.Find("dl.dataSet").EachIter() {
		h2 := dl.Find("h2.item").First()
		text := normSpace(dl.Find("dd.data").First().Text())
		if h2.Length() > 0 && text != "" {
			sections = append(sections, Section{normSpace(h2.Text()), text})
		}
	}
	return sections
}

func normSpace(s string) string { return strings.Join(strings.Fields(s), " ") }

//go:embed companies.yaml
var companiesYAML []byte

// Company is a confirmed organization listed on en-gage.net. Slug is the
// path segment in en-gage.net/{slug}/ and the provider's tenant key. Name is
// the company's own name, exactly as en-gage.net renders it. Every curated
// entry was verified live: HTTP 200 on the tenant board, a matching company
// name, and at least one parsed job.
type Company struct {
	Name string `yaml:"company" json:"company"`
	Slug string `yaml:"slug" json:"slug"`
}

func (c Company) CareersURL() string { return "https://en-gage.net/" + c.Slug + "/" }

var (
	Companies       = roster.MustLoadWith("engage", companiesYAML, companySpec)
	CompaniesBySlug = roster.Index(Companies, func(c Company) string { return c.Slug })
	companySpec     = roster.Spec[Company]{
		Name:       func(c Company) string { return c.Name },
		Key:        func(c Company) string { return c.Slug },
		KeyLabel:   "slug",
		UniqueName: true,
		Validate:   func(c *Company) error { return roster.ValidateSlug(c.Name, c.Slug) },
	}
)
