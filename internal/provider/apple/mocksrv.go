package apple

import (
	"embed"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"

	"github.com/amikai/openings-mcp/internal/provider/mockhttp"
)

const (
	mockCSRFToken     = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	MockJobID         = "200624996"
	MockNotFoundJobID = "999999999"
)

//go:embed testdata/*
var testdataFS embed.FS

func td(name string) []byte {
	b, _ := testdataFS.ReadFile("testdata/" + name)
	return b
}

// NewMockServer returns an httptest.Server that replays captured Apple Jobs
// responses, including the CSRF header and session-cookie search contract.
// The caller owns the server and must Close it.
func NewMockServer() *httptest.Server {
	return mockhttp.TLSServer(map[string]http.HandlerFunc{
		"GET /api/v1/CSRFToken": func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("x-apple-csrf-token", mockCSRFToken)
			http.SetCookie(w, &http.Cookie{
				Name:     "jssid",
				Value:    "fixture-session",
				Path:     "/",
				Secure:   true,
				HttpOnly: true,
				SameSite: http.SameSiteStrictMode,
			})
			w.WriteHeader(http.StatusOK)
		},
		"POST /api/v1/search": func(w http.ResponseWriter, r *http.Request) {
			cookie, err := r.Cookie("jssid")
			if err == nil &&
				cookie.Value == "fixture-session" &&
				r.Header.Get("x-apple-csrf-token") == mockCSRFToken {
				if fixture, ok := searchFixture(r); ok {
					mockhttp.WriteJSON(w, http.StatusOK, fixture)
					return
				}
			}
			mockhttp.WriteJSON(w, 436, td("job_detail_not_found_rsp.json"))
		},
		"GET /api/v1/refData/teamsofinterest": mockhttp.JSON(td("teams_rsp.json")),
		"GET /api/v1/jobDetails/{jobId}": func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("locale") != "en-us" || r.PathValue("jobId") == MockNotFoundJobID {
				mockhttp.WriteJSON(w, http.StatusNotFound, td("job_detail_not_found_rsp.json"))
				return
			}
			mockhttp.WriteJSON(w, http.StatusOK, td("job_detail_rsp.json"))
		},
	})
}

type mockSearchFilters struct {
	Locations  []string
	Keywords   []string
	Products   []string
	Languages  []string
	HomeOffice *bool
	Teams      []struct{ Team, SubTeam string }
}

func searchFixture(r *http.Request) ([]byte, bool) {
	var req struct {
		Query   string
		Locale  string
		Sort    string
		Format  struct{ LongDate, MediumDate string }
		Filters mockSearchFilters
		Page    int
	}
	err := json.NewDecoder(r.Body).Decode(&req)
	if err != nil ||
		req.Locale != "en-us" ||
		req.Format.LongDate != "MMMM D, YYYY" ||
		req.Format.MediumDate != "MMM D, YYYY" ||
		len(req.Filters.Locations) < 1 {
		return nil, false
	}
	for _, c := range []struct {
		q    string
		s    string
		p    int
		f    mockSearchFilters
		file string
	}{
		{"software engineer", "relevance", 1, mockSearchFilters{Locations: []string{"postLocation-TWN"}}, "jobs_rsp.json"},
		// The exact filter set captured in testdata/jobs_filtered_req.hurl; the
		// mock search endpoint only serves the filtered fixture for a
		// byte-identical filter payload.
		{"engineer", "newest", 2, mockSearchFilters{
			Locations: []string{"postLocation-USA"},
			Keywords:  []string{"camera"},
			Teams:     []struct{ Team, SubTeam string }{{Team: "teamsAndSubTeams-HRDWR", SubTeam: "subTeam-CAM"}},
			Products:  []string{"productsAndServices-IPHN"},
			Languages: []string{"language-en_US"},
		}, "jobs_filtered_rsp.json"},
		// A request combining more than one location ID at different
		// granularities (state and city), reusing the jobs_rsp.json fixture
		// since only the request plumbing is under test.
		{"distributed engineer", "relevance", 1, mockSearchFilters{
			Locations: []string{"postLocation-TPEI", "postLocation-NTC9"},
		}, "jobs_rsp.json"},
	} {
		if req.Query == c.q && req.Sort == c.s && req.Page == c.p && reflect.DeepEqual(req.Filters, c.f) {
			return td(c.file), true
		}
	}
	return nil, false
}
