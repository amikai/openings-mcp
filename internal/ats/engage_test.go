package ats

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/engage"
)

func TestEngageContract(t *testing.T) {
	srv := engage.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewEngageAdapter(testHTTP, nil)
	a.baseURL = srv.URL

	runAdapterContract(t, adapterContract{
		name: "engage", adapter: a, rosterLen: len(engage.Companies),
		parseURLs: []urlCase{
			{"https://en-gage.net/nova_career/", "nova_career"}, {"https://en-gage.net/nova_career", "nova_career"},
			{"https://en-gage.net/nova_career/work_17046487/", "nova_career"},
			{"https://en-gage.net/nova_career/work_17046487/?via_recruit_page=1", "nova_career"},
			{"https://en-gage.net/aspark-tokyo/", "aspark-tokyo"}, {"https://en-gage.net/2918/", "2918"},
			{"https://EN-GAGE.NET/nova_career/", "nova_career"},
			{"https://en-gage.net/user/search/", ""}, {"https://en-gage.net/user/search/desc/17046487/", ""},
			{"https://en-gage.net/sitemap_index.xml", ""}, {"https://en-gage.net/common_user/css/dev/search.css", ""},
			{"https://en-gage.net/", ""}, {"https://herp.careers/careers/companies/notainc", ""},
			{"https://en-gage.net.evil.example/nova_career/", ""},
		},
		slug: engage.MockSlug, searchTotal: -1, searchCheckAll: true, filterKeys: []string{"employmentType"},
		detailID: engage.MockWorkID, detail: &JobDetail{JobID: engage.MockWorkID}, detailNoHTML: true,
		detailNotFoundID: engage.MockUnknownWorkID, detailNotFound: "job search",
		unknownSlug: engage.MockUnknownSlug, unknownSlugErr: engage.MockUnknownSlug,
	})

	all := allSearchJobs(t, a, engage.MockSlug, SearchParams{})
	assert.Greater(t, len(all), engage.CategoryCap)
	for _, j := range all[:min(len(all), pageSize)] {
		assert.True(t, strings.HasSuffix(j.URL, "/work_"+j.JobID+"/"))
	}
	fs := mustFilters(t, a, engage.MockSlug)
	assert.Len(t, fs["employmentType"], 2)
	filtered := allSearchJobs(t, a, engage.MockSlug, SearchParams{Filters: FilterSet{"employmentType": {fs["employmentType"][0]}}})
	assert.Less(t, len(filtered), len(all))
	assertSearchErr(t, a, engage.MockSlug, SearchParams{Filters: FilterSet{"nonsense": {"x"}}}, "")

	assert.Equal(t, 1, mustSearch(t, a, engage.MockMinimalSlug, SearchParams{}).TotalCount)
	assert.Equal(t, engage.CategoryCap, mustSearch(t, a, engage.MockCapSlug, SearchParams{}).TotalCount)

	d := mustDetail(t, a, engage.MockSlug, engage.MockWorkID)
	assert.NotEmpty(t, d.Title)
	assert.NotEmpty(t, d.Company)
	assert.True(t, strings.HasSuffix(d.URL, "/work_"+engage.MockWorkID+"/"))
	// The description is rendered from the JSON-LD fragment, so no markup
	// should survive into the unified plain-text field.
	assert.NotContains(t, d.Description, "<br")
	assert.NotContains(t, d.Description, "&nbsp;")

	for _, tc := range []struct {
		in   engage.Salary
		want string
	}{
		{engage.Salary{Currency: "JPY", UnitText: "YEAR", MinValue: "3600000", MaxValue: "5000000"}, "年収 3600000〜5000000円"},
		{engage.Salary{Currency: "JPY", UnitText: "MONTH", MinValue: "213000"}, "月給 213000円〜"},
		{engage.Salary{Currency: "JPY", UnitText: "HOUR", MaxValue: "1500"}, "時給 〜1500円"},
		{engage.Salary{Currency: "JPY", UnitText: "FORTNIGHT", MinValue: "1"}, "給与 1円〜"},
		{engage.Salary{Currency: "JPY", UnitText: "YEAR"}, ""},
	} {
		assert.Equal(t, tc.want, engageSalaryLine(tc.in))
	}
	assert.True(t, engageIsRemote(engage.Job{Title: "フルリモート可のエンジニア"}))
	assert.True(t, engageIsRemote(engage.Job{Area: "在宅勤務"}))
	assert.True(t, engageIsRemote(engage.Job{Title: "Fully Remote Engineer"}))
	assert.False(t, engageIsRemote(engage.Job{Title: "受付", Area: "北海道札幌市"}))
	assert.Equal(t, "未経験OK\n■ 仕事内容\nA B", engagePlainText("未経験OK<br/><p>■ 仕事内容</p><div>A&nbsp;B</div>"))
}
