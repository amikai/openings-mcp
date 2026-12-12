package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/amikai/openings-mcp/internal/provider/recruitee"
)

// recruiteeCareersHostRE matches Recruitee career-site hosts and captures
// the company slug (subdomain). Reserved product hosts are rejected after
// the match.
//
// Examples (hostname):
//   - bunq.recruitee.com
//   - acme.recruitee.com
var recruiteeCareersHostRE = regexp.MustCompile(`(?i)^(?P<slug>.+)\.recruitee\.com$`)

// RecruiteeAdapter serves Recruitee career sites. The public /api/offers
// endpoint returns the complete board with full descriptions, so all search,
// filter, and detail behavior is implemented over that dump.
type RecruiteeAdapter struct {
	dumpAdapter
	hc      *http.Client
	baseURL func(slug string) string
}

func NewRecruiteeAdapter(hc *http.Client, dumpCache *DumpCache) *RecruiteeAdapter {
	a := &RecruiteeAdapter{hc: hc, baseURL: fmtBaseURL("https://%s.recruitee.com")}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("recruitee", recruitee.Companies, recruitee.CompaniesBySlug,
		func(c recruitee.Company) string { return c.Slug },
		func(c recruitee.Company) string { return c.Name },
		recruitee.Company.CareersURL, true, matchHostSlugFn(recruiteeCareersHostRE, commonReservedHosts)),
		dumpCache, strings.ToLower, a.fetchDump)
	a.detailCompany = func(slug string) string {
		return cmp.Or(recruitee.CompaniesBySlug[strings.ToLower(slug)].Name, slug)
	}
	return a
}

func (a *RecruiteeAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	client, err := recruitee.NewClient(a.baseURL(slug), recruitee.WithClient(a.hc))
	if err != nil {
		return nil, fmt.Errorf("recruitee: create client for %q: %w", slug, err)
	}
	res, err := client.GetOffers(ctx)
	if err != nil {
		return nil, fmt.Errorf("recruitee: fetch offers for %q: %w", slug, err)
	}
	or, ok := res.(*recruitee.OffersResponse)
	if !ok {
		if _, nf := res.(*recruitee.GetOffersNotFound); nf {
			return nil, errNotFoundUpstream("recruitee", "career-site subdomain", slug)
		}
		return nil, fmt.Errorf("recruitee: unexpected response type %T", res)
	}
	jobs := make([]dumpJob, 0, len(or.Offers))
	for _, o := range or.Offers {
		jobURL := o.CareersURL.Or("")
		if jobURL == "" && !o.Slug.Null && o.Slug.Value != "" {
			jobURL = fmt.Sprintf("https://%s.recruitee.com/o/%s", slug, o.Slug.Value)
		}
		postedTime, _ := parseTimeLayouts(o.PublishedAt.Or(o.CreatedAt.Or("")), "2006-01-02 15:04:05 MST", time.RFC3339)
		var cities []string
		var countries []string
		var displayParts []string
		for _, loc := range o.Locations {
			city, country := loc.City.Or(""), loc.Country.Or("")
			cities = appendDistinct(cities, city)
			countries = appendDistinct(countries, country)
			displayParts = appendDistinct(displayParts, cmp.Or(joinNonEmpty(", ", city, country), loc.Name.Or("")))
		}
		topCity := o.City.Or("")
		topCountry := o.Country.Or("")
		cities = appendDistinct(cities, topCity)
		countries = appendDistinct(countries, topCountry)
		if len(displayParts) == 0 {
			displayParts = appendDistinct(displayParts, cmp.Or(o.Location.Or(""), joinNonEmpty(", ", topCity, topCountry)))
		}
		display := strings.Join(displayParts, "; ")
		isRemote := o.Remote.Or(false) || strings.Contains(strings.ToLower(display), "remote")
		if display == "" && isRemote {
			display = "Remote"
		}
		fields := make(map[string][]string, 5)
		setField(fields, "city", cities...)
		setField(fields, "country", countries...)
		setField(fields, "department", o.Department.Or(""))
		setField(fields, "employmentType", o.EmploymentTypeCode.Or(""))
		setField(fields, "experience", o.ExperienceCode.Or(""))
		fullHTML := o.Description.Or("")
		if reqHTML := o.Requirements.Or(""); reqHTML != "" {
			fullHTML += "\n\n<h3>Requirements</h3>\n" + reqHTML
		}
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    strconv.Itoa(o.ID),
				Title:    o.Title.Or(""),
				Location: display,
				PostedAt: isoDate(postedTime),
				URL:      jobURL,
			},
			sortKey:     postedTime,
			orgUnit:     o.Department.Or(""),
			description: htmlToText(fullHTML),
			locations:   display,
			fields:      fields,
			isRemote:    isRemote,
		})
	}
	return jobs, nil
}
