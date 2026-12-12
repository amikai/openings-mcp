// Package weworkremotely reads public job listings from We Work Remotely's
// RSS feeds at https://weworkremotely.com. WWR does publish a JSON API
// (weworkremotely.com/api), but it is write-only for employers — Create/
// Update/Show a job you posted, gated behind a partner token issued by WWR
// staff on request — with no listing or search route at all, so it cannot
// serve this package's read use case. The RSS feeds are the public,
// unauthenticated read surface; this package's contract was
// reverse-engineered from them directly (2026-07-19).
//
// # Feeds: one per category, no query-string search
//
// There is no single "all jobs" or "search" endpoint with real filtering.
// Instead each of the 10 fixed categories in [Categories] has its own feed
// at /categories/<slug>.rss, and that feed is a full, unfiltered dump of
// every live posting in that category — same shape as Remotive's single
// dump, just partitioned by category instead of merged into one endpoint.
// [Client.AllJobs] fetches and merges all 10; [Client.Search] fetches only
// the matching feed when a recognized category is given, which is a real
// request-count saving unlike a no-op query param.
//
// A combined https://weworkremotely.com/remote-jobs.rss exists but is
// NOT used: it caps at ~10 items per category (confirmed by counting
// items against the per-category feeds), so it is a "recently posted"
// digest, not a superset. Query parameters on any feed URL, including
// ?page=N, are ignored — confirmed by diffing two fetches that differed
// only in the ?page value; the response body was byte-identical.
//
// # Job identity and detail
//
// Each item's <link>/<guid> is the canonical posting URL,
// e.g. https://weworkremotely.com/remote-jobs/<slug>; [Job.ID] is that
// trailing slug. The individual posting page itself exists and embeds a
// schema.org JobPosting JSON-LD block, but it is deliberately NOT fetched
// for [Client.Detail]:
//
//   - It sits behind Cloudflare bot management: a bare HTTP client with a
//     minimal User-Agent gets a 403 challenge page on some request shapes
//     (observed on HEAD requests to feed URLs too), and reliably passing
//     it needs a full browser-like header set that is fragile to keep
//     working over time.
//   - Its JobPosting JSON-LD is not valid JSON — the description field
//     contains raw, unescaped control characters — so a standards-conforming
//     decoder (encoding/json included) rejects it outright.
//
// The RSS item already carries the complete HTML job description, so
// [Client.Detail] instead resolves the ID against a fresh [Client.AllJobs]
// fetch, the same "no detail endpoint, resolve from the dump" shape used
// by the Remotive provider.
//
// A single feed can list the same job twice under identical <link>/<guid>
// values (observed live in the Full-Stack Programming feed); [Client.Jobs]
// returns a feed as-is, duplicates included, but every other exported path
// ([Client.AllJobs], [Client.Search], [Client.Detail]) deduplicates by
// [Job.ID].
//
// # Fields
//
// <region>, <country>, and <state> are independent, mostly-empty location
// hints (e.g. region "Anywhere in the World" with country/state blank, or
// region "Massachusetts" with country/state blank, or country "🇺🇸 United
// States of America" with state "Georgia") — there is no single reliable
// location field, so [FilterOptions.Region] matches across all three.
// <skills> is a free-text, comma-joined tag list, often empty. <type> was
// observed as only "Full-Time" or "Contract" across a live sample, but is
// treated as an open string, not a closed enum.
//
// # Verified but deliberately unsupported
//
//   - Keyword search via the site's own /remote-jobs/search HTML page:
//     works interactively, but returns rendered HTML, not RSS, and would
//     need its own scraper. [FilterOptions.Keyword] covers this client-side
//     over the dump instead.
package weworkremotely

import (
	"cmp"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/httpx"
)

// Category pairs a category's display name (as it appears in every item's
// <category> element) with the URL slug of its dedicated RSS feed.
type Category struct {
	Name string
	Slug string
}

// Categories are the fixed set of feeds We Work Remotely publishes under
// /categories/<slug>.rss. There is no endpoint that enumerates them; this
// list was read off the site's own category navigation (2026-07-19).
var Categories = []Category{
	{Name: "Back-End Programming", Slug: "remote-back-end-programming-jobs"},
	{Name: "Customer Support", Slug: "remote-customer-support-jobs"},
	{Name: "Design", Slug: "remote-design-jobs"},
	{Name: "DevOps and Sysadmin", Slug: "remote-devops-sysadmin-jobs"},
	{Name: "Front-End Programming", Slug: "remote-front-end-programming-jobs"},
	{Name: "Full-Stack Programming", Slug: "remote-full-stack-programming-jobs"},
	{Name: "Management and Finance", Slug: "remote-management-and-finance-jobs"},
	{Name: "Product", Slug: "remote-product-jobs"},
	{Name: "Sales and Marketing", Slug: "remote-sales-and-marketing-jobs"},
	// Note the missing "remote-" prefix — the only category slug that
	// doesn't follow the remote-<name>-jobs pattern.
	{Name: "All Other Remote", Slug: "all-other-remote-jobs"},
}

// Job is one posting, flattened from an RSS <item>.
type Job struct {
	ID          string // URL slug, e.g. "lawnstarter-data-governance-platform-manager"; pass to [Client.Detail]
	Company     string
	Title       string
	Category    string // display name, matches a [Categories] entry's Name
	Region      string // e.g. "Anywhere in the World", or a US state/country name; often the only location hint
	Country     string // sometimes an emoji-flag-prefixed country name; often empty
	State       string // sometimes a US state or foreign province/region; often empty
	Skills      string // free-text, comma-joined tags; often empty
	Type        string // observed values: "Full-Time", "Contract"
	Description string // full posting body, HTML
	PostedAt    time.Time
	ExpiresAt   time.Time
	URL         string
	LogoURL     string
}

// Client fetches We Work Remotely's public RSS feeds.
type Client struct {
	httpClient *http.Client
	baseURL    string
}

// NewClient builds a Client. When httpClient is nil, http.DefaultClient is
// used. The feeds need no cookies, auth, or session warm-up — just a
// non-empty User-Agent (an empty one is enough to get a Cloudflare
// challenge on some request shapes).
func NewClient(baseURL string, httpClient *http.Client) *Client {
	return &Client{httpClient: cmp.Or(httpClient, http.DefaultClient), baseURL: strings.TrimSuffix(baseURL, "/")}
}

// Jobs fetches one category's full, unfiltered feed.
func (c *Client) Jobs(ctx context.Context, category Category) ([]Job, error) {
	data, err := httpx.GetBytes(ctx, c.httpClient, c.baseURL+"/categories/"+category.Slug+".rss", map[string]string{
		"User-Agent": "Mozilla/5.0",
		"Accept":     "application/rss+xml, application/xml;q=0.9, */*;q=0.8",
	})
	if err != nil {
		return nil, fmt.Errorf("fetch %s feed: %w", category.Name, err)
	}
	// rssFeed mirrors the subset of the RSS 2.0 + media namespace structure
	// WWR's feeds actually populate.
	var feed struct {
		XMLName xml.Name `xml:"rss"`
		Channel struct {
			Items []rssItem `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(data, &feed); err != nil {
		return nil, fmt.Errorf("fetch %s feed: parse rss: %w", category.Name, err)
	}
	jobs := make([]Job, len(feed.Channel.Items))
	for i, it := range feed.Channel.Items {
		jobs[i] = it.toJob()
	}
	return jobs, nil
}

// AllJobs fetches every category feed and merges them, deduplicating by
// [Job.ID]. Categories are independent feeds fetched one at a time (10 HTTP
// requests, not 1); one category's fetch failing does not abort the rest —
// AllJobs returns the jobs it did get plus every failure joined into the
// returned error, so a transient hiccup on one feed (e.g. the Cloudflare
// challenge noted in the package doc) degrades results instead of failing
// outright. A nil error means every category succeeded; check len(jobs)
// rather than err == nil to tell partial success from total failure.
func (c *Client) AllJobs(ctx context.Context) ([]Job, error) {
	var all []Job
	var errs []error
	for _, cat := range Categories {
		jobs, err := c.Jobs(ctx, cat)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		all = append(all, jobs...)
	}
	return dedupeByID(all), errors.Join(errs...)
}

// Search fetches the relevant feed(s) for opts and filters them with
// [FilterJobs]. A recognized opts.Category fetches only that one feed
// instead of the full 10-feed dump; either path deduplicates by [Job.ID]
// first (see [Client.Jobs] — a raw feed can list the same job twice), so
// Search never returns a duplicate regardless of which path ran. When
// opts.Category isn't recognized and some (not all) category feeds fail,
// Search still returns the filtered results from whichever feeds
// succeeded, alongside the joined error — check len(result) to
// distinguish a partial result from having nothing to filter.
func (c *Client) Search(ctx context.Context, opts FilterOptions) ([]Job, error) {
	for _, cat := range Categories {
		if strings.EqualFold(cat.Name, opts.Category) {
			jobs, err := c.Jobs(ctx, cat)
			if err != nil {
				return nil, err
			}
			opts.Category = "" // the fetch already narrowed it; avoid re-filtering
			return FilterJobs(dedupeByID(jobs), opts), nil
		}
	}
	jobs, err := c.AllJobs(ctx)
	if len(jobs) == 0 && err != nil {
		return nil, err
	}
	return FilterJobs(jobs, opts), err
}

// Detail resolves one job by [Job.ID] from a fresh [Client.AllJobs] fetch.
// There is no per-job endpoint in use here — see the package doc for why.
// A job found in a feed that did succeed is returned even if other feeds
// failed; an ID missing from every feed that did succeed is an error,
// which mentions any concurrent feed failures since they may be why it
// wasn't found.
func (c *Client) Detail(ctx context.Context, id string) (*Job, error) {
	jobs, err := c.AllJobs(ctx)
	for i := range jobs {
		if jobs[i].ID == id {
			return &jobs[i], nil
		}
	}
	if err != nil {
		return nil, fmt.Errorf("job %q not found, and some category feeds could not be fetched (it may be in one of them): %w", id, err)
	}
	return nil, fmt.Errorf("job %q not found in the current feeds; it may have expired or rotated out", id)
}

// dedupeByID drops later jobs sharing an earlier one's ID, preserving
// order. A single feed can list the same job twice under an identical
// link/guid (see the package doc), so every caller-facing path applies
// this rather than trusting a feed to be duplicate-free.
func dedupeByID(jobs []Job) []Job {
	seen := make(map[string]bool, len(jobs))
	out := make([]Job, 0, len(jobs))
	for _, j := range jobs {
		if !seen[j.ID] {
			seen[j.ID] = true
			out = append(out, j)
		}
	}
	return out
}

type rssItem struct {
	Title       string `xml:"title"`
	Region      string `xml:"region"`
	Country     string `xml:"country"`
	State       string `xml:"state"`
	Skills      string `xml:"skills"`
	Category    string `xml:"category"`
	Type        string `xml:"type"`
	Description string `xml:"description"`
	PubDate     string `xml:"pubDate"`
	ExpiresAt   string `xml:"expires_at"`
	GUID        string `xml:"guid"`
	Link        string `xml:"link"`
	Media       struct {
		URL string `xml:"url,attr"`
	} `xml:"http://search.yahoo.com/mrss content"`
}

func (it *rssItem) toJob() Job {
	// Divide the raw "Company: Position" title on the first ": ". Some
	// positions themselves contain a colon (e.g. "Education Sub Saharan
	// Africa: Consultancy: Design and Implementation of ACSL Impact Studies"),
	// so only the first separator counts.
	company, title := "", it.Title
	if before, after, ok := strings.Cut(it.Title, ": "); ok {
		company, title = before, after
	}
	// The trailing URL path segment of link (falling back to guid, which is
	// normally identical) is the opaque, stable job identifier.
	rawID := cmp.Or(it.Link, it.GUID)
	id := rawID
	if u, err := url.Parse(rawID); err == nil && u.Path != "" {
		id = path.Base(u.Path)
	}
	// The feeds use a fixed "Mon, 02 Jan 2006 15:04:05 -0700" timestamp format.
	// An unparseable or empty value yields the zero time rather than an error —
	// expires_at in particular is not guaranteed to be present on every item type.
	posted, _ := time.Parse(time.RFC1123Z, it.PubDate)
	expires, _ := time.Parse(time.RFC1123Z, it.ExpiresAt)
	return Job{
		ID:          id,
		Company:     company,
		Title:       title,
		Category:    it.Category,
		Region:      it.Region,
		Country:     it.Country,
		State:       it.State,
		Skills:      it.Skills,
		Type:        it.Type,
		Description: it.Description,
		PostedAt:    posted,
		ExpiresAt:   expires,
		URL:         it.Link,
		LogoURL:     it.Media.URL,
	}
}
