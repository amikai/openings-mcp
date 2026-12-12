// Package workingnomads reads public job listings from Working Nomads's
// exposed_jobs API at https://www.workingnomads.com/api/exposed_jobs/.
// There is no official developer API or OpenAPI spec; this package's
// contract was reverse-engineered directly against the live endpoint
// (2026-07-19). The canonical host is workingnomads.com — workingnomads.co
// 301-redirects to it.
//
// # One endpoint, full dump, no server-side search
//
// The endpoint takes no path or query parameters that do anything: a
// plain GET returns the whole board (34 jobs at capture time) with full
// HTML descriptions inline, and probing plausible query params
// (?category=, ?tag=, and an unrecognized one) all returned a
// byte-identical body to the unfiltered request — confirmed live,
// 2026-07-19 (see jobs_noop_query_req.hurl). There is also no
// /api/categories, /api/tags, or similar discovery endpoint (each 404s),
// so [FilterOptions.Category] has no fixed enum to validate against; it
// matches whatever free-text category_name value a job happens to carry.
// No User-Agent spoofing or auth is needed to fetch it, unlike some other
// hand-scraped providers in this repo.
//
// # Job identity and detail
//
// Each entry's "url" field is not a Working Nomads-hosted detail page —
// it is an outbound apply-tracking redirect (HTTP 302) straight to the
// employer's own posting or ATS, e.g.
// https://www.workingnomads.com/job/go/1734670/ redirected to a Lemon.io
// listing at capture time. Appending that same numeric id back onto the
// exposed_jobs path 404s (see detail_not_found_req.hurl) — there is no
// per-job endpoint. [Client.Detail] instead resolves an id against a
// fresh [Client.Jobs] fetch, the same "no detail endpoint, resolve from
// the dump" shape used by the Remotive and We Work Remotely providers.
//
// [Job.ID] is that numeric segment (e.g. "1734670"), not the array index
// the entry happens to occupy in a given response — a numeric index would
// silently reassign identity to a different job the moment the dump's
// ordering shifts between fetches.
//
// # Fields
//
// "location" is a single free-text field with no fixed shape — observed
// values include a single word ("Global"), a comma-joined region list
// ("Europe, North America, Latin America, APAC"), a "<country> - Remote"
// pair, and a US-state pair ("Texas, Oklahoma") — so
// [FilterOptions.Location] is a plain substring match, not a structured
// city/state/country split. "tags" is a comma-joined free-text list,
// parsed into [Job.Tags] but also folded into [FilterOptions.Keyword]
// matching, same as skills in the We Work Remotely provider.
package workingnomads

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

// Job is one posting, flattened from an exposed_jobs entry.
type Job struct {
	ID          string // numeric id parsed out of URL, e.g. "1734670"; pass to [Client.Detail]
	Title       string
	Company     string
	Category    string // free text, e.g. "Development", "Design"; no fixed enum, see the package doc
	Tags        []string
	Location    string // free text, e.g. "Global", "Sweden - Remote", "Europe, North America, Latin America, APAC"
	Description string // full posting body, HTML
	PostedAt    time.Time
	URL         string // outbound apply link (redirects to the employer's site); NOT a WorkingNomads-hosted detail page
}

// Client fetches Working Nomads' public exposed_jobs feed.
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a Client. When httpClient is nil, http.DefaultClient is
// used. The feed needs no auth, cookies, or User-Agent spoofing.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{httpClient: cmp.Or(httpClient, http.DefaultClient), baseURL: strings.TrimSuffix(baseURL, "/")}
}

// Jobs fetches the full, unfiltered dump.
func (c *Client) Jobs(ctx context.Context) ([]Job, error) {
	entries, err := httpx.GetJSON[[]exposedJob](ctx, c.httpClient, c.baseURL+"/api/exposed_jobs/", map[string]string{"Accept": "application/json"})
	if err != nil {
		return nil, err
	}
	jobs := make([]Job, len(entries))
	for i, e := range entries {
		jobs[i] = e.toJob()
	}
	return jobs, nil
}

// Search fetches the full dump and filters it with [FilterJobs]. Working
// Nomads has no server-side search — see the package doc — so this is the only way
// to narrow results.
func (c *Client) Search(ctx context.Context, opts FilterOptions) ([]Job, error) {
	jobs, err := c.Jobs(ctx)
	if err != nil {
		return nil, err
	}
	return FilterJobs(jobs, opts), nil
}

// Detail resolves one job by [Job.ID] from a fresh [Client.Jobs] fetch.
// There is no per-job endpoint — see the package doc for why. An ID that
// has expired or rotated out of the dump is an error.
func (c *Client) Detail(ctx context.Context, id string) (*Job, error) {
	jobs, err := c.Jobs(ctx)
	if err != nil {
		return nil, err
	}
	for i := range jobs {
		if jobs[i].ID == id {
			return &jobs[i], nil
		}
	}
	return nil, fmt.Errorf("job %q not found in the current dump; it may have expired or rotated out", id)
}

// exposedJob mirrors one entry of the exposed_jobs API response.
type exposedJob struct {
	URL          string `json:"url"`
	Title        string `json:"title"`
	Description  string `json:"description"`
	CompanyName  string `json:"company_name"`
	CategoryName string `json:"category_name"`
	Tags         string `json:"tags"`
	Location     string `json:"location"`
	PubDate      string `json:"pub_date"`
}

// jobIDPattern extracts the numeric id from a job URL, e.g.
// "https://www.workingnomads.com/job/go/1734670/" -> "1734670".
var jobIDPattern = regexp.MustCompile(`/job/go/(\d+)/`)

func (e exposedJob) toJob() Job {
	// A URL that doesn't match the expected /job/go/<id>/ shape falls back to
	// the raw URL, so a future format change degrades to a (still-unique,
	// still-stable) opaque ID rather than colliding entries.
	id := e.URL
	if m := jobIDPattern.FindStringSubmatch(e.URL); m != nil {
		id = m[1]
	}
	var tags []string
	for p := range strings.SplitSeq(e.Tags, ",") {
		if t := strings.TrimSpace(p); t != "" {
			tags = append(tags, t)
		}
	}
	// The feed's pub_date is a fixed ISO 8601 timestamp with a numeric UTC
	// offset, e.g. "2026-07-17T07:17:36-04:00". An unparseable or empty value
	// yields the zero time rather than an error.
	posted, _ := time.Parse(time.RFC3339, e.PubDate)
	return Job{
		ID:          id,
		Title:       e.Title,
		Company:     e.CompanyName,
		Category:    e.CategoryName,
		Tags:        tags,
		Location:    e.Location,
		Description: e.Description,
		PostedAt:    posted,
		URL:         e.URL,
	}
}
