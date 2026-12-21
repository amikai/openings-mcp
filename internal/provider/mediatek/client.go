// Package mediatek reads job listings and details from the public MediaTek Careers
// site.
//
// MediaTek publishes an undocumented tRPC JSON search endpoint and
// server-rendered HTML detail pages. The client intentionally does not use
// browser automation or an OpenAPI-generated client.
package mediatek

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
	"strings"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

const (
	defaultLimit = 6
	maxLimit     = 100
	searchPath   = "/api/trpc/job.getJobs"
)

// FilterOption is a human-readable label and the opaque value accepted by
// MediaTek's public search API.
type FilterOption struct {
	Label string
	Code  string
}

var (
	jobIDRE    = regexp.MustCompile(`^[A-Z]{3,4}[0-9]+$`)
	mtkHeaders = map[string]string{
		"User-Agent":      httpx.BrowserUA,
		"Accept":          "application/json, text/html, application/xhtml+xml;q=0.9, */*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
		// The Next.js locale middleware redirects a cookie-less request back to
		// the same path. The browser normally sets this cookie on the first page
		// load; the provider is intentionally stateless, so send the stable public
		// English locale explicitly.
		"Cookie": "NEXT_LOCALE=en",
	}
)

var CategoryOptions = []FilterOption{
	{Label: "Adminstrator", Code: "9001"},
	{Label: "Algorithm & Architecture", Code: "9002"},
	{Label: "Analog_RF", Code: "9029"},
	{Label: "Application & Customer Support", Code: "9003"},
	{Label: "Audit", Code: "9007"},
	{Label: "Chip Design", Code: "9009"},
	{Label: "Finance", Code: "9010"},
	{Label: "General Management", Code: "9011"},
	{Label: "Human Resources", Code: "9012"},
	{Label: "Information Technology", Code: "9013"},
	{Label: "Legal & Patent", Code: "9014"},
	{Label: "Manufacturing & Quality", Code: "9015"},
	{Label: "Marcom", Code: "9016"},
	{Label: "Process Technology Development", Code: "9017"},
	{Label: "SQA & Testing", Code: "9021"},
	{Label: "Sales & Marketing", Code: "9019"},
	{Label: "Software", Code: "9020"},
	{Label: "System Application", Code: "9022"},
	{Label: "Technology/Project Management", Code: "9023"},
}

var WorkExperienceOptions = []FilterOption{
	{Label: "Less than 2 Years Work Expe.", Code: "0002"},
	{Label: "More than 2 Years Work Expe.", Code: "0003"},
	{Label: "More than 4 Years Work Expe.", Code: "0004"},
	{Label: "More than 6 Years Work Expe.", Code: "0005"},
	{Label: "More than 8 Years Work Expe.", Code: "0006"},
	{Label: "No Work Expe.", Code: "0011"},
}

var LocationOptions = []FilterOption{
	{Label: "Dubai", Code: "0000040950"},
	{Label: "Australia", Code: "9029"},
	{Label: "Beijing", Code: "0000009291"},
	{Label: "Hefei", Code: "0000009293"},
	{Label: "Shenzhen", Code: "0000009294"},
	{Label: "Chengdu", Code: "0000019031"},
	{Label: "Wuhan", Code: "0000040453"},
	{Label: "Shanghai", Code: "0000040455"},
	{Label: "Düsseldorf", Code: "9028"},
	{Label: "Aalborg", Code: "0000009301"},
	{Label: "Cairo", Code: "9041"},
	{Label: "Oulu", Code: "0000182103"},
	{Label: "Cambourne", Code: "0000009302"},
	{Label: "Kent", Code: "0000009303"},
	{Label: "West Malling", Code: "9026"},
	{Label: "London", Code: "9042"},
	{Label: "Noida", Code: "0000009297"},
	{Label: "Bangalore", Code: "0000168800"},
	{Label: "Mumbai", Code: "9021"},
	{Label: "Tokyo", Code: "0000188587"},
	{Label: "Seongnam", Code: "0000009298"},
	{Label: "Seoul", Code: "9040"},
	{Label: "Warsaw", Code: "9030"},
	{Label: "REMOTE-Poland", Code: "9032"},
	{Label: "Linköping", Code: "0000096722"},
	{Label: "Stockholm", Code: "0000155756"},
	{Label: "Singapore", Code: "0000009296"},
	{Label: "Taipei", Code: "0000009255"},
	{Label: "HsinChu", Code: "0000009256"},
	{Label: "ChuPei", Code: "0000073451"},
	{Label: "Taipei (XS)", Code: "9020"},
	{Label: "Tainan", Code: "9031"},
	{Label: "San Jose, CA", Code: "0000009305"},
	{Label: "Woburn, MA", Code: "0000120307"},
	{Label: "Austin, TX", Code: "0000120308"},
	{Label: "Irvine, CA", Code: "0000142403"},
	{Label: "San Diego, CA", Code: "0000142856"},
	{Label: "Warren, NJ", Code: "9034"},
	{Label: "Dallas, TX", Code: "9036"},
	{Label: "Bellevue, WA", Code: "9037"},
	{Label: "West Lafayette, IN", Code: "9038"},
	{Label: "Portland, OR", Code: "9043"},
}

var ProgramOptions = []FilterOption{
	{Label: "5G", Code: "20"},
	{Label: "RDSS", Code: "30"},
	{Label: "Intern", Code: "40"},
	{Label: "AI", Code: "50"},
	{Label: "Hardware Talents Referral Program", Code: "60"},
}

func optionCode(options []FilterOption, label string) (string, bool) {
	for _, option := range options {
		if option.Label == label {
			return option.Code, true
		}
	}
	return "", false
}

// Client accesses MediaTek's public careers site.
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// SearchRequest contains the site's server-side search fields. Filter values
// are the opaque codes accepted by MediaTek; the debug CLI maps labels to
// codes using the captured option tables.
type SearchRequest struct {
	Keyword         string
	Categories      []string
	WorkExperiences []string
	Locations       []string
	Programs        []string
	Page            int
	Limit           int
}

type SearchResult struct {
	Status     string     `json:"status"`
	Message    string     `json:"message,omitempty"`
	Jobs       []Job      `json:"jobs"`
	Pagination Pagination `json:"pagination"`
}

type Pagination struct {
	CurrentPage int `json:"current_page"`
	TotalPages  int `json:"total_pages"`
	TotalItems  int `json:"total_items"`
}

type Job struct {
	ID                 string      `json:"id"`
	Title              string      `json:"title"`
	Summary            string      `json:"summary,omitempty"`
	Description        string      `json:"description,omitempty"`
	JobPostStatus      string      `json:"job_post_status,omitempty"`
	PublishedDate      string      `json:"published_date,omitempty"`
	Category           string      `json:"category,omitempty"`
	CategoryCode       string      `json:"category_code,omitempty"`
	WorkExperience     string      `json:"work_experience,omitempty"`
	WorkExperienceCode string      `json:"work_experience_code,omitempty"`
	Location           string      `json:"location,omitempty"`
	LocationCode       string      `json:"location_code,omitempty"`
	Program            string      `json:"program,omitempty"`
	ProgramCode        string      `json:"program_code,omitempty"`
	Education          []Education `json:"education,omitempty"`
}

type Education struct {
	Degree string `json:"degree"`
	Major  string `json:"major"`
}

type JobDetail struct {
	ID             string `json:"id"`
	URL            string `json:"url"`
	Title          string `json:"title"`
	Category       string `json:"category,omitempty"`
	Location       string `json:"location,omitempty"`
	Experience     string `json:"experience,omitempty"`
	Education      string `json:"education,omitempty"`
	Description    string `json:"description,omitempty"`
	Qualifications string `json:"qualifications,omitempty"`
}

// NewClient uses [http.DefaultClient] when httpClient is nil.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    strings.TrimRight(baseURL, "/"),
	}
}

// Search returns one server-side paginated page of MediaTek postings.
func (c *Client) Search(ctx context.Context, req SearchRequest) (*SearchResult, error) {
	if req.Page < 0 {
		return nil, fmt.Errorf("page must be >= 1, got %d", req.Page)
	}
	page := max(req.Page, 1)
	limit := cmp.Or(req.Limit, defaultLimit)
	if limit < 1 || limit > maxLimit {
		return nil, fmt.Errorf("limit must be between 1 and %d, got %d", maxLimit, limit)
	}
	nn := func(v []string) []string {
		if len(v) == 0 {
			return []string{}
		}
		return append([]string(nil), v...)
	}
	u, err := c.searchURL(searchInput{
		Locale: "en_US",
		Page:   page,
		Query:  queryInfo(req.Keyword),
		Filters: searchFilters{
			Categories:      nn(req.Categories),
			WorkExperiences: nn(req.WorkExperiences),
			Locations:       nn(req.Locations),
			Programs:        nn(req.Programs),
		},
		SortBy: "publishedDate",
		Order:  "DESC",
		Limit:  limit,
	})
	if err != nil {
		return nil, fmt.Errorf("build search URL: %w", err)
	}
	data, err := c.getBytes(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	var env struct {
		Result struct {
			Data struct {
				JSON SearchResult `json:"json"`
			} `json:"data"`
		} `json:"result"`
		Error *struct {
			Message string `json:"message"`
		} `json:"error,omitempty"`
	}
	if err := json.Unmarshal(data, &env); err != nil {
		return nil, fmt.Errorf("search jobs: decode JSON: %w", err)
	}
	if env.Error != nil {
		return nil, fmt.Errorf("search jobs: %s", env.Error.Message)
	}
	return &env.Result.Data.JSON, nil
}

// JobDetail returns the HTML detail page for a stable ID returned by Search.
func (c *Client) JobDetail(ctx context.Context, jobID string) (*JobDetail, error) {
	if !jobIDRE.MatchString(jobID) {
		return nil, fmt.Errorf("invalid job id %q: expected company prefix followed by digits", jobID)
	}
	u, err := url.JoinPath(c.baseURL, "en", "jobs", jobID)
	if err != nil {
		return nil, fmt.Errorf("build job detail URL: %w", err)
	}
	data, err := c.getBytes(ctx, u)
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	doc, err := goquery.NewDocumentFromReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("job detail %q: parse HTML: %w", jobID, err)
	}
	d := JobDetail{
		ID:    jobID,
		URL:   JobURL(c.baseURL, jobID),
		Title: strings.TrimSpace(doc.Find("main h1").First().Text()),
	}
	if d.Title == "" {
		return nil, fmt.Errorf("job detail %q: unrecognized detail page", jobID)
	}
	meta := map[string]*string{
		"Category":   &d.Category,
		"Location":   &d.Location,
		"Experience": &d.Experience,
		"Education":  &d.Education,
	}
	for _, s := range doc.Find("main span").EachIter() {
		if dst := meta[strings.TrimSpace(s.Text())]; dst != nil {
			*dst = strings.TrimSpace(s.Parent().Find("h2").First().Text())
		}
	}
	for _, h := range doc.Find("main h3").EachIter() {
		switch strings.TrimSpace(h.Text()) {
		case "Job Description":
			d.Description = strings.TrimSpace(h.Parent().Find("p").First().Text())
		case "Main Requirements and Qualifications":
			var lines []string
			for _, li := range h.Parent().Find("li").EachIter() {
				lines = append(lines, strings.TrimSpace(li.Text()))
			}
			d.Qualifications = strings.Join(lines, "\n")
		}
	}
	return &d, nil
}

// JobURL returns the public MediaTek posting URL for a job ID.
func JobURL(baseURL, jobID string) string {
	u, _ := url.JoinPath(strings.TrimRight(baseURL, "/"), "en", "jobs", jobID)
	return u
}

type searchInput struct {
	Locale  string        `json:"locales"`
	Page    int           `json:"page"`
	Query   queryInput    `json:"jobQueryInfo"`
	Filters searchFilters `json:"filters"`
	SortBy  string        `json:"sortBy"`
	Order   string        `json:"order"`
	Limit   int           `json:"limit"`
}

type queryInput struct {
	Keywords []string `json:"keywords"`
	Relation string   `json:"relation"`
}

type searchFilters struct {
	Categories      []string `json:"categorys"`
	WorkExperiences []string `json:"workExperiences"`
	Locations       []string `json:"locations"`
	Programs        []string `json:"programs"`
}

func (j *Job) UnmarshalJSON(data []byte) error {
	type lc struct {
		Label string
		Code  string
	}
	var w struct {
		ID, Title, Summary, Description, JobPostStatus, PublishedDate string
		Properties                                                    struct {
			Category, WorkExperience, Location, Program lc
			Education                                   []struct {
				Degree string `json:"educationDegree"`
				Major  string `json:"educationMajor"`
			} `json:"jobEducationInfos"`
		}
	}
	if err := json.Unmarshal(data, &w); err != nil {
		return err
	}
	p := w.Properties
	edu := make([]Education, len(p.Education))
	for i, e := range p.Education {
		edu[i] = Education{Degree: e.Degree, Major: e.Major}
	}
	*j = Job{
		ID:                 w.ID,
		Title:              w.Title,
		Summary:            w.Summary,
		Description:        w.Description,
		JobPostStatus:      w.JobPostStatus,
		PublishedDate:      w.PublishedDate,
		Category:           p.Category.Label,
		CategoryCode:       p.Category.Code,
		WorkExperience:     p.WorkExperience.Code,
		WorkExperienceCode: p.WorkExperience.Label,
		Location:           p.Location.Code,
		LocationCode:       p.Location.Label,
		Program:            p.Program.Label,
		ProgramCode:        p.Program.Code,
		Education:          edu,
	}
	return nil
}

func (c *Client) searchURL(input searchInput) (string, error) {
	b, err := json.Marshal(struct {
		JSON searchInput `json:"json"`
	}{input})
	if err != nil {
		return "", err
	}
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return "", err
	}
	u.Path = strings.TrimRight(u.Path, "/") + searchPath
	q := u.Query()
	q.Set("input", string(b))
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (c *Client) getBytes(ctx context.Context, rawURL string) ([]byte, error) {
	data, err := httpx.GetBytes(ctx, c.httpClient, rawURL, mtkHeaders)
	var se *httpx.StatusError
	if errors.As(err, &se) {
		return nil, fmt.Errorf("HTTP %d: %s", se.Code, se.Body)
	}
	return data, err
}

func queryInfo(keyword string) queryInput {
	if keyword = strings.TrimSpace(keyword); keyword == "" {
		return queryInput{Keywords: []string{}, Relation: "AND"}
	}
	lower := strings.ToLower(keyword)
	andAt := strings.Index(lower, " and ")
	orAt := strings.Index(lower, " or ")
	rel := "AND"
	if orAt >= 0 && (andAt < 0 || orAt < andAt) {
		rel = "OR"
	}
	var out, cur []string
	for _, part := range strings.Fields(keyword) {
		if strings.EqualFold(part, "and") || strings.EqualFold(part, "or") {
			if len(cur) > 0 {
				out = append(out, strings.Join(cur, " "))
				cur = nil
			}
			continue
		}
		cur = append(cur, part)
	}
	if len(cur) > 0 {
		out = append(out, strings.Join(cur, " "))
	}
	return queryInput{Keywords: out, Relation: rel}
}
