package mynavi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/PuerkitoBio/goquery"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientAndParse(t *testing.T) {
	srv := NewMockServer()
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, srv.Client())

	got, err := c.Jobs(t.Context(), &JobsRequest{Keywords: "Python"})
	require.NoError(t, err)
	assert.Equal(t, 2111, got.Total)
	require.Len(t, got.Jobs, 50)
	assert.Equal(t, Job{
		ID: "348855-1-29-1", Title: "【ITエンジニア】還元率80%超！フルリモOK☆初年度年収420万円～",
		Company: "ウィンヴォルブ株式会社", CatchCopy: "《上場企業グループ》★還元率80％★残業月5h以下★年休130日～",
		EmploymentStatus: "正社員",
		Conditions:       []string{"職種・業種未経験OK", "転勤なし", "学歴不問", "完全週休2日制", "第二新卒歓迎", "リモートワーク可"},
		Description:      "【収入・働き方・ポジションなど、希望にマッチした案件をご紹介】システム開発・インフラ構築など豊富な案件あり！《将来のキャリアパスも選べる》",
		Target:           "【フルリモート可／全国募集】実務未経験でもOK◎「エンジニア経験」または「プログラミングのスキル」がある方★学歴不問・第二新卒歓迎！",
		Location:         "【フルリモートOK！／転勤なし】 ★東京・大阪・札幌・名古屋・福岡 ※希望を考慮し決定いたします。…",
		Salary:           "◆月給35万円〜110万円＜入社時から年収200万円UP実現多数！前職給与を100％保証！還元率8…",
		FirstYearIncome:  "420万円～1000万円", UpdatedDate: "2026/07/15", EndDate: "2026/07/30",
	}, got.Jobs[0])

	zero, err := c.Jobs(t.Context(), &JobsRequest{Keywords: "zzzqqqxyzabc"})
	require.NoError(t, err)
	assert.Zero(t, zero.Total)
	assert.Empty(t, zero.Jobs)

	det, err := c.JobDetail(t.Context(), "348855-1-29-1")
	require.NoError(t, err)
	assert.Equal(t, "348855-1-29-1", det.ID)
	assert.Equal(t, "https://tenshoku.mynavi.jp/jobinfo-348855-1-29-1/", det.URL)
	assert.Equal(t, "ITエンジニア／システムエンジニア（アプリ設計／WEB・オープン・モバイル系）", det.Title)
	assert.Equal(t, "ウィンヴォルブ株式会社", det.Company)
	assert.Equal(t, "https://winvolve.co.jp/", det.CompanyURL)
	assert.Equal(t, "FULL_TIME", det.EmploymentType)
	assert.Equal(t, "ソフトウェア・情報処理／インターネット関連／サービス（その他）／専門コンサルタント", det.Industry)
	assert.Equal(t, "システムエンジニア（アプリ設計／WEB・オープン・モバイル系）", det.OccupationalCategory)
	assert.Equal(t, "2026-07-03", det.DatePosted)
	assert.Equal(t, "2026-07-30", det.ValidThrough)
	require.Len(t, det.Locations, 47)
	assert.Equal(t, Location{Region: "北海道", Locality: "札幌市"}, det.Locations[0])
	assert.Equal(t, Location{Region: "青森県"}, det.Locations[1])
	assert.Equal(t, "JPY", det.SalaryCurrency)
	assert.Equal(t, "4200000", det.SalaryMin)
	assert.Equal(t, "10000000", det.SalaryMax)
	assert.Equal(t, "YEAR", det.SalaryUnit)
	assert.Contains(t, det.Description, "この求人のポイント")
	assert.NotContains(t, det.Description, "<br>")
	assert.NotContains(t, det.Description, "&lt;br&gt;")
	assert.Contains(t, det.ExperienceRequirements, "エンジニア経験者")
	assert.Contains(t, det.WorkHours, "9:00～18:00")
	assert.Contains(t, det.JobBenefits, "健康診断")
	_, err = c.JobDetail(t.Context(), MockNotFoundJobID)
	assert.ErrorContains(t, err, "404")

	c2 := NewClient("https://tenshoku.mynavi.jp", http.DefaultClient)
	for _, tc := range []struct {
		req     JobsRequest
		wantErr string
	}{{JobsRequest{MinSalary: 720}, "720"}, {JobsRequest{Keywords: "TCP/IP"}, "TCP/IP"}, {JobsRequest{Page: -1}, "1-based"}} {
		_, err := c2.Jobs(t.Context(), &tc.req)
		assert.ErrorContains(t, err, tc.wantErr)
	}
	for _, id := range []string{"", "abc", "123", "123-4-5", "1-2-3-4-5", "../etc"} {
		_, err := c2.JobDetail(t.Context(), id)
		assert.Error(t, err)
	}
	for _, tc := range []struct {
		req  JobsRequest
		want string
	}{
		{JobsRequest{}, "https://tenshoku.mynavi.jp/list/"},
		{JobsRequest{Keywords: "Python"}, "https://tenshoku.mynavi.jp/list/kwPython/"},
		{JobsRequest{Keywords: "Python AWS"}, "https://tenshoku.mynavi.jp/list/kwPython%20AWS/"},
		{JobsRequest{Keywords: "Go言語"}, "https://tenshoku.mynavi.jp/list/kwGo%E8%A8%80%E8%AA%9E/"},
		{JobsRequest{Keywords: "Python", MinSalary: 700, Page: 2}, "https://tenshoku.mynavi.jp/list/min0700/kwPython/pg2/"},
		{JobsRequest{Page: 1}, "https://tenshoku.mynavi.jp/list/"},
	} {
		u, err := c2.jobsURL(&tc.req)
		require.NoError(t, err)
		assert.Equal(t, tc.want, u)
	}

	doc := func(s string) *goquery.Document {
		d, err := goquery.NewDocumentFromReader(strings.NewReader(s))
		require.NoError(t, err)
		return d
	}
	// A page without the result counter is not the search-results template —
	// most notably the unfiltered legacy fallback page the site serves when the
	// URL prefix is malformed — and must error instead of reading as zero hits.
	_, err = parseJobsHTML(doc(`<html><body><p>検索結果一覧</p><div>55549件</div></body></html>`))
	assert.ErrorContains(t, err, "no result counter")
	_, err = parseJobsHTML(doc(`<html><body><p class="result__num"><em>N/A</em></p></body></html>`))
	assert.ErrorContains(t, err, "not a number")
	_, err = parseJobDetailHTML(doc(`<html><body><h1>404</h1></body></html>`), "1-1-1-1")
	assert.ErrorContains(t, err, "no JobPosting JSON-LD")

	// jobLocation may be a bare object for a single location (schema.org permits
	// both shapes), and bare-number salary values must parse too.
	d1, err := parseJobDetailHTML(doc(`<html><head><script type="application/ld+json">{"@type":"JobPosting","title":"t","jobLocation":{"@type":"Place","address":{"@type":"PostalAddress","addressRegion":"東京都"}},"baseSalary":{"@type":"MonetaryAmount","currency":"JPY","value":{"@type":"QuantitativeValue","minValue":4000000,"maxValue":8000000,"unitText":"YEAR"}}}</script></head></html>`), "1-1-1-1")
	require.NoError(t, err)
	assert.Equal(t, []Location{{Region: "東京都"}}, d1.Locations)
	assert.Equal(t, "4000000", d1.SalaryMin)
	assert.Equal(t, "8000000", d1.SalaryMax)

	// The detail page carries a BreadcrumbList JSON-LD before/after the
	// JobPosting; selection must go by @type, not position.
	d2, err := parseJobDetailHTML(doc(`<html><head><script type="application/ld+json">{"@type":"BreadcrumbList"}</script><script type="application/ld+json">{"@type":"JobPosting","title":"エンジニア"}</script></head></html>`), "1-1-1-1")
	require.NoError(t, err)
	assert.Equal(t, "エンジニア", d2.Title)

	for _, tc := range []struct{ in, want string }{{"a<br>b", "a\nb"}, {"<p>a</p><p>b</p>", "a\n\nb"}, {"改行&amp;lt;br&amp;gt;あり", "改行\nあり"}, {"plain", "plain"}, {"", ""}} {
		assert.Equal(t, tc.want, htmlToText(tc.in))
	}
}
