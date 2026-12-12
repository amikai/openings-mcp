package mokahr

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobsClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewJobsClient(srv.URL, nil)
	require.NoError(t, err)

	t.Run("list and paginate", func(t *testing.T) {
		list, err := c.ListJobs(t.Context(), ListJobsRequest{
			OrgId:    MockOrgID,
			SiteId:   MockSiteID,
			Limit:    NewOptInt(5),
			Offset:   NewOptInt(0),
			NeedStat: NewOptBool(true),
		})
		require.NoError(t, err)
		stats, ok := list.JobStats.Get()
		require.True(t, ok)
		// The total is the whole board, not the page.
		assert.Equal(t, NewOptInt(35), stats.Total)
		assert.Equal(t, NewOptString(MockOrgID), stats.OrgId)
		require.Len(t, list.Jobs, 5)
		first := list.Jobs[0]
		assert.Equal(t, MockJobID, first.ID)
		assert.Equal(t, "多模态理解（数据/算法）研究员", first.Title)
		assert.Equal(t, NewOptString("open"), first.Status)
		assert.Equal(t, NewOptString("2026-06-25T00:00"), first.OpenedAt)
		assert.Contains(t, first.JobDescription.Or(""), "<p><strong>【团队使命】</strong></p>")
		z, ok := first.Zhineng.Get()
		require.True(t, ok)
		assert.Equal(t, NewOptString("深度学习研究员"), z.Name)
		// locale defaults to en-US, so place names arrive romanized.
		locs := first.Locations.Or(nil)
		require.Len(t, locs, 2)
		assert.Equal(t, NewOptString("Gongshu"), locs[0].CityName)
		assert.Equal(t, NewOptString("Zhejiang"), locs[0].ProvinceName)
		assert.Equal(t, NewOptString("China"), locs[0].Country)
		assert.Equal(t, NewOptInt(31373), locs[0].ID)

		p2, err := c.ListJobs(t.Context(), ListJobsRequest{
			OrgId:    MockOrgID,
			SiteId:   MockSiteID,
			Limit:    NewOptInt(5),
			Offset:   NewOptInt(5),
			NeedStat: NewOptBool(true),
		})
		require.NoError(t, err)
		assert.Equal(t, NewOptInt(35), p2.JobStats.Value.Total)
		require.Len(t, p2.Jobs, 5)
		assert.Equal(t, "法务团队", p2.Jobs[0].Title)
		assert.NotEqual(t, MockJobID, p2.Jobs[0].ID)

		kw, err := c.ListJobs(t.Context(), ListJobsRequest{
			OrgId:    MockOrgID,
			SiteId:   MockSiteID,
			Limit:    NewOptInt(5),
			NeedStat: NewOptBool(true),
			Keyword:  NewOptString(MockKeyword),
		})
		require.NoError(t, err)
		assert.Equal(t, NewOptInt(1), kw.JobStats.Value.Total)
		require.Len(t, kw.Jobs, 1)
		assert.Equal(t, "AI平台运维工程师", kw.Jobs[0].Title)

		// Tenants that keep workplaces off the listing omit the key (or send an
		// explicit null): it has to decode to nothing rather than fail.
		noLoc, err := c.ListJobs(t.Context(), ListJobsRequest{
			OrgId:    MockNoLocationOrgID,
			SiteId:   MockNoLocationSiteID,
			Limit:    NewOptInt(5),
			NeedStat: NewOptBool(true),
		})
		require.NoError(t, err)
		require.NotEmpty(t, noLoc.Jobs)
		for _, j := range noLoc.Jobs {
			assert.NotEmpty(t, j.ID)
			assert.NotEmpty(t, j.Title)
			assert.Empty(t, j.Locations.Or(nil))
		}
	})

	t.Run("detail and errors", func(t *testing.T) {
		job, err := c.GetJob(t.Context(), GetJobRequest{OrgId: MockOrgID, SiteId: MockSiteID, JobId: MockJobID})
		require.NoError(t, err)
		assert.Equal(t, MockJobID, job.ID)
		assert.Equal(t, "多模态理解（数据/算法）研究员", job.Title)
		// The fields that only the detail endpoint carries.
		assert.Equal(t, NewOptString("全职"), job.Commitment)
		assert.Equal(t, NewOptString("2026-06-27T12:05:08"), job.PublishedAt)
		assert.Equal(t, NewOptString("DeepSeek"), job.Department.Value.Name)
		require.Len(t, job.Departments, 1)
		// Detail locations carry countryDescription and omit provinceId, unlike
		// the list endpoint's.
		locs := job.Locations.Or(nil)
		require.Len(t, locs, 2)
		assert.Equal(t, NewOptString("China"), locs[0].CountryDescription)
		assert.False(t, locs[0].ProvinceId.IsSet())

		var apiErr *APIError
		_, err = c.ListJobs(t.Context(), ListJobsRequest{OrgId: MockUnknownOrgID, SiteId: "1", Limit: NewOptInt(5)})
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, CodeSiteNotFound, apiErr.Code)
		assert.Equal(t, "未找到对应的官网", apiErr.Msg)

		_, err = c.GetJob(t.Context(), GetJobRequest{OrgId: MockOrgID, SiteId: MockSiteID, JobId: MockUnknownJobID})
		require.ErrorAs(t, err, &apiErr)
		assert.Equal(t, CodeJobNotFound, apiErr.Code)
		assert.Contains(t, apiErr.Msg, "您访问的职位已不存在")
	})

	// This also covers the plaintext branch of the deobfuscating transport: the
	// aggregations endpoint answers without the envelope.
	t.Run("filter aggregations", func(t *testing.T) {
		aggs, err := c.ListFilterAggregations(t.Context(), SiteRef{OrgId: MockOrgID, SiteId: MockSiteID})
		require.NoError(t, err)
		sys, ok := aggs.SystemFieldsAggregations.Get()
		require.True(t, ok)
		locs := sys.LocationAggregation.Value
		require.Len(t, locs.LocationList, 3)
		assert.Equal(t, NewOptString("Beijing"), locs.LocationList[0].Label)
		require.Len(t, locs.LocationList[0].LocationRows, 1)
		assert.Equal(t, NewOptInt(530103), locs.LocationList[0].LocationRows[0].ID)
		zn := sys.ZhinengAggregation.Value
		require.NotEmpty(t, zn.ZhinengList)
		assert.Equal(t, NewOptString("全栈开发/算法"), zn.ZhinengList[0].Label)
		assert.Equal(t, NewOptInt(16851), zn.ZhinengList[0].ID)
		// 职能 is a two-level tree; the functional group carries children.
		var withChildren *ZhinengFacet
		for i := range zn.ZhinengList {
			if len(zn.ZhinengList[i].Children) > 0 {
				withChildren = &zn.ZhinengList[i]
				break
			}
		}
		require.NotNil(t, withChildren)
		assert.Equal(t, NewOptString("职能部门"), withChildren.Label)
		assert.Equal(t, NewOptInt(236610), withChildren.Children[0].ParentId)
	})
}

func TestDeobfuscateURLsAndNullLocations(t *testing.T) {
	// A payload whose declared key does not decrypt it must fail loudly rather
	// than yield garbage the JSON decoder then misreports.
	_, err := deobfuscate([]byte(`{"data":"AAAAAAAAAAAAAAAAAAAAAA==","necromancer":"0123456789abcdef"}`))
	require.ErrorContains(t, err, "padding")

	body := []byte(`{"code":0,"success":true}`)
	out, err := deobfuscate(body)
	require.NoError(t, err)
	assert.Equal(t, body, out)

	assert.Equal(t, "https://app.mokahr.com/social-recruitment/high-flyer/140576", CareersURL(MockOrgID, MockSiteID))
	assert.Equal(t, "https://app.mokahr.com/social-recruitment/high-flyer/140576#/job/"+MockJobID, JobURL(MockOrgID, MockSiteID, MockJobID))

	// An explicit null is what a plain array schema turns into a hard decode
	// failure, so locations is modeled nullable. MokaHR has only ever been seen
	// omitting the key, but careers-URL input reaches tenants no roster sampling
	// has covered.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"code":0,"success":true,"msg":"成功","data":{"jobStats":{"orgId":"x","total":1},"jobs":[{"id":"a","title":"T","locations":null}]}}`)
	}))
	t.Cleanup(srv.Close)
	c, err := NewJobsClient(srv.URL, nil)
	require.NoError(t, err)
	list, err := c.ListJobs(t.Context(), ListJobsRequest{OrgId: "x", SiteId: "1"})
	require.NoError(t, err)
	require.Len(t, list.Jobs, 1)
	assert.Empty(t, list.Jobs[0].Locations.Or(nil))
}
