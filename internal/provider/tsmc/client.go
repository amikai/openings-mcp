package tsmc

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

const (
	defaultPerPage = 10
	jobsPath       = "/zh_TW/careers/SearchJobs/"
	jobDetailPath  = "/zh_TW/careers/JobDetail"
)

// Query parameter field IDs.
const (
	ParamLocation       = "1277"
	ParamCategory       = "558"
	ParamJobType        = "147"
	ParamEmploymentType = "542"
)

// Location values for field 1277.
const (
	LocTaiwan           = "13209"
	LocCanada           = "13210"
	LocChina            = "13211"
	LocGermanyDresden   = "2326764"
	LocGermanyMunich    = "4762540"
	LocJapanYokohama    = "13214"
	LocJapanOsaka       = "13215"
	LocJapanTsukuba     = "13216"
	LocJapanKumamoto    = "13217"
	LocKorea            = "13212"
	LocNetherlands      = "13213"
	LocUSAArizona       = "13221"
	LocUSACalifornia    = "13218"
	LocUSAMassachusetts = "13219"
	LocUSATexas         = "13220"
	LocUSAWashington    = "13222"
	LocUSAWashingtonDC  = "13223"
)

// Category values for field 558.
const (
	CatRD                      = "38617"
	CatSpecialtyTechnology     = "38618"
	CatICDesignTechnology      = "38619"
	CatManufacturing           = "38620"
	CatFacilityAndSafety       = "38621"
	CatProductDevelopment      = "38622"
	CatICPackagingTechnology   = "38623"
	CatTestingDevelopment      = "38635"
	CatQualityAndReliability   = "38624"
	CatIT                      = "38625"
	CatInternalAudit           = "38626"
	CatBusinessDevelopment     = "38627"
	CatCustomerService         = "38628"
	CatCorporatePlanning       = "38629"
	CatFinance                 = "38630"
	CatHumanResources          = "38631"
	CatLegal                   = "38632"
	CatMaterialsManagement     = "38633"
	CatCorporateSustainability = "7898835"
	CatAdministration          = "38634"
	CatAccessibilityInclusion  = "38636"
)

// Job type values for field 147.
const (
	JobTypeTechnician        = "5710"
	JobTypeAssociateEngineer = "39075"
	JobTypeEngineer          = "5709"
	JobTypeManager           = "5708"
	JobTypeOthers            = "39076"
)

// Employment type values for field 542.
const (
	EmployRegular        = "5701"
	EmployTemporary      = "5702"
	EmployIntern         = "13100"
	EmployApprenticeship = "4348108"
)

var totalRE = regexp.MustCompile(`\d+\s*-\s*\d+\s*of\s*(\d+)`)

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// JobsRequest treats Page as one-based. PerPage values below 1 use the
// default page size of 10.
type JobsRequest struct {
	Keyword         string
	Locations       []string
	Categories      []string
	JobTypes        []string
	EmploymentTypes []string
	Page            int
	PerPage         int
}

type JobsResponse struct {
	Total int
	Jobs  []Job
}

type Job struct {
	ID             string
	Slug           string
	Title          string
	Location       string
	CareerArea     string
	EmploymentType string
	Posted         string
}

type JobDetailResponse struct {
	ID               string
	Slug             string
	Title            string
	Company          string
	Location         string
	CareerArea       string
	JobType          string
	EmploymentType   string
	Posted           string
	Responsibilities string
	Qualifications   string
}

// NewClient uses [http.DefaultClient] when httpClient is nil.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    baseURL,
	}
}

func (c *Client) htmlHeaders() map[string]string {
	return map[string]string{
		"User-Agent":      httpx.BrowserUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
		"Referer":         c.baseURL + jobsPath,
	}
}

func (c *Client) jobsURL(p *JobsRequest) (string, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return "", err
	}
	u = u.JoinPath(jobsPath)
	if p.Keyword != "" {
		// The keyword is free text; JoinPath would treat "/" as a segment
		// separator and clean "..", so append it as one escaped segment.
		if strings.Trim(p.Keyword, ".") == "" {
			return "", fmt.Errorf("invalid keyword %q", p.Keyword)
		}
		basePath, baseRaw := u.Path, u.EscapedPath()
		if !strings.HasSuffix(basePath, "/") {
			basePath += "/"
			baseRaw += "/"
		}
		u.Path = basePath + p.Keyword
		u.RawPath = baseRaw + url.PathEscape(p.Keyword)
	}
	perPage := p.PerPage
	if perPage <= 0 {
		perPage = defaultPerPage
	}
	q := u.Query()
	q.Set("listFilterMode", "1")
	q.Set("jobRecordsPerPage", strconv.Itoa(perPage))
	if p.Page > 1 {
		if p.Page-1 > math.MaxInt/perPage {
			return "", fmt.Errorf("page %d is too large", p.Page)
		}
		q.Set("jobOffset", strconv.Itoa((p.Page-1)*perPage))
	}
	for k, vs := range map[string][]string{
		ParamLocation:       p.Locations,
		ParamCategory:       p.Categories,
		ParamJobType:        p.JobTypes,
		ParamEmploymentType: p.EmploymentTypes,
	} {
		for _, v := range vs {
			q.Add(k, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), nil
}

// Jobs returns summaries whose [Job.ID] values are accepted by [Client.JobDetail].
func (c *Client) Jobs(ctx context.Context, p *JobsRequest) (*JobsResponse, error) {
	rawURL, err := c.jobsURL(p)
	if err != nil {
		return nil, err
	}
	doc, err := httpx.GetHTML(ctx, c.httpClient, rawURL, c.htmlHeaders())
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	jobs, total, err := parseSearchHTML(doc)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	return &JobsResponse{Total: total, Jobs: jobs}, nil
}

// JobDetail expects a [Job.ID] returned by [Client.Jobs].
func (c *Client) JobDetail(ctx context.Context, jobID string) (*JobDetailResponse, error) {
	if jobID == "" {
		return nil, errors.New("job detail: empty job id")
	}
	doc, err := httpx.GetHTML(ctx, c.httpClient, c.baseURL+jobDetailPath+"?jobId="+url.QueryEscape(jobID)+"&source=External+Career+Site", c.htmlHeaders())
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	detail, ok := parseDetailHTML(doc)
	if !ok {
		return nil, fmt.Errorf("job detail %q: not found in response", jobID)
	}
	// The canonical link names the job the page is actually for; a mismatch
	// means upstream served different content than requested.
	if detail.ID != jobID {
		return nil, fmt.Errorf("job detail %q: response is for job %q", jobID, detail.ID)
	}
	return &detail, nil
}

// parseSearchHTML parses job cards and total count from a search results page.
// The results panel wraps both job cards and the "no matching jobs" notice,
// so its absence means a bot challenge or a redesigned page, not an empty
// search.
func parseSearchHTML(doc *goquery.Document) ([]Job, int, error) {
	if doc.Find("div.results__panel").Length() == 0 {
		return nil, 0, errors.New("unrecognized search page: results panel missing")
	}
	var total int
	if m := totalRE.FindStringSubmatch(doc.Text()); m != nil {
		total, _ = strconv.Atoi(m[1])
	}
	var jobs []Job
	for _, art := range doc.Find("article.article--result").EachIter() {
		var j Job
		if a := art.Find("a.link").First(); a.Length() > 0 {
			if u, err := url.Parse(a.AttrOr("href", "")); err == nil {
				j.ID = u.Query().Get("jobId")
			}
			j.Title = strings.TrimSpace(a.Text())
		}
		j.Location = strings.TrimSpace(art.Find("span.list-item-location").First().Text())
		j.CareerArea = strings.TrimSpace(art.Find("span.list-item-careerArea").First().Text())
		j.EmploymentType = strings.TrimSpace(art.Find("span.list-item-employmentType").First().Text())
		// zh_TW prefix: "職務張貼日: "
		if t := strings.TrimSpace(art.Find("span.list-item-posted").First().Text()); t != "" {
			_, j.Posted, _ = strings.Cut(t, ": ")
		}
		// xq -q "a[id^='shareButton--email']" -a "href" → mailto href, URL-decode body to get slug,
		// a path like /zh_TW/careers/JobDetail/{slug}/{id}.
		if u, err := url.Parse(art.Find(`a[id^='shareButton--email']`).First().AttrOr("href", "")); err == nil {
			if dec, err := url.QueryUnescape(u.Query().Get("body")); err == nil {
				if idx := strings.LastIndex(dec, "/JobDetail/"); idx >= 0 {
					if seg := strings.SplitN(dec[idx+len("/JobDetail/"):], "/", 2); len(seg) == 2 {
						j.Slug = seg[0]
					}
				}
			}
		}
		if j.ID != "" {
			jobs = append(jobs, j)
		}
	}
	return jobs, cmp.Or(total, len(jobs)), nil
}

// parseDetailHTML parses a job detail page.
// Field labels (zh_TW): "公司名稱", "工作地點", "專業領域", "職別", "職務類型", "職務張貼日"
// Field labels (zh_TW): "職務說明" (Responsibilities), "職務要求" (Qualifications) → multiline div children.
func parseDetailHTML(doc *goquery.Document) (JobDetailResponse, bool) {
	var d JobDetailResponse
	if u, err := url.Parse(doc.Find(`link[rel="canonical"]`).First().AttrOr("href", "")); err == nil {
		if parts := strings.Split(strings.Trim(u.Path, "/"), "/"); len(parts) >= 2 {
			d.ID, d.Slug = parts[len(parts)-1], parts[len(parts)-2]
		}
	}
	d.Title = strings.TrimSpace(doc.Find("h2.banner__text__title").First().Text())
	fields := map[string]*string{
		"公司名稱":  &d.Company,
		"工作地點":  &d.Location,
		"專業領域":  &d.CareerArea,
		"職別":    &d.JobType,
		"職務類型":  &d.EmploymentType,
		"職務張貼日": &d.Posted,
		"職務說明":  &d.Responsibilities,
		"職務要求":  &d.Qualifications,
	}
	// Each field group (label + value) lives in its own sibling
	// article.article--details element; collect label-value pairs from the
	// field divs, in document order. Value divs fall back to the full text
	// when they have no <div> children.
	for _, art := range doc.Find("article.article--details").EachIter() {
		var label string
		for _, n := range art.Find("div.article__content__view__field__label, div.article__content__view__field__value").EachIter() {
			if n.HasClass("article__content__view__field__label") {
				label = strings.TrimSpace(n.Text())
			} else if dst := fields[label]; dst != nil {
				var parts []string
				for _, c := range n.ChildrenFiltered("div").EachIter() {
					if t := strings.TrimSpace(c.Text()); t != "" {
						parts = append(parts, t)
					}
				}
				*dst = cmp.Or(strings.Join(parts, "\n"), strings.TrimSpace(n.Text()))
				label = ""
			}
		}
	}
	return d, d.Title != ""
}
