package ats

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/join"
)

func TestJoinContract(t *testing.T) {
	srv := join.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewJoinAdapter(srv.URL, testHTTP, nil)

	runAdapterContract(t, adapterContract{
		name: "join", adapter: a, rosterLen: len(join.Companies),
		parseURLs: []urlCase{
			{"https://join.com/companies/" + join.MockJobSlug, join.MockJobSlug},
			{"https://join.com/companies/not-in-roster", ""}, {"https://example.com/companies/" + join.MockJobSlug, ""},
		},
		slug: join.MockJobSlug, searchTotal: 3, searchCheckAll: true,
		query: "backend", queryTotal: 1, queryFirstTitle: "Senior Software Engineer (Backend/LLM Infrastructure)",
		location: "berlin", locationTotal: 3,
		filterContains: map[string][]string{"category": {"Software Development", "Other"}, "employment_type": {"Employee", "Internship"}},
		detailID:       join.MockJobIdParam, detailContains: []string{"Routine Labs"},
		detail: &JobDetail{
			JobID:   join.MockJobIdParam,
			Title:   "Senior Software Engineer (Backend/LLM Infrastructure)",
			Company: "Routine Labs",
		},
		detailNotFoundID: "00000000-nonexistent-job", unknownSlug: "not-in-roster",
	})

	assert.Equal(t, 1, mustSearch(t, a, join.MockJobSlug, SearchParams{Query: "software development"}).TotalCount)
	assert.Equal(t, 2, mustSearch(t, a, join.MockJobSlug, SearchParams{Filters: FilterSet{"category": {"Other"}}}).TotalCount)
	assert.Equal(t, 0, mustSearch(t, a, "hey-contact-heroes", SearchParams{}).TotalCount)

	dRem := mustDetail(t, a, join.MockRemoteJobSlug, join.MockRemoteJobIdParam)
	assert.Contains(t, dRem.Location, "Remote")
	assert.NotEqual(t, "Berlin", dRem.Location)
	assertDetailErr(t, a, "not-in-roster", join.MockJobIdParam, "")

	for _, tc := range []struct {
		city    string
		country string
		wp      string
		rem     string
		want    string
	}{
		{"Berlin", "Germany", "ONSITE", "", "Berlin, Germany"}, {"Berlin", "Germany", "HYBRID", "", "Berlin, Germany"},
		{"Berlin", "", "ONSITE", "", "Berlin"}, {"", "Germany", "ONSITE", "", "Germany"},
		{"Berlin", "Germany", "REMOTE", "ANYWHERE", "Remote (Anywhere) · Berlin, Germany"},
		{"", "", "REMOTE", "ANYWHERE", "Remote (Anywhere)"}, {"Hamburg", "Germany", "REMOTE", "COUNTRY", "Remote (Germany)"},
		{"Hamburg", "", "REMOTE", "COUNTRY", "Remote"}, {"Berlin", "Germany", "REMOTE", "", "Remote · Berlin, Germany"},
		{"", "", "REMOTE", "", "Remote"},
	} {
		assert.Equal(t, tc.want, joinLocation(tc.city, tc.country, tc.wp, tc.rem))
	}
}
