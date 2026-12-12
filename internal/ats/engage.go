package ats

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/engage"
)

var (
	_ Adapter = (*EngageAdapter)(nil)

	// engageCareersURLRE matches an engage tenant careers page and captures the
	// slug. Board and posting URLs share the same first segment.
	//
	// Examples (hostname + escaped path):
	//   - en-gage.net/nova_career/
	//   - en-gage.net/nova_career/work_17046487/
	engageCareersURLRE = regexp.MustCompile(`(?i)^en-gage\.net/(?P<slug>[a-z0-9][a-z0-9_-]*)(?:/|$)`)

	// engageReservedPaths are en-gage.net first segments that belong to the site
	// itself rather than to a tenant, so a URL under them is not a careers URL.
	engageReservedPaths = map[string]bool{
		"user": true, "api": true, "apply": true, "search": true, "search2": true,
		"common_user": true, "common_new": true, "imagefile": true, "imagefile_user": true,
	}

	// engageRemoteMarkers are the terms engage tenants write into a posting's
	// title or location line to mean remote work. The board has no structured
	// remote field, so matching this text is the only way location:"remote" can
	// hit anything.
	engageRemoteMarkers = []string{"リモート", "在宅", "テレワーク", "remote"}

	// engageSalaryPeriods maps schema.org pay periods to the label Japanese
	// postings use.
	engageSalaryPeriods = map[string]string{
		"YEAR": "年収", "MONTH": "月給", "WEEK": "週給", "DAY": "日給", "HOUR": "時給",
	}

	// engageTagRE strips the markup engage embeds in the JSON-LD description,
	// which is an HTML fragment rather than plain text.
	engageTagRE = regexp.MustCompile(`(?s)<[^>]*>`)
	// engageBlockTagRE matches the tags that end a visual line, so removing markup
	// does not run separate paragraphs together.
	engageBlockTagRE = regexp.MustCompile(`(?i)<(?:br\s*/?|/p|/div|/li|/h[1-6])>`)

	engageEntities = strings.NewReplacer(
		"&nbsp;", " ", "&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`, "&#39;", "'",
	)
)

// EngageAdapter serves companies hosted on engage (エン・ジャパン), the free ATS
// whose tenants each get a careers site at en-gage.net/<slug>/. One request
// returns a tenant's board, so search and filtering are implemented over that
// dump; the board carries no posting text, so Detail fetches the posting page.
//
// The board is a capped dump, not a complete one: engage returns at most
// [engage.CategoryCap] jobs per employment category and offers no pagination.
// For a tenant over that ceiling, Search results and TotalCount are a lower
// bound on the true board.
type EngageAdapter struct {
	dumpAdapter
	hc      *http.Client
	baseURL string
}

func NewEngageAdapter(hc *http.Client, dumpCache *DumpCache) *EngageAdapter {
	a := &EngageAdapter{hc: hc, baseURL: "https://en-gage.net"}
	meta := newRosterMeta("engage", engage.Companies, engage.CompaniesBySlug,
		func(c engage.Company) string { return c.Slug },
		func(c engage.Company) string { return c.Name },
		engage.Company.CareersURL, true, func(u *url.URL) (string, bool) {
			slug, ok := matchCareersSlug(engageCareersURLRE, u)
			if !ok {
				return "", false
			}
			if slug = strings.ToLower(slug); engageReservedPaths[slug] || strings.HasPrefix(slug, "sitemap") {
				return "", false
			}
			return slug, true
		})
	a.dumpAdapter = newSimpleDumpAdapter(meta, dumpCache, strings.ToLower, a.fetchDump)
	return a
}

// Detail fetches the posting page, because the board lists jobs without their
// descriptions.
func (a *EngageAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	slug = strings.ToLower(slug)
	d, err := engage.NewClient(a.baseURL, a.hc).Job(ctx, slug, jobID)
	if err != nil {
		if errors.Is(err, engage.ErrJobNotFound) {
			return nil, errJobNotFound("engage", slug, jobID)
		}
		if errors.Is(err, engage.ErrBoardNotFound) {
			return nil, fmt.Errorf("engage: company %q has no board at en-gage.net/%s/", slug, slug)
		}
		return nil, fmt.Errorf("engage: fetch job %q for %q: %w", jobID, slug, err)
	}
	var salaries []string
	for _, s := range d.Salaries {
		if line := engageSalaryLine(s); line != "" {
			salaries = append(salaries, line)
		}
	}
	// The unified JobDetail has one free-text field, so the JSON-LD description
	// carries the body and the remaining structured facts are appended as
	// labeled sections rather than dropped.
	var b strings.Builder
	writeTextSection(&b, "仕事内容", engagePlainText(d.DescriptionHTML))
	for _, s := range d.Sections {
		writeTextSection(&b, s.Heading, s.Text)
	}
	writeTextSection(&b, "雇用形態", d.EmploymentType)
	writeTextSection(&b, "給与", strings.Join(salaries, "\n"))
	writeTextSection(&b, "勤務地",
		joinNonEmpty(" ", d.Location.PostalCode, d.Location.Region, d.Location.Locality, d.Location.Street))
	writeTextSection(&b, "企業サイト", d.Organization.SameAs)
	return &JobDetail{
		JobID:       d.WorkID,
		Title:       d.Title,
		Company:     d.Organization.Name,
		Location:    strings.TrimSpace(d.Location.Region + d.Location.Locality + d.Location.Street),
		PostedAt:    isoDate(d.DatePosted),
		URL:         fmt.Sprintf("%s/%s/work_%s/", a.baseURL, slug, d.WorkID),
		Description: b.String(),
	}, nil
}

func (a *EngageAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	board, err := engage.NewClient(a.baseURL, a.hc).Board(ctx, slug)
	if err != nil {
		if errors.Is(err, engage.ErrBoardNotFound) {
			return nil, fmt.Errorf("engage: company %q has no board at en-gage.net/%s/", slug, slug)
		}
		if errors.Is(err, engage.ErrEmptyBoard) {
			// engage serves no empty boards, so zero parsed jobs means the
			// board markup moved rather than the tenant closing every role.
			return nil, fmt.Errorf("engage: board for %q returned no parsable jobs: %w", slug, err)
		}
		return nil, fmt.Errorf("engage: fetch board %q: %w", slug, err)
	}
	all := board.Jobs()
	jobs := make([]dumpJob, 0, len(all))
	for _, j := range all {
		fields := make(map[string][]string)
		setField(fields, "employmentType", strings.TrimSpace(j.EmploymentType))
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    j.WorkID,
				Title:    j.Title,
				Location: j.Area,
				PostedAt: isoDate(j.LastUpdated),
				URL:      fmt.Sprintf("%s/%s/work_%s/", a.baseURL, slug, j.WorkID),
			},
			sortKey: j.LastUpdated,
			orgUnit: j.EmploymentType,
			// The board lists postings without their text, so the query's
			// description tier has nothing to match; title, salary, and area are
			// all engage exposes before Detail.
			locations: j.Area + " " + j.Salary,
			fields:    fields,
			isRemote:  engageIsRemote(j),
		})
	}
	return jobs, nil
}

func engageIsRemote(j engage.Job) bool {
	return containsAnyFold(j.Title+" "+j.Area, engageRemoteMarkers)
}

// engageSalaryLine renders one baseSalary entry. The JSON-LD carries the
// bounds as strings and frequently omits the upper one.
func engageSalaryLine(s engage.Salary) string {
	if s.MinValue == "" && s.MaxValue == "" {
		return ""
	}
	label := cmp.Or(engageSalaryPeriods[strings.ToUpper(s.UnitText)], "給与")
	currency := s.Currency
	if currency == "JPY" {
		currency = "円"
	}
	switch {
	case s.MinValue != "" && s.MaxValue != "":
		return fmt.Sprintf("%s %s〜%s%s", label, s.MinValue, s.MaxValue, currency)
	case s.MinValue != "":
		return fmt.Sprintf("%s %s%s〜", label, s.MinValue, currency)
	default:
		return fmt.Sprintf("%s 〜%s%s", label, s.MaxValue, currency)
	}
}

func engagePlainText(html string) string {
	s := engageEntities.Replace(engageTagRE.ReplaceAllString(engageBlockTagRE.ReplaceAllString(html, "\n"), ""))
	var kept []string
	for _, line := range strings.Split(s, "\n") {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			kept = append(kept, trimmed)
		}
	}
	return strings.Join(kept, "\n")
}
