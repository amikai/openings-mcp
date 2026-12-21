// Package jobindex searches public job listings on Jobindex.dk, Denmark's
// largest commercial job board.
//
// Search is HTML: results live in a `var Stash = {...}` blob on /jobsoegning
// (the former /jobsoegning.json endpoint returns 204). There is no stable
// public search DTO — only reverse-engineered Stash — so search results are
// []map[string]any pass-through bags with light slimming (see SearchResponse
// and slimJobResult for why). Card "html" is dropped; we do not re-parse
// fullcard markup when structured keys already exist.
//
// Detail uses /vis-job/{tid} so the client stays on Jobindex instead of
// following /jobannonce/{tid}'s off-site employer redirects; detail fields are
// scraped HTML with the same key names as search where concepts match — no
// invented merged deadline fields. Detail is a typed struct because we own
// that scrape surface; search is a map because we do not own Stash's shape.
//
// See also: https://github.com/MadsLorentzen/ai-job-search
package jobindex

import (
	"bytes"
	"cmp"
	"context"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

// DefaultPageSize is Jobindex's fixed search page size observed live.
const DefaultPageSize = 20

// Sort order for search results (query param sort=).
const (
	SortScore = "score"
	SortDate  = "date"
)

//go:embed testdata/*
var testdataFS embed.FS

func td(name string) []byte {
	b, _ := testdataFS.ReadFile("testdata/" + name)
	return b
}

var (
	jobindexHeaders = map[string]string{
		"User-Agent":      "Mozilla/5.0 (compatible; openings-mcp/jobindex)",
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "da,en;q=0.9",
	}
	reJobID = regexp.MustCompile(`(?i)^[a-z]\d+$`)
)

// Client talks to Jobindex.dk's public HTML search surface.
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// JobsRequest is a server-side search. Keyword may be empty to browse, but
// Jobindex returns broader noise without it.
type JobsRequest struct {
	Keyword string
	// Area is an optional path slug (e.g. "storkoebenhavn"). Free-text cities
	// can instead be included in Keyword.
	Area string
	// Page is 1-based. Zero means page 1.
	Page int
	// JobAgeDays caps posting age (1, 7, 14, 30). Zero means no filter.
	JobAgeDays int
	// Sort is SortScore (default) or SortDate.
	Sort string
}

// SearchResponse is the Stash searchResponse object from /jobsoegning, plus the
// request page. Field names mostly match Jobindex's embedded JSON (hitcount,
// total_pages, results).
//
// Why Results is []map[string]any (not a typed struct):
//
//   - Jobindex has no public JSON search API; /jobsoegning.json is 204. Results
//     are reverse-engineered from the HTML-embedded Stash blob. Key sets are
//     incomplete and unstable (optional nulls, occasional geojson/source/…),
//     so a fixed DTO would either drop unknown fields or churn on every Stash
//     tweak. A map is a pass-through bag: decode path is already map[string]any.
//   - We deliberately avoid re-shaping into a thin "card" schema. Mapping to
//     id/title/company loses Jobindex-native keys (tid, apply_deadline_asap)
//     that MCP agents and debug CLI callers need for detail lookup and fidelity.
//   - MCP documents typical keys in the tool jsonschema description instead of
//     encoding a closed Go type into the schema.
//
// Why only light renames / drops per result (see slimJobResult):
//
//   - firstdate→posted_at, lastdate→expired_at: same ISO date names as
//     ats.JobSummary.PostedAt so agents do not relearn Jobindex-only names.
//   - single url: tracking /c?t=… and share/apply twins confuse "open this job";
//     one apply/open destination is enough.
//   - drop html card markup: it is UI fullcard HTML, redundant with structured
//     fields and huge/brittle to re-parse; structured Stash keys already carry
//     tid/headline/company/area/dates.
//   - company name-only: homeurl is employer marketing, not the job apply link.
type SearchResponse struct {
	Hitcount   int              `json:"hitcount"`
	TotalPages int              `json:"total_pages,omitempty"`
	Results    []map[string]any `json:"results"`
	// Page is the 1-based page that was requested. It is not a Stash field.
	Page int `json:"page"`
}

// JobDetail is scraped from the /vis-job/{tid} HTML page. Field names mirror
// search output where concepts match. No deadline synthesis (e.g. ASAP).
// URL is the single link for applying/opening the job (prefer "Se jobbet"
// deep link, else the Jobindex vis-job page).
type JobDetail struct {
	Tid      string         `json:"tid"`
	Headline string         `json:"headline"`
	Company  map[string]any `json:"company,omitempty"` // name only
	Area     string         `json:"area,omitempty"`
	// PostedAt is when the ad was published (Jobindex firstdate), ISO 8601 date
	// (YYYY-MM-DD), same convention as ats.JobSummary.PostedAt.
	PostedAt string `json:"posted_at,omitempty"`
	// URL is where to open/apply for this job.
	URL string `json:"url,omitempty"`
	// Description is plain text from og:description and/or the body appetizer.
	Description string `json:"description,omitempty"`
	// EmploymentType / Hours / ApplyDeadline are only set when the page's
	// jix-info labels expose them; values are the page text, unnormalized.
	EmploymentType string `json:"employment_type,omitempty"`
	Hours          string `json:"hours,omitempty"`
	ApplyDeadline  string `json:"apply_deadline,omitempty"`
}

// NewClient builds a Client. When httpClient is nil, http.DefaultClient is used.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// Jobs searches Jobindex and returns the Stash searchResponse payload.
func (c *Client) Jobs(ctx context.Context, req *JobsRequest) (*SearchResponse, error) {
	if req == nil {
		req = &JobsRequest{}
	}
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse base URL: %w", err)
	}
	u = u.JoinPath("/jobsoegning", strings.Trim(req.Area, "/"))
	q := u.Query()
	if req.Keyword != "" {
		q.Set("q", req.Keyword)
	}
	if req.Page > 1 {
		q.Set("page", strconv.Itoa(req.Page))
	}
	if req.JobAgeDays > 0 {
		q.Set("jobage", strconv.Itoa(req.JobAgeDays))
	}
	sort := cmp.Or(req.Sort, SortScore)
	if sort != SortScore && sort != SortDate {
		return nil, fmt.Errorf("invalid sort %q (want %q or %q)", sort, SortScore, SortDate)
	}
	if sort != SortScore {
		q.Set("sort", sort)
	}
	u.RawQuery = q.Encode()
	body, err := c.get(ctx, u.String())
	if err != nil {
		return nil, err
	}
	return parseSearchHTML(body, max(req.Page, 1))
}

// JobDetail fetches /vis-job/{tid} and scrapes the HTML page.
func (c *Client) JobDetail(ctx context.Context, tid string) (*JobDetail, error) {
	if tid = strings.TrimSpace(tid); tid == "" {
		return nil, errors.New("job tid is required")
	}
	if strings.Contains(tid, "/") {
		tid = cmp.Or(tidFromURL(tid), tid)
	}
	body, err := c.get(ctx, c.baseURL+"/vis-job/"+url.PathEscape(tid))
	if err != nil {
		return nil, err
	}
	return parseDetailHTML(body, tid)
}

func (c *Client) get(ctx context.Context, rawURL string) ([]byte, error) {
	data, err := httpx.GetBytes(ctx, c.httpClient, rawURL, jobindexHeaders)
	var se *httpx.StatusError
	if errors.As(err, &se) {
		if se.Code == http.StatusNotFound {
			return nil, errors.New("jobindex: not found")
		}
		return nil, fmt.Errorf("jobindex: unexpected status %d for %s", se.Code, rawURL)
	}
	return data, err
}

func tidFromURL(raw string) string {
	for _, seg := range []string{"/jobannonce/", "/vis-job/"} {
		if i := strings.LastIndex(raw, seg); i >= 0 {
			rest := raw[i+len(seg):]
			if j := strings.IndexAny(rest, "?#/"); j >= 0 {
				return rest[:j]
			}
			return rest
		}
	}
	return ""
}

// parseSearchHTML extracts Stash searchResponse and returns it with upstream
// field names. Per result we drop card "html" and collapse job links to a
// single "url" (apply destination).
//
// Stash extraction (marker scan + JSON decode + nested searchResponse walk)
// follows the Jobindex skill helpers in:
//
//	https://github.com/MadsLorentzen/ai-job-search/blob/dd6d7efea6c9d0c0d439871c5fc323e57b6a1f58/.agents/skills/jobindex-search/cli/src/helpers.ts
//
// (extractStash / parseSearchPage / findSearchResponse; see comments there on
// /jobsoegning.json returning 204 and results living in var Stash.)
func parseSearchHTML(data []byte, pageNum int) (*SearchResponse, error) {
	_, rest, ok := bytes.Cut(data, []byte("var Stash = "))
	if !ok {
		return nil, errors.New("jobindex: Stash blob not found")
	}
	// json.Decoder stops at the closing brace, so the trailing `;</script>`
	// and the rendered page tail are never read.
	var stash map[string]any
	if err := json.NewDecoder(bytes.NewReader(rest)).Decode(&stash); err != nil {
		return nil, fmt.Errorf("jobindex: parse Stash JSON: %w", err)
	}
	sr := findSearchResponse(stash)
	if sr == nil {
		return nil, errors.New("jobindex: searchResponse not found in Stash")
	}
	rawResults, _ := sr["results"].([]any)
	// Keep upstream keys with light renames, instead of a typed JobResult or
	// parsing the result[].html cards: card markup is for rendering, changes
	// with CSS, and duplicates data already present as tid/headline/company/….
	// Unknown keys pass through so a Stash field we do not model yet still
	// reaches MCP without a client release. Rename only dates that collide
	// with our cross-provider vocabulary; collapse URL variants so callers do
	// not pick a tracking link by mistake.
	//
	//   - firstdate → posted_at, lastdate → expired_at (ISO 8601 dates)
	//   - single url for open/apply (prefer apply_url, app_apply_url, share_url,
	//     last resort a vis-job URL built from tid)
	//   - drops: html, tracking url, share_url/apply_url twins, company profile
	//     links (company stays name-only)
	results := make([]map[string]any, 0, len(rawResults))
	for _, item := range rawResults {
		if m, ok := item.(map[string]any); ok {
			str := func(k string) string {
				s, _ := m[k].(string)
				return strings.TrimSpace(s)
			}
			if s := str("firstdate"); s != "" {
				m["posted_at"] = s
			}
			if s := str("lastdate"); s != "" {
				m["expired_at"] = s
			}
			u := cmp.Or(str("apply_url"), str("app_apply_url"), str("share_url"))
			if u == "" && str("tid") != "" {
				u = "https://www.jobindex.dk/vis-job/" + str("tid")
			}
			for _, k := range []string{"html", "url", "share_url", "apply_url", "app_apply_url", "firstdate", "lastdate"} {
				delete(m, k)
			}
			if u != "" {
				m["url"] = u
			}
			for _, k := range []string{"company", "workplace_company"} {
				if cm, ok := m[k].(map[string]any); ok {
					if name, _ := cm["name"].(string); name != "" {
						m[k] = map[string]any{"name": name}
					} else {
						delete(m, k)
					}
				}
			}
			results = append(results, m)
		}
	}
	return &SearchResponse{
		Hitcount: asInt(sr["hitcount"]),
		// total_pages is only set when present upstream; do not synthesize it
		// under the same field name (callers must not confuse derived values
		// with Stash).
		TotalPages: asInt(sr["total_pages"]),
		Results:    results,
		Page:       max(pageNum, 1),
	}, nil
}

// findSearchResponse walks the Stash tree for searchResponse.results.
func findSearchResponse(node any) map[string]any {
	switch n := node.(type) {
	case map[string]any:
		if sr, ok := n["searchResponse"].(map[string]any); ok {
			if _, has := sr["results"]; has {
				return sr
			}
		}
		for _, v := range n {
			if found := findSearchResponse(v); found != nil {
				return found
			}
		}
	case []any:
		for _, v := range n {
			if found := findSearchResponse(v); found != nil {
				return found
			}
		}
	}
	return nil
}

func parseDetailHTML(data []byte, tid string) (*JobDetail, error) {
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("jobindex: parse detail HTML: %w", err)
	}
	og := map[string]string{}
	for _, s := range doc.Find("meta[property]").EachIter() {
		if p, c := s.AttrOr("property", ""), s.AttrOr("content", ""); p != "" && c != "" {
			og[p] = c
		}
	}
	h1 := strings.TrimSpace(doc.Find("h1").First().Text())
	h1 = strings.TrimSpace(strings.TrimPrefix(strings.TrimPrefix(h1, "Job ad: "), "Jobannonce: "))
	d := &JobDetail{
		Tid:         tid,
		Headline:    cmp.Or(og["og:title"], h1),
		Description: og["og:description"],
		Area:        strings.TrimSpace(doc.Find("span.jix_robotjob--area").First().Text()),
		// Single apply/open URL: prefer "Se jobbet" deep link, else og:url / vis-job.
		URL: cmp.Or(
			strings.TrimSpace(doc.Find("a.seejobdesktop, a.seejobmobil").First().AttrOr("href", "")),
			strings.TrimSpace(og["og:url"]),
		),
	}
	if d.Headline == "" {
		return nil, errors.New("jobindex: could not parse job headline (not a job page?)")
	}
	// Company name only — no profile/home URLs.
	if el := doc.Find(".jix-toolbar-top__company").First(); el.Length() > 0 {
		if name := cmp.Or(strings.TrimSpace(el.Find("a").First().Text()), strings.TrimSpace(el.Text())); name != "" {
			d.Company = map[string]any{"name": name}
		}
	}
	if dt := strings.TrimSpace(doc.Find("time[datetime]").First().AttrOr("datetime", "")); dt != "" {
		if len(dt) >= 10 && dt[4] == '-' {
			dt = dt[:10]
		}
		d.PostedAt = dt
	}
	// PaidJob (hosted ads) and jix_robotjob-inner (aggregated r* ads).
	var paras []string
	for _, s := range doc.Find("div.PaidJob p, div.jix_robotjob-inner p").EachIter() {
		if t := strings.TrimSpace(s.Text()); t != "" {
			paras = append(paras, t)
		}
	}
	if body := strings.Join(paras, "\n\n"); len(body) > len(d.Description) {
		d.Description = body
	}
	// Only when the page literally labels a deadline — do not invent ASAP.
	for _, s := range doc.Find(".jix-info p").EachIter() {
		bText := s.Find("b").First().Text()
		label, val := strings.ToLower(strings.TrimSpace(bText)), strings.TrimSpace(strings.TrimPrefix(s.Text(), bText))
		switch {
		case strings.Contains(label, "ansættelsestype") || strings.Contains(label, "employment"):
			d.EmploymentType = val
		case strings.Contains(label, "arbejdstid") || strings.Contains(label, "working time"):
			d.Hours = val
		case strings.Contains(label, "ansøgningsfrist") || strings.Contains(label, "deadline"):
			d.ApplyDeadline = val
		}
	}
	if d.Tid == "" || !reJobID.MatchString(d.Tid) {
		d.Tid = cmp.Or(tidFromURL(d.URL), tidFromURL(og["og:url"]), d.Tid)
	}
	if d.URL == "" && d.Tid != "" {
		d.URL = "https://www.jobindex.dk/vis-job/" + d.Tid
	}
	return d, nil
}

func asInt(v any) int {
	switch n := v.(type) {
	case float64:
		return int(n)
	case int:
		return n
	case json.Number:
		i, _ := n.Int64()
		return int(i)
	case string:
		i, _ := strconv.Atoi(strings.ReplaceAll(n, ".", ""))
		return i
	}
	return 0
}

// NewMockServer returns an httptest.Server that serves Jobindex-shaped HTML
// fixtures so tests never hit the live site. The caller must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		// Filtered fixture when jobage is set (mirrors jobs_filtered_req.hurl).
		"/jobsoegning": mockhttp.QuerySwitch("jobage",
			map[string]http.HandlerFunc{"": mockhttp.HTML(td("jobs_rsp.html"))},
			mockhttp.HTML(td("jobs_filtered_rsp.html")),
		),
		// Area-prefixed path still returns the main search fixture.
		"/jobsoegning/": mockhttp.HTML(td("jobs_rsp.html")),
		"/vis-job/": func(w http.ResponseWriter, r *http.Request) {
			switch id := strings.TrimPrefix(r.URL.Path, "/vis-job/"); {
			case id == "" || id == "missing999":
				http.NotFound(w, r)
			case id == "r13913566":
				// Aggregated (r*) postings use jix_robotjob-inner; hosted (h*) use
				// PaidJob. r13913566's employer has no Jobindex profile: plain-text
				// company, no link.
				mockhttp.WriteHTML(w, http.StatusOK, td("job_detail_robot_nolink_rsp.html"))
			case strings.HasPrefix(id, "r"):
				mockhttp.WriteHTML(w, http.StatusOK, td("job_detail_robot_rsp.html"))
			default:
				mockhttp.WriteHTML(w, http.StatusOK, td("job_detail_rsp.html"))
			}
		},
	})
}
