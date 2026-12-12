// Package google reads job listings and details from the public Google Careers site.
package google

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/PuerkitoBio/goquery"
	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

const jobsPath = "/jobs/results"

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// JobsRequest treats Page as one-based; zero leaves pagination to the site default.
type JobsRequest struct {
	Query          string
	Locations      []string
	HasRemote      bool
	TargetLevels   []string
	Skills         string
	Degrees        []string
	EmploymentType []string
	Companies      []string
	SortBy         string
	Page           int
}

type JobsResponse struct {
	Jobs []Job
}

type Job struct {
	ID                    string
	Title                 string
	Company               string
	Location              string
	Remote                bool
	ExperienceLevel       string
	MinimumQualifications []string
}

type JobDetailResponse struct {
	ID               string
	Title            string
	Company          string
	Location         string
	Remote           bool
	About            string
	Qualifications   string
	Responsibilities string
}

// NewClient uses [http.DefaultClient] when httpClient is nil.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{
		httpClient: cmp.Or(httpClient, http.DefaultClient),
		baseURL:    baseURL,
	}
}

// Jobs returns summaries whose [Job.ID] values are accepted by [Client.JobDetail].
func (c *Client) Jobs(ctx context.Context, req *JobsRequest) (*JobsResponse, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("build jobs raw url: parse url %q: %w", c.baseURL, err)
	}
	u = u.JoinPath(jobsPath)
	q := u.Query()
	for k, v := range map[string]string{
		"q":       req.Query,
		"skills":  req.Skills,
		"sort_by": req.SortBy,
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if req.HasRemote {
		q.Set("has_remote", "true")
	}
	if req.Page > 0 {
		q.Set("page", strconv.Itoa(req.Page))
	}
	for k, vs := range map[string][]string{
		"location":        req.Locations,
		"target_level":    req.TargetLevels,
		"degree":          req.Degrees,
		"employment_type": req.EmploymentType,
		"company":         req.Companies,
	} {
		for _, v := range vs {
			if v != "" {
				q.Add(k, v)
			}
		}
	}
	u.RawQuery = q.Encode()
	doc, err := c.getHTML(ctx, u.String(), c.baseURL+"/jobs")
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	jobs, err := parseJobsHTML(doc)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	return &JobsResponse{Jobs: jobs}, nil
}

// JobDetail expects a [Job.ID] returned by [Client.Jobs].
// It returns an error for an empty ID or an unrecognized detail page.
func (c *Client) JobDetail(ctx context.Context, jobID string) (*JobDetailResponse, error) {
	if jobID == "" {
		return nil, errors.New("empty job id")
	}
	u, err := url.JoinPath(c.baseURL, jobsPath, jobID)
	if err != nil {
		return nil, fmt.Errorf("build job detail url: %w", err)
	}
	doc, err := c.getHTML(ctx, u, c.baseURL+jobsPath)
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	detail, ok := parseJobDetailHTML(doc, jobID)
	if !ok {
		return nil, fmt.Errorf("job detail %q: not found in response", jobID)
	}
	return detail, nil
}

func (c *Client) getHTML(ctx context.Context, rawURL, referer string) (*goquery.Document, error) {
	h := map[string]string{
		"User-Agent":      httpx.BrowserUA,
		"Accept":          "text/html,application/xhtml+xml,application/xml;q=0.9,*/*;q=0.8",
		"Accept-Language": "en-US,en;q=0.9",
	}
	if referer != "" {
		h["Referer"] = referer
	}
	return httpx.GetHTML(ctx, c.httpClient, rawURL, h)
}
