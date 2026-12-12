package tsmc

import (
	"math"
	"os"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientAndParse(t *testing.T) {
	wantJobs := []Job{
		{ID: "21826", Slug: "R-D-Advanced-Packaging-Integration-Engineer", Title: "R&D Advanced Packaging Integration Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/05/28"},
		{ID: "19509", Slug: "TSMC-R-D-Process-Engineer-FLM-Forward-Looking-Module", Title: "TSMC R&D Process Engineer / FLM (Forward Looking Module)", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "302", Slug: "A10-RD-Device-Engineer", Title: "A10 RD Device Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "5354", Slug: "A14-R-D-Device-Engineer", Title: "A14 R&D Device Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "353", Slug: "A10-A14-RD-Integration-Engineer", Title: "A10/A14 RD Integration Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "6152", Slug: "Research-Pathfinding-Engineer", Title: "Research & Pathfinding Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "5351", Slug: "A14-R-D-SRAM-Engineer", Title: "A14 R&D SRAM Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "5353", Slug: "A14-R-D-Integration-Engineer", Title: "A14 R&D Integration Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "16359", Slug: "Research-and-Development-Engineer-R-D", Title: "Research and Development Engineer (R&D)", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
		{ID: "6154", Slug: "R-D-Module-Engineer", Title: "R&D Module Engineer", Location: "台灣", CareerArea: "研究發展", EmploymentType: "正職", Posted: "2026/03/17"},
	}
	wantDetail := &JobDetailResponse{
		ID:               "21826",
		Slug:             "R-D-Advanced-Packaging-Integration-Engineer",
		Title:            "R&D Advanced Packaging Integration Engineer",
		Company:          "台灣積體電路製造股份有限公司",
		Location:         "台灣",
		CareerArea:       "研究發展",
		JobType:          "工程師/管理師",
		EmploymentType:   "正職",
		Posted:           "2026/05/28",
		Responsibilities: "1. Lead the development and integration of novel advanced packaging technologies, processes, and materials.\n2. Design, execute, and analyze experiments to optimize packaging performance, reliability, and cost.\n3. Collaborate cross-functionally with design, module, and operations teams to ensure seamless integration and manufacturability.\n4. Identify and troubleshoot complex technical challenges in packaging integration, driving root cause analysis and solutions.\n5. Contribute to the strategic roadmap for advanced packaging, evaluating new technologies and intellectual property.",
		Qualifications:   "1. MS or Ph.D. in Electrical, Mechanical, Chemical, Materials Science, Physics, or a related engineering/science discipline.\n2. Possesses strong technical problem-solving and analytical skills, grounded in fundamental principles, with a proactive, hands-on approach and a strong sense of ownership; consistently demonstrates a growth mindset for continuous learning and development.\n3. Exceptional team player who fosters trust, drives innovation with disciplined execution, and is fluent in both Mandarin and English with excellent cross-functional communication skills.",
	}

	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, srv.Client())

	got, err := c.Jobs(t.Context(), &JobsRequest{
		Keyword:         "engineer",
		Locations:       []string{LocTaiwan},
		Categories:      []string{CatRD},
		JobTypes:        []string{JobTypeEngineer},
		EmploymentTypes: []string{EmployRegular},
	})
	require.NoError(t, err)
	assert.Equal(t, &JobsResponse{Total: 22, Jobs: wantJobs}, got)

	det, err := c.JobDetail(t.Context(), "21826")
	require.NoError(t, err)
	assert.Equal(t, wantDetail, det)
	_, err = c.JobDetail(t.Context(), "")
	require.Error(t, err)
	// The mock serves job 21826's page for every jobId; a canonical-ID mismatch
	// must fail instead of relabeling 21826's content as the requested job.
	_, err = c.JobDetail(t.Context(), "999")
	require.ErrorContains(t, err, "21826")

	c2 := NewClient("https://careers.tsmc.com", nil)
	raw, err := c2.jobsURL(&JobsRequest{Keyword: "A10/A14"})
	require.NoError(t, err)
	assert.Contains(t, raw, "/SearchJobs/A10%2FA14")
	for _, kw := range []string{".", ".."} {
		_, err := c2.jobsURL(&JobsRequest{Keyword: kw})
		assert.Error(t, err)
	}
	_, err = c2.jobsURL(&JobsRequest{Page: math.MaxInt})
	require.Error(t, err)

	open := func(p string) *goquery.Document {
		f, err := os.Open(p)
		require.NoError(t, err)
		defer f.Close()
		d, err := goquery.NewDocumentFromReader(f)
		require.NoError(t, err)
		return d
	}
	gotJobs, gotTotal, err := parseSearchHTML(open("testdata/jobs_rsp.html"))
	require.NoError(t, err)
	assert.Equal(t, 22, gotTotal)
	assert.Equal(t, wantJobs, gotJobs)
	// A bot challenge or redesigned page returns HTTP 200 without the results
	// panel; that must surface as an error, not an empty successful search.
	bad, _ := goquery.NewDocumentFromReader(strings.NewReader("<html><body>Access denied</body></html>"))
	_, _, err = parseSearchHTML(bad)
	require.Error(t, err)
	gotDet, ok := parseDetailHTML(open("testdata/job_detail_rsp.html"))
	require.True(t, ok)
	assert.Equal(t, *wantDetail, gotDet)
}
