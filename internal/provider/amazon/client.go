// Package amazon accesses Amazon's public careers search API.
//
// Amazon Jobs exposes one undocumented JSON endpoint, /en/search.json. Search
// hits already include full descriptions and qualifications. JobDetail
// performs an exact lookup through that endpoint because the site has no
// separate JSON detail operation.
package amazon

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
)

var ErrJobNotFound = errors.New("amazon: job not found")

// SearchRequest contains the supported Amazon Jobs search filters. Slice
// values are OR'd within one filter and AND'd across different filters.
type SearchRequest struct {
	Query              string
	Countries          []string
	Cities             []string
	JobCategories      []string
	BusinessCategories []string
	ScheduleTypes      []string
	Sort               SearchJobsSort
	Offset             int
	Limit              int
}

type SearchResult struct {
	Total int
	Jobs  []Job
}

// Search applies defaults and rejects values that the upstream otherwise
// ignores or reports through an HTTP-200 soft-error payload.
func (c *Client) Search(ctx context.Context, req SearchRequest) (*SearchResult, error) {
	if req.Offset < 0 {
		return nil, fmt.Errorf("offset must be at least 0, got %d", req.Offset)
	}
	limit := cmp.Or(req.Limit, 10)
	if limit < 1 || limit > 100 {
		return nil, fmt.Errorf("limit must be between 1 and 100, got %d", limit)
	}
	sort := cmp.Or(req.Sort, SearchJobsSortRelevant)
	if err := sort.Validate(); err != nil {
		return nil, fmt.Errorf("invalid sort %q: %w", sort, err)
	}
	params := SearchJobsParams{
		NormalizedCountryCode: slices.Clone(req.Countries),
		NormalizedCityName:    slices.Clone(req.Cities),
		Category:              slices.Clone(req.JobCategories),
		BusinessCategory:      slices.Clone(req.BusinessCategories),
		ScheduleTypeID:        slices.Clone(req.ScheduleTypes),
		Sort:                  NewOptSearchJobsSort(sort),
		Offset:                NewOptInt(req.Offset),
		ResultLimit:           NewOptInt(limit),
	}
	if req.Query != "" {
		params.BaseQuery = NewOptString(req.Query)
	}
	rsp, err := c.SearchJobs(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("search jobs: %w", err)
	}
	if upErr, ok := rsp.Error.Get(); ok && upErr != "" {
		return nil, fmt.Errorf("search jobs: upstream rejected request: %s", strings.ToLower(upErr))
	}
	jobs, ok := rsp.Jobs.Get()
	if !ok {
		return nil, errors.New("search jobs: response omitted jobs")
	}
	if jobs == nil {
		jobs = []Job{}
	}
	return &SearchResult{Total: rsp.Hits, Jobs: jobs}, nil
}

// JobDetail returns the exact live posting whose public numeric ID matches
// jobID. Amazon exposes no separate JSON detail operation, so this uses the
// search endpoint and verifies the returned ID before accepting the result.
func (c *Client) JobDetail(ctx context.Context, jobID string) (*Job, error) {
	if jobID == "" || strings.ContainsFunc(jobID, func(r rune) bool { return r < '0' || r > '9' }) {
		return nil, fmt.Errorf("invalid job id %q: expected digits only", jobID)
	}
	res, err := c.Search(ctx, SearchRequest{Query: jobID})
	if err != nil {
		return nil, fmt.Errorf("job detail %q: %w", jobID, err)
	}
	for i := range res.Jobs {
		if res.Jobs[i].IDIcims == jobID {
			return &res.Jobs[i], nil
		}
	}
	return nil, fmt.Errorf("%w: %q", ErrJobNotFound, jobID)
}

func JobURL(jobPath string) string {
	if !strings.HasPrefix(jobPath, "/") {
		return ""
	}
	return "https://www.amazon.jobs" + jobPath
}
