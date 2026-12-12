package ats

import (
	"cmp"
	"context"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/amikai/openings-mcp/internal/provider/teamtailor"
)

// teamtailorCareersHostRE matches *.teamtailor.com hosts (including regional
// labels like .na / .eu / .au). Reserved product hosts are rejected after
// the match; curated custom domains are recognized via the roster.
//
// Examples (hostname):
//   - career.teamtailor.com
//   - acme.na.teamtailor.com
//   - acme.au.teamtailor.com
var teamtailorCareersHostRE = regexp.MustCompile(`(?i)^[a-z0-9.-]+\.teamtailor\.com$`)

// TeamtailorAdapter serves Teamtailor career sites. The public /jobs.json
// endpoint returns the complete board with full descriptions, so all search,
// filter, and detail behavior is implemented over that dump.
type TeamtailorAdapter struct {
	dumpAdapter
	hc      *http.Client
	baseURL func(host string) string
}

func NewTeamtailorAdapter(hc *http.Client, dumpCache *DumpCache) *TeamtailorAdapter {
	a := &TeamtailorAdapter{hc: hc, baseURL: fmtBaseURL("https://%s")}
	a.dumpAdapter = newSimpleDumpAdapter(newRosterMeta("teamtailor", teamtailor.Companies, teamtailor.CompaniesByHost,
		func(c teamtailor.Company) string { return c.Host },
		func(c teamtailor.Company) string { return c.Name },
		teamtailor.Company.CareersURL, true,
		// ParseCareersURL recognizes every non-reserved Teamtailor-hosted career site
		// and curated custom-domain sites. The lowercase hostname is already the slug
		// form accepted by the other adapter methods.
		func(u *url.URL) (string, bool) {
			host := strings.ToLower(u.Hostname())
			if !isTeamtailorCareerHost(host) {
				return "", false
			}
			return host, true
		}), dumpCache, strings.ToLower, a.fetchDump)
	a.detailCompany = func(slug string) string {
		return cmp.Or(teamtailor.CompaniesByHost[strings.ToLower(slug)].Name, slug)
	}
	return a
}

func isTeamtailorCareerHost(host string) bool {
	if _, ok := teamtailor.CompaniesByHost[host]; ok {
		return true
	}
	if !teamtailorCareersHostRE.MatchString(host) {
		return false
	}
	prefix, _ := strings.CutSuffix(host, ".teamtailor.com")
	first, _, _ := strings.Cut(prefix, ".")
	return !commonReservedHosts[first]
}

func (a *TeamtailorAdapter) fetchDump(ctx context.Context, slug string) ([]dumpJob, error) {
	if !isTeamtailorCareerHost(slug) {
		return nil, fmt.Errorf(
			"teamtailor: unknown career-site host %q; pass a curated host or a *.teamtailor.com careers URL", slug,
		)
	}
	client, err := teamtailor.NewClient(a.baseURL(slug), teamtailor.WithClient(a.hc))
	if err != nil {
		return nil, fmt.Errorf("teamtailor: create client for %q: %w", slug, err)
	}
	res, err := client.GetJobs(ctx)
	if err != nil {
		return nil, fmt.Errorf("teamtailor: fetch jobs for %q: %w", slug, err)
	}
	feed, ok := res.(*teamtailor.CareerFeed)
	if !ok {
		if _, nf := res.(*teamtailor.GetJobsNotFound); nf {
			return nil, errNotFoundUpstream("teamtailor", "career-site host", slug)
		}
		return nil, fmt.Errorf("teamtailor: unexpected response type %T", res)
	}
	jobs := make([]dumpJob, 0, len(feed.Items))
	for _, j := range feed.Items {
		var cities []string
		var regions []string
		var countries []string
		var search []string
		for _, p := range j.Jobposting.JobLocation {
			addr := p.Address
			cities = appendDistinct(cities, addr.AddressLocality)
			countries = appendDistinct(countries, addr.AddressCountry)
			regions = appendDistinct(regions, addr.AddressRegion.Or(""))
			search = appendDistinct(search, addr.AddressLocality)
			search = appendDistinct(search, addr.AddressCountry)
			search = appendDistinct(search, addr.AddressRegion.Or(""))
			search = appendDistinct(search, addr.StreetAddress.Or(""))
			search = appendDistinct(search, addr.PostalCode.Or(""))
		}
		display := cities
		if len(display) == 0 {
			display = regions
		}
		if len(display) == 0 {
			display = countries
		}
		fields := make(map[string][]string, 3)
		setField(fields, "city", cities...)
		setField(fields, "region", regions...)
		setField(fields, "country", countries...)
		jobs = append(jobs, dumpJob{
			summary: JobSummary{
				JobID:    j.ID.String(),
				Title:    j.Title,
				Location: strings.Join(display, "; "),
				PostedAt: isoDate(j.DatePublished),
				URL:      j.URL,
			},
			sortKey:     j.DatePublished,
			description: htmlToText(j.ContentHTML),
			locations:   strings.Join(search, "; "),
			fields:      fields,
		})
	}
	return jobs, nil
}
