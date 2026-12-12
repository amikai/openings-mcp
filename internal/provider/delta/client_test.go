package delta

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDeltaClient(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c, err := NewClient(srv.URL)
	require.NoError(t, err)
	ctx := t.Context()

	areas, err := c.GetAreaList(ctx, GetAreaListParams{Lang: "en-US"})
	require.NoError(t, err)
	require.NotEmpty(t, areas)
	assert.Equal(t, []string{"A", "TW"}, []string{areas[0].Value, areas[0].Text})

	res, err := c.SearchJobList(ctx, SearchJobListParams{Lang: "en-US"})
	require.NoError(t, err)
	require.NotEmpty(t, res)
	assert.Equal(t, []string{"C20260814001", "PT4B001", "自動化資深工程師"}, []string{res[0].EmpAddID, res[0].JobCode, res[0].JobName})

	areaRes, err := c.SearchJobList(ctx, SearchJobListParams{AreaID: "A", Lang: "zh-TW"})
	require.NoError(t, err)
	assert.Equal(t, "台灣", areaRes[0].AreaName.Value)

	kwRes, err := c.SearchJobList(ctx, SearchJobListParams{AddJobName: "軟體", Lang: "zh-TW"})
	require.NoError(t, err)
	assert.Contains(t, kwRes[0].JobName, "軟體")

	emptyRes, err := c.SearchJobList(ctx, SearchJobListParams{AddJobName: "NONEXISTENT_KEYWORD_XYZ", Lang: "en-US"})
	require.NoError(t, err)
	assert.Empty(t, emptyRes)

	detail, err := c.GetJobDetails(ctx, GetJobDetailsParams{EmpAddID: "C20260814001", Lang: "en-US"})
	require.NoError(t, err)
	require.NotEmpty(t, detail.JobDetails)
	assert.Equal(t, []string{
		"C20260814001",
		"PT4B001",
		"自動化資深工程師",
	}, []string{
		detail.JobDetails[0].EmpAddID,
		detail.JobDetails[0].JobCode,
		detail.JobDetails[0].JobName,
	})
	assert.Contains(t, detail.JobDetails[0].JobResponsibility.Value, "自动化控制系统设计")

	nf, err := c.GetJobDetails(ctx, GetJobDetailsParams{EmpAddID: "INVALID123", Lang: "en-US"})
	require.NoError(t, err)
	assert.Empty(t, nf.JobDetails)
}
