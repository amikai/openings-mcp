package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/bamboohr"
)

var (
	_ Adapter = (*BambooHRAdapter)(nil)

	// bambooHRCareersHostRE matches BambooHR hosted careers-site hosts and
	// captures the tenant slug (subdomain). Reserved product hosts are rejected
	// after the match.
	//
	// Examples (hostname):
	//   - concept2.bamboohr.com
	//   - acme.bamboohr.com
	bambooHRCareersHostRE = regexp.MustCompile(`(?i)^(?P<slug>[^.]+)\.bamboohr\.com$`)
	bambooHRReservedHosts = map[string]bool{
		"api": true, "app": true, "careers": true, "developers": true, "documentation": true,
		"help": true, "marketplace": true, "partners": true, "status": true, "support": true, "www": true,
	}
)

const bambooHRDetailConcurrency = 8

// BambooHRAdapter serves BambooHR hosted careers sites. The public
// /careers/list endpoint returns the complete board in one response but
// only as sparse summaries - descriptions, compensation, and posting dates
// live on the per-job /careers/{id}/detail endpoint. Filters and unqueried
// Search run searchDump over the list dump alone (results carry no posted
// date). When Search receives a non-empty query, the adapter fans out to
// /careers/{id}/detail so tier-3 skill/technology matching can see full
// JDs. Detail hits the per-job endpoint directly.
type BambooHRAdapter struct {
	dumpAdapter
	hc      *http.Client
	baseURL func(slug string) string
}

// NewBambooHRAdapter derives a redirect-blocking copy of hc: BambooHR
// 302-redirects unknown tenants to its marketing site, and following that
// redirect would turn a diagnosable "no such tenant" into an HTML decode
// error.
func NewBambooHRAdapter(hc *http.Client, dumpCache *DumpCache) *BambooHRAdapter {
	c := *hc
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	a := &BambooHRAdapter{hc: &c, baseURL: fmtBaseURL("https://%s.bamboohr.com")}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("bamboohr", bamboohr.Companies, bamboohr.CompaniesBySlug,
		func(c bamboohr.Company) string { return c.Slug },
		func(c bamboohr.Company) string { return c.Name },
		bamboohr.Company.CareersURL, true, matchHostSlugFn(bambooHRCareersHostRE, bambooHRReservedHosts)),
		dumpCache, strings.ToLower, a.fetchDump)
	return a
}

func (a *BambooHRAdapter) Search(ctx context.Context, slug string, p SearchParams) (*SearchResult, error) {
	jobs, _, err := a.dump(ctx, slug)
	if err != nil {
		return nil, err
	}
	// The list feed has no JD text. Populate descriptions from detail so
	// the unified query contract (titles + skills/technologies) holds.
	// dump() results are read-only (may be cache-shared); clone before mutate.
	if strings.TrimSpace(p.Query) != "" {
		jobs = cloneDumpJobs(jobs)
		client, err := bamboohr.NewClient(a.baseURL(strings.ToLower(slug)), bamboohr.WithClient(a.hc))
		if err != nil {
			return nil, fmt.Errorf("bamboohr: create client for %q: %w", slug, err)
		}
		err = enrichDumpDescriptions(ctx, jobs, bambooHRDetailConcurrency, func(gCtx context.Context, id string) (string, error) {
			res, err := client.GetJobDetail(gCtx, bamboohr.GetJobDetailParams{ID: id})
			if err != nil {
				return "", fmt.Errorf("bamboohr: fetch job %q for %q: %w", id, slug, err)
			}
			switch r := res.(type) {
			case *bamboohr.DetailResponse:
				return htmlToText(r.Result.JobOpening.Description), nil
			case *bamboohr.NotFoundError:
				return "", nil
			case *bamboohr.GetJobDetailFound:
				return "", errNotFoundUpstream("bamboohr", "careers-site subdomain", slug)
			default:
				return "", fmt.Errorf("bamboohr: unexpected response type %T", res)
			}
		})
		if err != nil {
			return nil, err
		}
	}
	return searchDump(jobs, p)
}

func (a *BambooHRAdapter) Detail(ctx context.Context, slug, jobID string) (*JobDetail, error) {
	slug = strings.ToLower(slug)
	client, err := bamboohr.NewClient(a.baseURL(slug), bamboohr.WithClient(a.hc))
	if err != nil {
		return nil, fmt.Errorf("bamboohr: create client for %q: %w", slug, err)
	}
	res, err := client.GetJobDetail(ctx, bamboohr.GetJobDetailParams{ID: jobID})
	if err != nil {
		return nil, fmt.Errorf("bamboohr: fetch job %q for %q: %w", jobID, slug, err)
	}
	switch r := res.(type) {
	case *bamboohr.DetailResponse:
		jo := r.Result.JobOpening
		// Prefer jobOpening.location, falling back to jobOpening.atsLocation when it
		// is all-null, as the list path does. Some live postings (e.g. Ashtead job 35)
		// publish their only usable locality on atsLocation.
		loc := cmp.Or(
			joinNonEmpty(", ", jo.Location.City.Or(""), jo.Location.State.Or(""), jo.Location.AddressCountry.Or("")),
			joinNonEmpty(", ", jo.AtsLocation.City.Or(""), jo.AtsLocation.State.Or(""), jo.AtsLocation.Country.Or("")),
		)
		return &JobDetail{
			JobID:       jobID,
			Title:       jo.JobOpeningName,
			Company:     cmp.Or(bamboohr.CompaniesBySlug[slug].Name, slug),
			Location:    loc,
			PostedAt:    jo.DatePosted.Or(""),
			URL:         cmp.Or(jo.JobOpeningShareUrl, fmt.Sprintf("https://%s.bamboohr.com/careers/%s", slug, jobID)),
			Description: htmlToText(jo.Description),
		}, nil
	case *bamboohr.NotFoundError:
		return nil, errJobNotFound("bamboohr", slug, jobID)
	case *bamboohr.GetJobDetailFound:
		return nil, errNotFoundUpstream("bamboohr", "careers-site subdomain", slug)
	default:
		return nil, fmt.Errorf("bamboohr: unexpected response type %T", res)
	}
}

func (a *BambooHRAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	client, err := bamboohr.NewClient(a.baseURL(slug), bamboohr.WithClient(a.hc))
	if err != nil {
		return nil, fmt.Errorf("bamboohr: create client for %q: %w", slug, err)
	}
	res, err := client.ListJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("bamboohr: fetch board for %q: %w", slug, err)
	}
	lr, ok := res.(*bamboohr.ListResponse)
	if !ok {
		if _, found := res.(*bamboohr.ListJobsFound); found {
			return nil, errNotFoundUpstream("bamboohr", "careers-site subdomain", slug)
		}
		return nil, fmt.Errorf("bamboohr: unexpected response type %T", res)
	}
	jobs := make([]dumpJob, 0, len(lr.Result))
	for _, row := range lr.Result {
		fields := make(map[string][]string)
		workMode := bamboohr.WorkModeLabel(row.LocationType.Or(""))
		setField(fields, "department", row.DepartmentLabel.Or(""))
		setField(fields, "employmentType", row.EmploymentStatusLabel)
		setField(fields, "workplaceType", workMode)
		// Prefer the structured `location`, falling back to `atsLocation` (which
		// alone carries the country) when the former is all-null.
		loc := cmp.Or(
			joinNonEmpty(", ", row.Location.City.Or(""), row.Location.State.Or("")),
			joinNonEmpty(", ", row.AtsLocation.City.Or(""), row.AtsLocation.State.Or(""), row.AtsLocation.Country.Or("")),
		)
		// The list feed carries no posting date (it lives only on the detail
		// endpoint), so ordering falls to rank, then id. It carries no JD either;
		// Search fills descriptions when Query is set.
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    row.ID,
				Title:    row.JobOpeningName,
				Location: loc,
				URL:      fmt.Sprintf("https://%s.bamboohr.com/careers/%s", slug, row.ID),
			},
			orgUnit: row.DepartmentLabel.Or(""),
			// Every location string a row carries, including the work-mode label so
			// "remote"/"hybrid" queries hit rows whose only locality signal is locationType.
			locations: joinNonEmpty("; ",
				row.Location.City.Or(""), row.Location.State.Or(""),
				row.AtsLocation.City.Or(""), row.AtsLocation.State.Or(""),
				row.AtsLocation.Province.Or(""), row.AtsLocation.Country.Or(""),
				workMode),
			fields:   fields,
			isRemote: row.LocationType.Or("") == "1",
		})
	}
	return jobs, nil
}
