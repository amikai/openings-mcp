// Package asus provides a client and HTML parser for ASUS Careers
// (https://recruit.asus.com).
//
// # Filter options
//
// /Jobs/GetCities is the site's only JSON endpoint, and it serves cities
// alone. The category, country and experience options have no endpoint
// behind them: they exist only as the /Jobs search form's own controls, so
// [Client.Search] reads them off the page it already fetched and returns them
// on [SearchResponse] rather than this package compiling a table of its own.
//
// That is not only a matter of drift. REQ_TYPEs_Prefix takes the category's
// localized label as its value, and the site is bilingual — a session that
// visited /Home/SetLanguage?culture=en-US submits "Research and Development"
// where a zh-TW one submits "研究發展". A table compiled into this package
// would be right for one locale and silently wrong for the other; the form
// is right for whichever locale served it.
//
// Silently is the operative word: the board drops a REQ_TYPEs_Prefix or
// WORK_EXP value it does not recognize and answers with the whole board, so a
// stale value reads as an unfiltered result set rather than an error. An
// unknown Location, in contrast, matches nothing.
//
// # Country codes
//
// Country codes follow ISO 3166-1 alpha-2 (e.g. TW, US, JP, CN), except
// Slovenia which uses "SL" instead of standard "SI". The list is a master
// table of every country ASUS operates in, not the countries currently
// hiring, so a valid code can legitimately return zero jobs.
package asus

import (
	"cmp"
	"context"
	"embed"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

//go:embed testdata/*
var testdataFS embed.FS

func td(name string) []byte {
	b, _ := testdataFS.ReadFile("testdata/" + name)
	return b
}

var (
	htmlHeaders = map[string]string{
		"User-Agent": httpx.BrowserUA,
		"Accept":     "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
	}
	jobNoPattern = regexp.MustCompile(`^([A-Z0-9]{5,10})\s+`)
	pagePattern  = regexp.MustCompile(`[?&]page=(\d+)`)
	tagPattern   = regexp.MustCompile(`<[^>]*>`)
	nbspReplacer = strings.NewReplacer("\u00a0", " ", "&nbsp;", " ")
	htmlReplacer = strings.NewReplacer("<br>", "\n", "<br/>", "\n", "<br />", "\n", "</p>", "\n", "<p>", "")
	entReplacer  = strings.NewReplacer("\u00a0", " ", "&nbsp;", " ", "&lt;", "<", "&gt;", ">", "&amp;", "&")
)

type (
	Client struct {
		httpClient *http.Client
		baseURL    string
	}
	// SearchRequest configures a query to /Jobs. Categories and Experience take
	// the values the search form offers, which [SearchResponse] carries; the board
	// ignores a value it does not recognize and answers with the unfiltered board,
	// so a wrong one reads as "this category has every job" rather than an error.
	// Location is the exception: an unknown country code matches nothing.
	SearchRequest struct {
		Keyword    string
		Location   string
		City       string
		Experience string
		Categories []string
		Page       int
	}
	// SearchResponse contains the parsed jobs, pagination state, and the filter
	// options the page offers.
	SearchResponse struct {
		Jobs        []JobSummary `json:"jobs"`
		TotalPages  int          `json:"totalPages"`
		CurrentPage int          `json:"currentPage"`
		// Categories, Countries, and Experiences are the search form's own
		// options, read off whichever /Jobs page served this response. Every page
		// carries the full form, empty result pages included.
		//
		// Category values are the localized labels themselves, so they only filter
		// for the locale that served them (see the package doc). Country and
		// experience values are locale-independent codes.
		Categories  []FilterOption `json:"categories,omitempty"`
		Countries   []FilterOption `json:"countries,omitempty"`
		Experiences []FilterOption `json:"experiences,omitempty"`
	}
	// FilterOption is one entry of a /Jobs search-form control: Value is what the
	// form submits, Label the text shown next to it.
	FilterOption struct {
		Value string `json:"value"`
		Label string `json:"label"`
	}
	JobSummary struct {
		ID         string `json:"id"`
		JobNo      string `json:"jobNo,omitempty"`
		Title      string `json:"title"`
		Category   string `json:"category,omitempty"`
		Location   string `json:"location,omitempty"`
		Experience string `json:"experience,omitempty"`
		Education  string `json:"education,omitempty"`
		DetailURL  string `json:"detailUrl,omitempty"`
		ApplyURL   string `json:"applyUrl,omitempty"`
	}
	JobDetail struct {
		ID             string `json:"id"`
		JobNo          string `json:"jobNo,omitempty"`
		Title          string `json:"title"`
		Category       string `json:"category,omitempty"`
		Location       string `json:"location,omitempty"`
		Experience     string `json:"experience,omitempty"`
		Education      string `json:"education,omitempty"`
		EmploymentType string `json:"employmentType,omitempty"`
		Description    string `json:"description,omitempty"`
		Requirements   string `json:"requirements,omitempty"`
		ApplyURL       string `json:"applyUrl,omitempty"`
	}
	CityItem struct {
		Disabled bool   `json:"disabled"`
		Selected bool   `json:"selected"`
		Text     string `json:"text"`
		Value    string `json:"value"`
	}
)

func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    cmp.Or(strings.TrimRight(baseURL, "/"), "https://recruit.asus.com"),
	}
}

func (c *Client) Search(ctx context.Context, req *SearchRequest) (*SearchResponse, error) {
	if req == nil {
		req = &SearchRequest{}
	}
	if req.Page < 0 {
		return nil, fmt.Errorf("page must be >= 1, got %d", req.Page)
	}
	q := url.Values{}
	for k, v := range map[string]string{
		"Keyword":  req.Keyword,
		"Location": req.Location,
		"City":     req.City,
		"WORK_EXP": req.Experience,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	for _, cat := range req.Categories {
		if cat != "" {
			q.Add("REQ_TYPEs_Prefix", cat)
		}
	}
	if req.Page > 1 {
		q.Set("page", strconv.Itoa(req.Page))
	}
	searchURL := c.baseURL + "/Jobs"
	if enc := q.Encode(); enc != "" {
		searchURL += "?" + enc
	}
	doc, err := httpx.GetHTML(ctx, c.httpClient, searchURL, htmlHeaders)
	if err != nil {
		return nil, fmt.Errorf("search failed: %w", err)
	}
	return parseSearchDoc(doc, c.baseURL), nil
}

func (c *Client) Detail(ctx context.Context, id string) (*JobDetail, error) {
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("job id cannot be empty")
	}
	doc, err := httpx.GetHTML(ctx, c.httpClient, c.baseURL+"/Jobs/Detail?"+url.Values{"sn": {id}}.Encode(), htmlHeaders)
	if err != nil {
		var se *httpx.StatusError
		if errors.As(err, &se) && (se.Code == http.StatusInternalServerError || se.Code == http.StatusNotFound) {
			return nil, fmt.Errorf("job %q not found (status %d)", id, se.Code)
		}
		return nil, fmt.Errorf("detail failed: %w", err)
	}
	return parseDetailDoc(doc, id, c.baseURL)
}

func (c *Client) GetCities(ctx context.Context, countryCode string) ([]CityItem, error) {
	if strings.TrimSpace(countryCode) == "" {
		return nil, errors.New("country code cannot be empty")
	}
	cities, err := httpx.GetJSON[[]CityItem](
		ctx, c.httpClient,
		c.baseURL+"/Jobs/GetCities?"+url.Values{"countryTw": {countryCode}}.Encode(),
		map[string]string{"Accept": "application/json"},
	)
	if err != nil {
		return nil, fmt.Errorf("getCities failed: %w", err)
	}
	for i := range cities {
		cities[i].Text, cities[i].Value = strings.TrimSpace(cities[i].Text), strings.TrimSpace(cities[i].Value)
	}
	return cities, nil
}

func parseSearchDoc(doc *goquery.Document, baseURL string) *SearchResponse {
	var jobs []JobSummary
	cell := func(s *goquery.Selection, zh, en string) string {
		return cleanText(s.Find(`td[data-label*="` + zh + `"], td[data-label*="` + en + `"]`).Text())
	}
	for _, s := range doc.Find("table.Rwd-Table tbody tr").EachIter() {
		title := cell(s, "職缺名稱", "Job Title")
		if title == "" {
			continue
		}
		var id, detailURL string
		if href := s.Find(`a[href*="Jobs/Detail?sn="], a[href*="Detail?sn="]`).AttrOr("href", ""); href != "" {
			detailURL = resolveURL(baseURL, href)
			if u, err := url.Parse(href); err == nil {
				id = u.Query().Get("sn")
			}
		}
		jobs = append(jobs, JobSummary{
			ID:         id,
			JobNo:      match1(jobNoPattern, title),
			Title:      title,
			Category:   cell(s, "職務類別", "Category"),
			Location:   cell(s, "工作地區", "Location"),
			Experience: cell(s, "工作年資", "Experience"),
			Education:  cell(s, "教育程度", "Education"),
			DetailURL:  detailURL,
			ApplyURL:   resolveURL(baseURL, s.Find(`a[href*="SignIn"]`).AttrOr("href", "")),
		})
	}
	cur, total := 0, 0
	if len(jobs) > 0 {
		cur, total = 1, 1
		if n, err := strconv.Atoi(cleanText(doc.Find(".pagination li.active span, .w3-pagination li.active span").Text())); err == nil {
			cur = n
		}
		skipToLast := doc.Find(".pagination li.PagedList-skipToLast a, .w3-pagination li.PagedList-skipToLast a")
		if tp, err := strconv.Atoi(match1(pagePattern, skipToLast.AttrOr("href", ""))); err == nil {
			total = tp
		} else {
			for _, s := range doc.Find(`.pagination a[href*="page="], .w3-pagination a[href*="page="]`).EachIter() {
				if tp, err := strconv.Atoi(match1(pagePattern, s.AttrOr("href", ""))); err == nil {
					total = max(total, tp)
				}
			}
			total = max(total, cur)
		}
	}
	// opts reads one search-form control's options, skipping the valueless
	// placeholder ("請選擇" / "Select"). select#City is deliberately not read: a
	// served page renders it empty and the site fills it from /Jobs/GetCities once
	// a country is picked, so cities come from [Client.GetCities] instead.
	opts := func(sel string, fn func(*goquery.Selection) string) (out []FilterOption) {
		for _, s := range doc.Find(sel).EachIter() {
			if val := cleanText(s.AttrOr("value", "")); val != "" {
				out = append(out, FilterOption{Value: val, Label: cmp.Or(cleanText(fn(s)), val)})
			}
		}
		return out
	}
	return &SearchResponse{
		Jobs:        jobs,
		TotalPages:  total,
		CurrentPage: cur,
		// The category checkboxes are the only place the board publishes the values
		// REQ_TYPEs_Prefix accepts. The label is the <label> the checkbox shares
		// its <li> with, which spells the same text as the value.
		Categories: opts("input[name='REQ_TYPEs_Prefix']", func(s *goquery.Selection) string {
			return s.Parent().Find("label").First().Text()
		}),
		Countries:   opts("select#Location option", (*goquery.Selection).Text),
		Experiences: opts("select#WORK_EXP option", (*goquery.Selection).Text),
	}
}

func parseDetailDoc(doc *goquery.Document, id, baseURL string) (*JobDetail, error) {
	title := cleanText(doc.Find(".Detail-Title h1").Text())
	if title == "" {
		return nil, fmt.Errorf("job detail not found for id %q", id)
	}
	info := func(zh, en string) string {
		sel := `table.Rwd-Table-Info td[data-label="` + zh + `"], table.Rwd-Table-Info td[data-label="` + en + `"]`
		return cleanText(doc.Find(sel).Text())
	}
	d := &JobDetail{
		ID:             id,
		JobNo:          match1(jobNoPattern, title),
		Title:          title,
		Category:       info("職務類別", "Category"),
		Location:       info("工作地區", "Location"),
		Experience:     info("工作年資", "Experience"),
		Education:      info("教育程度", "Education"),
		EmploymentType: info("性質", "Job Type"),
		ApplyURL:       resolveURL(baseURL, doc.Find(`a[href*="SignIn"][href*="Detail"]`).AttrOr("href", "")),
	}
	for _, s := range doc.Find(".Detail-InfoText > div").EachIter() {
		h3, text := cleanText(s.Find("h3").Text()), cleanBlockText(s.Find("p"))
		if low := strings.ToLower(h3); strings.Contains(h3, "工作說明") || strings.Contains(low, "description") {
			d.Description = text
		} else if strings.Contains(h3, "需求條件") || strings.Contains(low, "requirements") || strings.Contains(low, "qualifications") {
			d.Requirements = text
		}
	}
	return d, nil
}

func match1(re *regexp.Regexp, s string) string {
	if m := re.FindStringSubmatch(s); len(m) > 1 {
		return m[1]
	}
	return ""
}

func cleanText(s string) string {
	return strings.Join(strings.Fields(nbspReplacer.Replace(s)), " ")
}

func cleanBlockText(s *goquery.Selection) string {
	raw, err := s.Html()
	if s.Length() == 0 || err != nil {
		return cleanText(s.Text())
	}
	var cleaned []string
	for _, l := range strings.Split(entReplacer.Replace(tagPattern.ReplaceAllString(htmlReplacer.Replace(raw), "")), "\n") {
		if t := strings.TrimSpace(l); t != "" {
			cleaned = append(cleaned, t)
		}
	}
	return strings.Join(cleaned, "\n")
}

func resolveURL(base, ref string) string {
	b, err1 := url.Parse(base)
	r, err2 := url.Parse(ref)
	if ref == "" || err1 != nil || err2 != nil {
		return ref
	}
	return b.ResolveReference(r).String()
}

func NewMockServer() *httptest.Server {
	return mockhttp.Server(map[string]http.HandlerFunc{
		"/Jobs/Detail": mockhttp.QuerySwitch(
			"sn",
			map[string]http.HandlerFunc{
				"762c08de-1daa-4aa8-9668-d8a746ce24a8": mockhttp.HTML(td("job_detail_rsp.html")),
			},
			mockhttp.HTMLStatus(http.StatusInternalServerError, td("job_not_found_rsp.html")),
		),
		"/Jobs/GetCities": mockhttp.QuerySwitch(
			"countryTw",
			map[string]http.HandlerFunc{"TW": mockhttp.JSONUTF8(td("cities_rsp.json"))},
			mockhttp.JSONUTF8([]byte("[]")),
		),
		"/Jobs": func(w http.ResponseWriter, r *http.Request) {
			q := r.URL.Query()
			switch kw := q.Get("Keyword"); {
			case kw == "xyz999foobar":
				mockhttp.WriteHTML(w, http.StatusOK, td("jobs_empty_rsp.html"))
			// The real site keys the locale off a culture cookie whose name embeds a
			// deployment-specific GUID ("hrisweb.<guid>"), so match on the value
			// (en-US picked at /Home/SetLanguage) rather than pinning that name.
			case slices.ContainsFunc(r.Cookies(), func(c *http.Cookie) bool {
				return strings.Contains(c.Value, "en-US")
			}):
				mockhttp.WriteHTML(w, http.StatusOK, td("jobs_en_rsp.html"))
			case kw != "" || q.Get("Location") != "" || len(q["REQ_TYPEs_Prefix"]) > 0:
				mockhttp.WriteHTML(w, http.StatusOK, td("jobs_filtered_rsp.html"))
			default:
				mockhttp.WriteHTML(w, http.StatusOK, td("jobs_rsp.html"))
			}
		},
	})
}
