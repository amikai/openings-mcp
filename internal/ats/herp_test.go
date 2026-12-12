package ats

import (
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/amikai/openings-mcp/internal/provider/herp"
)

// Postings from testdata/company_rsp.json, picked for the property each one
// pins.
const (
	herpFullRemoteJobID = "ZluM2laebsdh" // FULL_REMOTEWORK, インサイドセールス, 東京都中央区 + 京都府
	herpHybridJobID     = "KJeVI46CBl58" // HYBRID_REMOTEWORK, コンサルティング role
	herpNoRemoteJobID   = "MGp32NANKleO" // no jobRemoteworkType at all
	herpBodyOnlyJobID   = "WZPIQQCxEKFO" // mentions コンサルティング only in its body
	herpSparseJobID     = "zCbE82jVP-8s" // company_sparse_rsp.json: no location of any kind
	herpOptOutJobID     = "FfCSxynEKKev" // company_media_optout_rsp.json: open, but no media apply action
)

func testHerpAdapter(t *testing.T) *HerpAdapter {
	t.Helper()
	srv := herp.NewMockServer()
	t.Cleanup(srv.Close)
	a := NewHerpAdapter(testHTTP, nil)
	a.baseURL = srv.URL
	return a
}

func TestHerpContract(t *testing.T) {
	a := testHerpAdapter(t)
	runAdapterContract(t, adapterContract{
		name: "herp", adapter: a, rosterLen: len(herp.Companies), hostPattern: true,
		parseURLs: []urlCase{
			{"https://herp.careers/careers/companies/notainc", "notainc"},
			{"https://herp.careers/careers/companies/notainc/jobs/" + herpFullRemoteJobID, "notainc"},
			{"https://herp.careers/v1/herpinc", "herpinc"},
			{"https://herp.careers/careers/companies/" + herp.MockSparseSlug, herp.MockSparseSlug},
			{"https://herp.careers/careers", ""}, {"https://careers.google.com/jobs", ""},
		},
		slug: herp.MockSlug, searchTotal: 51, searchJobsLen: pageSize, searchCheckAll: true, searchCheckDate: true,
		filterContains: map[string][]string{
			"jobRole":        {"インサイドセールス"},
			"jobCategory":    {"セールス・事業開発"},
			"employmentType": {"FULL_TIME"},
		},
		detailID: herpFullRemoteJobID,
		detail: &JobDetail{
			JobID:    herpFullRemoteJobID,
			Title:    "100｜インサイドセールス",
			Company:  "株式会社Helpfeel",
			PostedAt: "2026-02-03",
		},
		detailContains: []string{
			"年収 400万円〜",
			"必須スキル",
			"福利厚生",
			"最終更新\n2026-02-24",
			"応募受付\n受付中\n\n企業情報\n",
			"累計調達額: 33.3億円",
			"従業員数: 245名",
			"経営陣: 永田 周一（創業者）",
		},
		detailNotFoundID: "000000000000", detailNotFound: "pass a job_id exactly as returned by the job search",
		unknownSlug: herp.MockUnknownSlug, unknownSlugErr: "is not listed on HERP Career",
	})

	for _, j := range mustSearch(t, a, herp.MockSlug, SearchParams{}).Jobs {
		assert.Contains(t, j.URL, "/careers/companies/"+herp.MockSlug+"/jobs/"+j.JobID)
	}
	fs := mustFilters(t, a, herp.MockSlug)
	assert.ElementsMatch(t, []string{"東京都", "京都府"}, fs["prefecture"])
	assert.Equal(t, []string{"中央区"}, fs["city"])
	// The shared workplaceType key and bamboohr's label vocabulary, not this
	// upstream's FULL_REMOTEWORK/HYBRID_REMOTEWORK enum.
	assert.ElementsMatch(t, []string{"Remote", "Hybrid"}, fs["workplaceType"])

	byRole := mustSearch(t, a, herp.MockSlug, SearchParams{Filters: FilterSet{"jobRole": {"インサイドセールス"}}})
	assert.Equal(t, 4, byRole.TotalCount)
	assert.Contains(t, jobIDs(byRole.Jobs), herpFullRemoteJobID)
	assert.Equal(t, 49, mustSearch(t, a, herp.MockSlug, SearchParams{Filters: FilterSet{"prefecture": {"京都府"}}}).TotalCount)
	assertSearchErr(t, a, herp.MockSlug, SearchParams{Filters: FilterSet{"department": {"engineering"}}}, "jobRole")

	allIDs := func(p SearchParams) []string { return jobIDs(allSearchJobs(t, a, herp.MockSlug, p)) }
	remote := allIDs(SearchParams{Location: remoteLocation})
	assert.Contains(t, remote, herpFullRemoteJobID)
	assert.Contains(t, remote, herpHybridJobID)
	assert.NotContains(t, remote, herpNoRemoteJobID)
	full := allIDs(SearchParams{Filters: FilterSet{"workplaceType": {"Remote"}}})
	assert.Contains(t, full, herpFullRemoteJobID)
	assert.NotContains(t, full, herpHybridJobID)

	tokyo := allIDs(SearchParams{Location: "tokyo"})
	assert.Contains(t, tokyo, herpFullRemoteJobID)
	assert.ElementsMatch(t, allIDs(SearchParams{Location: "東京都"}), tokyo)
	assert.Contains(t, allIDs(SearchParams{Location: "中央区"}), herpFullRemoteJobID)
	assert.Contains(t, allIDs(SearchParams{Location: "上京区"}), herpFullRemoteJobID)
	assert.NotContains(t, mustSearch(t, a, herp.MockSlug, SearchParams{Location: "上京区"}).Jobs[0].Location, "上京区")

	ids := jobIDs(mustSearch(t, a, herp.MockSlug, SearchParams{Query: "コンサルティング"}).Jobs)
	assert.Less(t, slices.Index(ids, herpHybridJobID), slices.Index(ids, herpBodyOnlyJobID))

	for _, j := range mustSearch(t, a, herp.MockMediaOptOutSlug, SearchParams{}).Jobs {
		assert.Contains(t, j.URL, "/v1/"+herp.MockMediaOptOutSlug+"/"+j.JobID)
	}
	dOpt := mustDetail(t, a, herp.MockMediaOptOutSlug, herpOptOutJobID)
	assert.Contains(t, dOpt.URL, "/v1/"+herp.MockMediaOptOutSlug+"/"+herpOptOutJobID)
	// The company opting out of media applications says nothing about whether
	// this posting is open; isApplicable does.
	assert.Contains(t, dOpt.Description, "応募受付\n受付中")

	dOut := mustDetail(t, a, herp.MockOutsideFounderSlug, mustSearch(t, a, herp.MockOutsideFounderSlug, SearchParams{}).Jobs[0].JobID)
	assert.Contains(t, dOut.Description, "経営陣: 原 康紘, 諸岡 裕人（創業者）, 河内 佑介")
	assert.NotContains(t, dOut.Description, "原 康紘（創業者）")
	assert.Empty(t, mustDetail(t, a, herp.MockSparseSlug, herpSparseJobID).Location)
}
