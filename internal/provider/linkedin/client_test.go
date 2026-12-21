package linkedin

import (
	"bytes"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var wantJobs = []Job{
	{
		ID:         "4422697744",
		Title:      "Software Engineer",
		Company:    "BoostDraft",
		CompanyURL: "https://www.linkedin.com/company/boostdraft",
		Location:   "Taiwan",
		PostedDate: "2026-06-03",
	},
	{
		ID:         "4430577683",
		Title:      "Software Engineer, Apps, Pixel",
		Company:    "Google",
		CompanyURL: "https://www.linkedin.com/company/google",
		Location:   "Banqiao District, New Taipei City, Taiwan",
		PostedDate: "2026-06-22",
	},
	{
		ID:         "4435540496",
		Title:      "Software Engineer",
		Company:    "Mphasis",
		CompanyURL: "https://in.linkedin.com/company/mphasis",
		Location:   "Taipei, Taipei City, Taiwan",
		PostedDate: "2026-07-01",
	},
	{
		ID:         "4409906484",
		Title:      "Software Engineer (Taipei)",
		Company:    "Nitra",
		CompanyURL: "https://www.linkedin.com/company/nitrahq",
		Location:   "Taipei, Taipei City, Taiwan",
		PostedDate: "2026-05-07",
	},
	{
		ID:         "4430941394",
		Title:      "(f2pool) Software Engineer - Back-end / Full-stack",
		Company:    "stakefish",
		CompanyURL: "https://vg.linkedin.com/company/stakefish",
		Location:   "Taiwan",
		PostedDate: "2026-05-25",
	},
	{
		ID:         "4435420998",
		Title:      "Full Stack Software Engineer",
		Company:    "MediaTek",
		CompanyURL: "https://tw.linkedin.com/company/mediatek",
		Location:   "Hsinchu, Taiwan, Taiwan",
		PostedDate: "2026-07-03",
	},
	{
		ID:         "4425114186",
		Title:      "Software Engineer - Dajia, Taichung City, Taiwan",
		Company:    "Winbro",
		CompanyURL: "https://www.linkedin.com/company/winbro",
		Location:   "Dajia District, Taichung City, Taiwan",
		PostedDate: "2026-05-12",
	},
	{
		ID:         "4435546265",
		Title:      "Software Engineer",
		Company:    "Mphasis",
		CompanyURL: "https://in.linkedin.com/company/mphasis",
		Location:   "Taipei, Taipei City, Taiwan",
		PostedDate: "2026-07-01",
	},
	{
		ID:         "4435541354",
		Title:      "Software Engineer",
		Company:    "Mphasis",
		CompanyURL: "https://in.linkedin.com/company/mphasis",
		Location:   "Taipei, Taipei City, Taiwan",
		PostedDate: "2026-07-01",
	},
	{
		ID:         "4401701902",
		Title:      "Senior Software Engineer / Lead Software Engineer",
		Company:    "BoostDraft",
		CompanyURL: "https://www.linkedin.com/company/boostdraft",
		Location:   "Taiwan",
		PostedDate: "2026-04-14",
	},
}

// wantDetail omits Description (asserted separately via assert.Contains
// below): the real posting's description is a very large bilingual blob and
// pinning it verbatim would make this test brittle to content edits on
// LinkedIn's side rather than to parsing logic.
var wantDetail = &JobDetailResponse{
	ID:             "4422697744",
	Title:          "Software Engineer",
	Company:        "BoostDraft",
	Location:       "Taiwan",
	Posted:         "1 month ago",
	SeniorityLevel: "Entry level",
	EmploymentType: "Full-time",
	JobFunction:    "Other",
	Industries:     "IT Services and IT Consulting",
	CompanyLogo:    "https://media.licdn.com/dms/image/v2/D560BAQH6X5Q3LYFEvA/company-logo_100_100/B56ZX0zJbWHQAQ-/0/1743568803895/boostdraft_logo?e=2147483647&v=beta&t=IQ7Xd6zntdf-iDGHH8n9cqTwd_GBsJXXb5kTSlDxi3I",
}

func TestLinkedin(t *testing.T) {
	srv := NewMockServer()
	defer srv.Close()
	c, ctx := NewClient(srv.URL, srv.Client()), t.Context()

	jobs, err := c.Jobs(ctx, &JobsRequest{Keywords: "software engineer", Location: "Taiwan"})
	require.NoError(t, err)
	assert.Equal(t, &JobsResponse{Jobs: wantJobs}, jobs)

	got, err := c.JobDetail(ctx, "4422697744")
	require.NoError(t, err)
	desc := got.Description
	got.Description = ""
	assert.Equal(t, wantDetail, got)
	assert.Contains(t, desc, "BoostDraft is a software engineering company")
	assert.Contains(t, desc, "Fluent in coding with C#")

	_, err = NewClient("https://example.invalid", http.DefaultClient).JobDetail(ctx, "")
	assert.Error(t, err)

	// A cold JobDetail call (no prior Jobs on the same client) must prime the
	// session first, mirroring LinkedIn 999-authwalling a cookieless jobs/view
	// request that succeeds once it carries cookies from a prior request.
	var searched bool
	mux := http.NewServeMux()
	mux.HandleFunc("/jobs/search", func(w http.ResponseWriter, _ *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "JSESSIONID", Value: "primed"})
		searched = true
		_, _ = w.Write([]byte("<html></html>"))
	})
	mux.HandleFunc("/jobs/view/", func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("JSESSIONID"); err != nil {
			w.WriteHeader(999)
			return
		}
		_, _ = w.Write(mockJobDetailRsp)
	})
	coldSrv := httptest.NewServer(mux)
	defer coldSrv.Close()
	jar, _ := cookiejar.New(nil)
	got, err = NewClient(coldSrv.URL, &http.Client{Jar: jar}).JobDetail(ctx, "4422697744")
	require.NoError(t, err)
	assert.True(t, searched)
	assert.Equal(t, "4422697744", got.ID)

	// LinkedIn's real jobs/view/{id} endpoint returns this non-standard status
	// for bot-suspected requests with no session cookies (observed while building
	// this package's fixtures); getHTML must surface a clear error rather than
	// try to parse the authwall redirect page as job HTML.
	blocked := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(999)
		_, _ = w.Write([]byte(`<html><head><script>window.location.href="/authwall";</script></head></html>`))
	}))
	defer blocked.Close()
	_, err = NewClient(blocked.URL, blocked.Client()).getHTML(ctx, blocked.URL+"/jobs/view/1", "")
	require.ErrorContains(t, err, "999")

	parseDoc := func(raw string) *goquery.Document {
		d, err := goquery.NewDocumentFromReader(bytes.NewReader([]byte(raw)))
		require.NoError(t, err)
		return d
	}
	// A zero-result search returns an essentially empty fragment (observed live:
	// "<!DOCTYPE html>\n\n<!---->"); that is a valid empty search.
	empty, err := parseJobsHTML(parseDoc("<!DOCTYPE html>\n\n<!---->"))
	require.NoError(t, err)
	assert.Empty(t, empty)
	// A page with content but no job cards is a challenge page or selector
	// drift, not an empty search.
	_, err = parseJobsHTML(parseDoc(`<html><body><h1>Sign in to continue</h1></body></html>`))
	require.Error(t, err)

	// The real fixture carries no remote postings (LinkedIn doesn't expose a
	// structured remote flag on search cards), so remote detection is exercised
	// with minimal literal markup instead.
	remote, err := parseJobsHTML(parseDoc(`<html><body><ul><li><div class="base-card base-search-card job-search-card" data-entity-urn="urn:li:jobPosting:999"><a class="base-card__full-link" href="https://www.linkedin.com/jobs/view/remote-backend-engineer-at-acme-999?position=1"><span class="sr-only">Remote Backend Engineer</span></a><h4 class="base-search-card__subtitle"><a href="https://www.linkedin.com/company/acme">Acme</a></h4><div class="base-search-card__metadata"><span class="job-search-card__location">Worldwide</span><time class="job-search-card__listdate" datetime="2026-01-02">1 day ago</time></div></div></li></ul></body></html>`))
	require.NoError(t, err)
	assert.Equal(t, []Job{{ID: "999", Title: "Remote Backend Engineer", Company: "Acme", CompanyURL: "https://www.linkedin.com/company/acme", Location: "Worldwide", PostedDate: "2026-01-02", Remote: true}}, remote)

	// The real fixture's job used LinkedIn's own Easy Apply, so it carries no
	// <code id="applyUrl">. Exercise the external-ATS-redirect path with a
	// minimal literal snippet: an HTML comment where "url" is the first query
	// parameter (matching python-jobspy's own `(?<=\?url=)` lookbehind, which
	// likewise only matches "url" immediately after "?", not after a preceding
	// "&other=..." param).
	applyDetail, ok := parseJobDetailHTML(parseDoc(`<html><body><h1 class="topcard__title">Widget Engineer</h1><code id="applyUrl"><!--"https://distro.example.com/redirect?url=https%3A%2F%2Fjobs.example.com%2Fapply%2F123"--></code></body></html>`), "123")
	require.True(t, ok)
	assert.Equal(t, "https://jobs.example.com/apply/123", applyDetail.ApplyURL)
	assert.False(t, strings.Contains(applyDetail.ApplyURL, "%3A"))
}
