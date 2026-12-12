// Package linkedin reads public LinkedIn job listings and posting details.
package linkedin

import (
	"bytes"
	"cmp"
	"context"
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
)

// Workplace type (f_WT). Only WorkplaceRemote was exercised against the live
// site; see openapi.yaml.
const (
	WorkplaceOnSite = "1"
	WorkplaceRemote = "2"
	WorkplaceHybrid = "3"
)

// Job type (f_JT), single-letter codes.
const (
	JobTypeFullTime   = "F"
	JobTypePartTime   = "P"
	JobTypeContract   = "C"
	JobTypeTemporary  = "T"
	JobTypeInternship = "I"
)

// DefaultStart is the start offset a real, signed-out browser uses for its
// first call to this endpoint: the initial /jobs/search page already
// renders the first 25 results server-side, so guest scroll traffic never
// requests start=0 through this endpoint (confirmed live; see
// openapi.yaml's Pagination notes). Pass 0 explicitly to fetch the results a
// browser session would already have loaded before ever reaching this call.
const DefaultStart = 25

// WorkplaceTypeIDs maps a human label to its f_WT value.
var WorkplaceTypeIDs = map[string]string{
	"On-site": WorkplaceOnSite,
	"Remote":  WorkplaceRemote,
	"Hybrid":  WorkplaceHybrid,
}

// JobTypeIDs maps a human label to its f_JT value.
var JobTypeIDs = map[string]string{
	"Full-time":  JobTypeFullTime,
	"Part-time":  JobTypePartTime,
	"Contract":   JobTypeContract,
	"Temporary":  JobTypeTemporary,
	"Internship": JobTypeInternship,
}

var (
	remoteKeywords  = []string{"remote", "work from home", "wfh"}
	applyURLPattern = regexp.MustCompile(`\?url=([^"]+)`)
)

type Client struct {
	httpClient *http.Client
	baseURL    string
}

// JobsRequest expects WorkplaceType and JobType values declared by this package.
type JobsRequest struct {
	Keywords            string
	Location            string
	WorkplaceType       string // f_WT: one of Workplace* above
	JobType             string // f_JT: one of JobType* above
	EasyApply           bool   // f_AL
	CompanyIDs          []string
	PostedWithinSeconds int // f_TPR=r{n}
	Start               int
}

type Job struct {
	ID         string
	Title      string
	Company    string
	CompanyURL string
	Location   string
	PostedDate string // ISO 8601, e.g. "2026-06-03"
	Remote     bool
}

type JobsResponse struct {
	Jobs []Job
}

type JobDetailResponse struct {
	ID             string
	Title          string
	Company        string
	Location       string
	Posted         string // relative text, e.g. "1 month ago"
	SeniorityLevel string
	EmploymentType string
	JobFunction    string
	Industries     string
	Description    string
	CompanyLogo    string
	ApplyURL       string
	Remote         bool
}

// NewClient builds a Client. When httpClient is nil, the default carries a
// cookie jar: a cold request to /jobs/view commonly gets HTTP 999
// (bot-suspected authwall redirect), but succeeds once it carries the cookies
// a prior request to the same host received — the same way a browser would
// behave across a search-then-click flow. See openapi.yaml Key Behaviors.
func NewClient(baseURL string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = httpx.NewCookieClient()
	}
	return &Client{httpClient: httpClient, baseURL: baseURL}
}

// Jobs returns summaries whose [Job.ID] values are accepted by [Client.JobDetail].
func (c *Client) Jobs(ctx context.Context, r *JobsRequest) (*JobsResponse, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, fmt.Errorf("search jobs: build jobs url: parse url %q: %w", c.baseURL, err)
	}
	u = u.JoinPath("/jobs-guest/jobs/api/seeMoreJobPostings/search")
	q := u.Query()
	for k, v := range map[string]string{
		"keywords": r.Keywords,
		"location": r.Location,
		"f_WT":     r.WorkplaceType,
		"f_JT":     r.JobType,
		"f_C":      strings.Join(r.CompanyIDs, ","),
		// pageNum is always 0 in practice; pagination is driven by start alone.
		"pageNum": "0",
		"start":   strconv.Itoa(r.Start),
	} {
		if v != "" {
			q.Set(k, v)
		}
	}
	if r.EasyApply {
		q.Set("f_AL", "true")
	}
	if r.PostedWithinSeconds > 0 {
		q.Set("f_TPR", "r"+strconv.Itoa(r.PostedWithinSeconds))
	}
	u.RawQuery = q.Encode()
	doc, err := c.getHTML(ctx, u.String(), c.baseURL+"/jobs/search")
	if err == nil {
		var jobs []Job
		if jobs, err = parseJobsHTML(doc); err == nil {
			return &JobsResponse{Jobs: jobs}, nil
		}
	}
	return nil, fmt.Errorf("search jobs: %w", err)
}

// JobDetail expects a [Job.ID] returned by [Client.Jobs] and warms a cold
// session before fetching the posting.
// It returns an error for an empty ID, a blocked request, or an unrecognized page.
func (c *Client) JobDetail(ctx context.Context, jobID string) (*JobDetailResponse, error) {
	if jobID == "" {
		return nil, errors.New("empty job id")
	}
	// Warm the session: prime the cookie jar before a cold jobs/view request,
	// which LinkedIn otherwise 999-authwalls (see NewClient). Best-effort no-op
	// when the client carries no jar (a caller-supplied client) or the jar
	// already holds cookies for the host — e.g. from a prior Jobs call. The
	// Set-Cookie values land in the jar during the request regardless of
	// whether the response parses, so any error here is ignored: the real
	// jobs/view request follows and surfaces its own error if still blocked.
	if jar := c.httpClient.Jar; jar != nil {
		if u, err := url.Parse(c.baseURL); err == nil && len(jar.Cookies(u)) == 0 {
			_, _ = c.getHTML(ctx, c.baseURL+"/jobs/search", "")
		}
	}
	u, err := url.JoinPath(c.baseURL, "/jobs/view", jobID)
	if err != nil {
		return nil, fmt.Errorf("build job detail url: %w", err)
	}
	doc, err := c.getHTML(ctx, u, c.baseURL+"/jobs/search")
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
	hdrs := map[string]string{
		"Accept":                    "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8,application/signed-exchange;v=b3;q=0.7",
		"Accept-Language":           "en-US,en;q=0.9",
		"Cache-Control":             "max-age=0",
		"Upgrade-Insecure-Requests": "1",
		"User-Agent":                httpx.BrowserUA,
	}
	if referer != "" {
		hdrs["Referer"] = referer
	}
	final := rawURL
	hc := *cmp.Or(c.httpClient, http.DefaultClient)
	prev := hc.CheckRedirect
	hc.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		final = req.URL.String()
		if prev != nil {
			return prev(req, via)
		}
		return nil
	}
	body, code, err := httpx.Do(ctx, &hc, http.MethodGet, rawURL, nil, hdrs)
	if err != nil {
		return nil, err
	}
	switch code {
	case 999:
		return nil, errors.New("HTTP 999: bot-suspected, LinkedIn redirected to its authwall; one retry may pass now that the session carries cookies — if 999 recurs, stop and back off")
	case http.StatusTooManyRequests:
		return nil, errors.New("HTTP 429: rate limited, and LinkedIn provides no Retry-After; immediate retries keep failing — stop LinkedIn requests for now and back off on your own schedule")
	case http.StatusOK:
		// continue
	default:
		return nil, fmt.Errorf("HTTP %d", code)
	}
	if strings.Contains(final, "linkedin.com/signup") || strings.Contains(final, "/authwall") {
		return nil, fmt.Errorf("redirected to %q: no usable session", final)
	}
	return goquery.NewDocumentFromReader(bytes.NewReader(body))
}

// looksRemote is a heuristic, not a field LinkedIn provides: it's a plain
// substring scan over whatever text we hand it. No match defaults to false.
// A posting silent on remote work is assumed on-site, not unknown.
func looksRemote(parts ...string) bool {
	joined := strings.ToLower(strings.Join(parts, " "))
	return slices.ContainsFunc(remoteKeywords, func(kw string) bool { return strings.Contains(joined, kw) })
}

func afterLast(s, sep string) string {
	if i := strings.LastIndex(s, sep); i >= 0 {
		return s[i+len(sep):]
	}
	return ""
}

// parseJobsHTML parses job cards out of the seeMoreJobPostings/search HTML
// fragment. A zero-result search returns an essentially empty fragment
// (observed live: "<!DOCTYPE html>\n\n<!---->"), so a page that has content
// but no cards is a challenge page or selector drift and must error instead
// of reading as an empty search.
func parseJobsHTML(doc *goquery.Document) ([]Job, error) {
	var jobs []Job
	for _, card := range doc.Find("div.base-search-card").EachIter() {
		// The card div carries the canonical job ID in its urn
		// ("urn:li:jobPosting:4422697744" -> "4422697744"); the link href's
		// last hyphen-separated segment is a slugged fallback for cards that
		// ever omit the attribute.
		id := afterLast(card.AttrOr("data-entity-urn", ""), ":")
		var title, company, companyURL string
		// The sr-only span nested in the link is the canonical title; the
		// h3.base-search-card__title duplicates it but the link is checked
		// first and wins.
		if a := card.Find("a.base-card__full-link").First(); a.Length() > 0 {
			if id == "" {
				path, _, _ := strings.Cut(a.AttrOr("href", ""), "?")
				id = afterLast(path, "-")
			}
			title = strings.TrimSpace(a.Text())
		}
		title = cmp.Or(title, strings.TrimSpace(card.Find("h3.base-search-card__title").First().Text()))
		if a := card.Find("h4.base-search-card__subtitle a").First(); a.Length() > 0 {
			company = strings.TrimSpace(a.Text())
			companyURL, _, _ = strings.Cut(a.AttrOr("href", ""), "?")
		}
		location := strings.TrimSpace(card.Find("span.job-search-card__location").First().Text())
		if id != "" && title != "" {
			jobs = append(jobs, Job{
				ID:         id,
				Title:      title,
				Company:    company,
				CompanyURL: companyURL,
				Location:   location,
				PostedDate: card.Find("time.job-search-card__listdate, time.job-search-card__listdate--new").First().AttrOr("datetime", ""),
				Remote:     looksRemote(title, location),
			})
		}
	}
	if len(jobs) == 0 && strings.TrimSpace(doc.Text()) != "" {
		return nil, errors.New("unrecognized search response: page has content but no job cards")
	}
	return jobs, nil
}

// parseJobDetailHTML parses a single jobs/view/{id} detail page.
func parseJobDetailHTML(doc *goquery.Document, id string) (*JobDetailResponse, bool) {
	d := JobDetailResponse{
		ID:          id,
		Title:       strings.TrimSpace(doc.Find("h1.topcard__title").First().Text()),
		Posted:      strings.TrimSpace(doc.Find("span.posted-time-ago__text").First().Text()),
		CompanyLogo: doc.Find("img.artdeco-entity-image").First().AttrOr("data-delayed-url", ""),
	}
	// span.topcard__flavor also holds the location, distinguished by the
	// extra topcard__flavor--bullet class; first match of each wins.
	for _, s := range doc.Find("span.topcard__flavor").EachIter() {
		if s.HasClass("topcard__flavor--bullet") {
			d.Location = cmp.Or(d.Location, strings.TrimSpace(s.Text()))
		} else {
			d.Company = cmp.Or(d.Company, strings.TrimSpace(s.Text()))
		}
	}
	if markup := doc.Find("div.show-more-less-html__markup").First(); markup.Length() > 0 {
		var sb strings.Builder
		for c := markup.Nodes[0].FirstChild; c != nil; c = c.NextSibling {
			appendNodeText(&sb, c)
		}
		d.Description = strings.TrimSpace(sb.String())
	}
	// The external ATS apply URL sits in
	// <code id="applyUrl"><!--"...?...&url=ENCODED"--></code>, present only for
	// postings that redirect off-platform to apply (absent for LinkedIn's own
	// Easy Apply).
	if code := doc.Find("code#applyUrl").First(); code.Length() > 0 {
		for c := code.Nodes[0].FirstChild; c != nil; c = c.NextSibling {
			if c.Type == html.CommentNode {
				if m := applyURLPattern.FindStringSubmatch(c.Data); m != nil {
					if decoded, err := url.QueryUnescape(m[1]); err == nil {
						d.ApplyURL = decoded
					} else {
						d.ApplyURL = m[1]
					}
					break
				}
			}
		}
	}
	// The criteria list holds label/value pairs (Seniority level, Employment
	// type, Job function, Industries, and occasionally Workplace type — not
	// every label appears on every posting).
	criteria := map[string]string{}
	for _, li := range doc.Find("ul.description__job-criteria-list").First().ChildrenFiltered("li").EachIter() {
		if label := strings.TrimSpace(li.Find("h3").First().Text()); label != "" {
			// Prefer the value span LinkedIn documents (and openapi.yaml pins);
			// fall back to the first bare span so a markup tweak doesn't
			// silently blank the field.
			criteria[label] = cmp.Or(
				strings.TrimSpace(li.Find("span.description__job-criteria-text").First().Text()),
				strings.TrimSpace(li.Find("span").First().Text()),
			)
		}
	}
	d.SeniorityLevel = criteria["Seniority level"]
	d.EmploymentType = criteria["Employment type"]
	d.JobFunction = criteria["Job function"]
	d.Industries = criteria["Industries"]
	// Scan only title+location, not the description: a full-text scan flips
	// Remote on any incidental mention (e.g. "not a remote position") and would
	// disagree with the search card, which sees title+location alone.
	d.Remote = looksRemote(d.Title, d.Location)
	return &d, d.Title != ""
}

// appendNodeText flattens a node's text, inserting newlines around
// block-level elements so a rich-text description reads as plain text.
func appendNodeText(sb *strings.Builder, n *html.Node) {
	if n.Type == html.TextNode {
		sb.WriteString(n.Data)
		return
	}
	if n.Type == html.ElementNode {
		switch n.Data {
		case "h1", "h2", "h3", "h4", "h5", "p", "li":
			sb.WriteByte('\n')
		case "br":
			sb.WriteByte('\n')
			return
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		appendNodeText(sb, c)
	}
	if n.Type == html.ElementNode && (n.Data == "p" || (len(n.Data) == 2 && n.Data[0] == 'h' && n.Data[1] >= '1' && n.Data[1] <= '5')) {
		sb.WriteByte('\n')
	}
}
