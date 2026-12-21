package ats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/teamtailor"
)

func TestTeamtailorContract(t *testing.T) {
	srv := teamtailor.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewTeamtailorAdapter(testHTTP, nil)
	a.baseURL = func(string) string { return srv.URL }
	teamtailor.CompaniesByHost["careers.example.com"] = teamtailor.Company{Name: "Custom", Host: "careers.example.com"}
	t.Cleanup(func() { delete(teamtailor.CompaniesByHost, "careers.example.com") })

	runAdapterContract(t, adapterContract{
		name: "teamtailor", adapter: a, rosterLen: len(teamtailor.Companies),
		parseURLs: []urlCase{
			{"https://career.teamtailor.com/jobs/1-role", "career.teamtailor.com"},
			{"https://" + teamtailor.MockNonRosterHost + "/jobs", teamtailor.MockNonRosterHost},
			{"https://acme.na.teamtailor.com/jobs", "acme.na.teamtailor.com"},
			{"https://acme.au.teamtailor.com/jobs", "acme.au.teamtailor.com"},
			{"https://careers.example.com/jobs", "careers.example.com"},
			{"https://www.teamtailor.com/en", ""}, {"https://api.na.teamtailor.com/v1/jobs", ""}, {"https://careers.example.org/jobs", ""},
		},
		slug: teamtailor.MockHost, searchTotal: 3, searchCheckAll: true, searchCheckDate: true,
		query: "sap fico", queryTotal: 1, queryFirstTitle: "Expert SAP FICO & Reporting Finance",
		location: "Wielsbeke", locationTotal: 1,
		detailID: "a97df59d-7a99-4387-8956-8e032e8bf793", detailNoHTML: true,
		detail: &JobDetail{
			Title:    "Electromécanicien de maintenance (H/F/X)",
			Company:  teamtailor.MockHost,
			Location: "Engis",
			PostedAt: "2026-06-11",
		},
		detailNotFoundID: "no-such-id", detailNotFound: "pass a job_id exactly as returned",
		unknownSlug: "metadata.google.internal", unknownSlugErr: "unknown career-site host",
	})

	fs := mustFilters(t, a, teamtailor.MockHost)
	assert.Equal(t, []string{"Engis", "Wielsbeke"}, fs["city"])
	assert.Equal(t, []string{"BE"}, fs["country"])
	assert.Equal(t, []string{"WE&I"}, fs["region"])
	assert.Equal(t, 2, mustSearch(t, a, teamtailor.MockHost, SearchParams{Filters: FilterSet{"city": {"Engis"}, "country": {"BE"}}}).TotalCount)
	assertSearchErr(t, a, teamtailor.MockHost, SearchParams{Filters: FilterSet{"unsupported-teamtailor-filter": {"unused"}}}, "city, country, region")

	r1, r2 := mustSearch(t, a, teamtailor.MockHost, SearchParams{}), mustSearch(t, a, teamtailor.MockHost, SearchParams{})
	assert.Equal(t, jobIDs(r1.Jobs), jobIDs(r2.Jobs))
	assert.True(t, strings.HasPrefix(r1.Jobs[0].PostedAt, "20"))

	a.baseURL = func(host string) string {
		if host == "missing.teamtailor.com" {
			return srv.URL + "/missing"
		}
		return srv.URL
	}
	assertSearchErr(t, a, "missing.teamtailor.com", SearchParams{}, "not found upstream")

	missSrv := teamtailor.NewMissingLocationMockServer()
	t.Cleanup(missSrv.Close)
	aMiss := NewTeamtailorAdapter(testHTTP, nil)
	aMiss.baseURL = func(string) string { return missSrv.URL }
	byTitle := map[string]string{}
	for _, j := range mustSearch(t, aMiss, "carrtalent.na.teamtailor.com", SearchParams{}).Jobs {
		byTitle[j.Title] = j.Location
	}
	assert.Empty(t, byTitle["Experienced Real Estate Investment Professionals (Nationwide)"])
	assert.Equal(t, "Miami", byTitle["Home Buying Specialist"])
}
