package openingsmcp

import (
	"testing"

	"github.com/amikai/openings-mcp/internal/provider/flowxtra"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testFlowxtraMCPClientServer(t *testing.T) *mcp.ClientSession {
	t.Helper()
	srv := flowxtra.NewMockServer()
	t.Cleanup(srv.Close)
	c, err := flowxtra.NewClient(srv.URL, flowxtra.WithClient(srv.Client()))
	require.NoError(t, err)
	return newTestMCPClient(t, func(s *mcp.Server) { RegisterFlowxtra(s, c) })
}

func TestRegisterFlowxtra(t *testing.T) {
	c, err := flowxtra.NewClient("https://app.flowxtra.com/api")
	require.NoError(t, err)
	assertRegisteredTools(t, func(s *mcp.Server) { RegisterFlowxtra(s, c) }, "flowxtra_search_jobs", "flowxtra_get_job_detail")
}

func TestFlowxtraSearchJobsE2E(t *testing.T) {
	out := callTool[flowxtraSearchOutput](t, testFlowxtraMCPClientServer(t), "flowxtra_search_jobs", map[string]any{})
	assert.Equal(t, flowxtraSearchOutput{
		Total:    116,
		Page:     1,
		LastPage: 39,
		Data: []flowxtraJobSummary{
			{
				Title:     "Operario/a de envasado",
				Company:   "Arogreen",
				Location:  "Barcelona, Spain",
				Workplace: "On-site",
				Salary:    "EUR 21000/year",
				PostedAt:  "2026-07-23",
				JobID:     "M88PB",
				URL:       "https://flowxtra.com/apply/M88PB",
			},
			{
				Title:     "sales",
				Company:   "3S Spring",
				Location:  "Bizerte, Tunisia",
				Workplace: "Remote",
				Salary:    "EUR 100/monthly",
				PostedAt:  "2026-07-21",
				JobID:     "L99OW",
				URL:       "https://flowxtra.com/apply/L99OW",
			},
			{
				Title:     "warehouse assistant",
				Company:   "joseph logistics",
				Location:  "Alberta, Canada",
				Workplace: "On-site",
				PostedAt:  "2026-07-19",
				JobID:     "KrrNz",
				URL:       "https://flowxtra.com/apply/KrrNz",
			},
		},
	}, out)
}

func TestFlowxtraSearchJobsFilteredE2E(t *testing.T) {
	out := callTool[flowxtraSearchOutput](t, testFlowxtraMCPClientServer(t), "flowxtra_search_jobs", map[string]any{
		// The mock serves the captured filtered fixture whenever a
		// search-key is present (the real API narrows server-side).
		"query":     "sales",
		"workplace": "Remote",
		"page":      1,
	})
	assert.Equal(t, 4, out.Total)
	require.NotEmpty(t, out.Data)
	assert.Equal(t, "sales", out.Data[0].Title)
	assert.Equal(t, "3S Spring", out.Data[0].Company)
	assert.Equal(t, "Remote", out.Data[0].Workplace)
}

func TestFlowxtraGetJobDetailE2E(t *testing.T) {
	out := callTool[flowxtraDetailOutput](t, testFlowxtraMCPClientServer(t), "flowxtra_get_job_detail", map[string]any{"job_id": "M88PB"})
	assert.Equal(t, "Operario/a de envasado", out.Title)
	assert.Equal(t, "Arogreen", out.Company)
	assert.Equal(t, "https://www.arogreen.com", out.CompanyWebsite)
	assert.Equal(t, "Barcelona, Spain", out.Location)
	assert.Equal(t, "On-site", out.Workplace)
	assert.Equal(t, "Midlevel", out.Seniority)
	assert.Equal(t, []string{"Full-time"}, out.EmploymentTypes)
	assert.Equal(t, "EUR 21000/year", out.Salary)
	assert.Contains(t, out.Description, "Arogreen")
	assert.NotContains(t, out.Description, "<p>")
	assert.Equal(t, "https://arogreen.postular.link/job/operarioa-de-envasado/M88PB", out.ApplyURL)
}

func TestFlowxtraErrorsE2E(t *testing.T) {
	cs := testFlowxtraMCPClientServer(t)
	assert.Contains(t, callToolErr(t, cs, "flowxtra_get_job_detail", map[string]any{"job_id": "ZZZZZ99"}), "not found")
	assert.Contains(t, callToolErr(t, cs, "flowxtra_search_jobs", map[string]any{"workplace": "valueNotInEnum"}),
		"validating /properties/workplace: enum")
}

func TestFlowxtraSalary(t *testing.T) {
	null := flowxtra.NilFloat64{Null: true}
	for _, tt := range []struct {
		name             string
		min, max, salary flowxtra.NilFloat64
		currency, rate   string
		want             string
	}{
		{"min only", flowxtra.NewNilFloat64(21000), null, null, "EUR", "year", "EUR 21000/year"},
		{"range", flowxtra.NewNilFloat64(100000), flowxtra.NewNilFloat64(300000), null, "USD", "year", "USD 100000-300000/year"},
		{"fixed salary wins", flowxtra.NewNilFloat64(1), null, flowxtra.NewNilFloat64(500), "EUR", "month", "EUR 500/month"},
		{"max only", null, flowxtra.NewNilFloat64(90), null, "EUR", "hour", "EUR up to 90/hour"},
		{"unset", null, null, null, "EUR", "monthly", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.want, flowxtraSalary(tt.currency, tt.min, tt.max, tt.salary, tt.rate))
		})
	}
}
