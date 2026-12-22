package job104

import (
	"crypto/tls"
	"crypto/x509"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowserTransportSetsFetchHeaders(t *testing.T) {
	var got http.Header
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got = r.Header.Clone()
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	client := &http.Client{Transport: BrowserTransport{Base: srv.Client().Transport}}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)

	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Contains(t, got.Get("User-Agent"), "Chrome/")
	assert.Equal(t, "application/json, text/plain, */*", got.Get("Accept"))
	assert.Equal(t, "https://www.104.com.tw/", got.Get("Referer"))
	assert.Equal(t, "empty", got.Get("Sec-Fetch-Dest"))
	assert.Equal(t, "cors", got.Get("Sec-Fetch-Mode"))
	assert.Equal(t, "same-origin", got.Get("Sec-Fetch-Site"))
}

// isGREASE reports whether v is an RFC 8701 GREASE value. Chrome puts one
// in every ClientHello; crypto/tls never does.
func isGREASE(v uint16) bool { return v&0x0f0f == 0x0a0a && v>>8 == v&0xff }

func newTLSServer(t *testing.T, enableHTTP2 bool, hello *tls.ClientHelloInfo) (*httptest.Server, *http.Client) {
	t.Helper()
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	srv.EnableHTTP2 = enableHTTP2
	srv.TLS = &tls.Config{GetConfigForClient: func(chi *tls.ClientHelloInfo) (*tls.Config, error) {
		if hello != nil {
			*hello = *chi
		}
		return nil, nil //nolint:nilnil // a nil Config tells crypto/tls to keep the server's own
	}}
	srv.StartTLS()
	t.Cleanup(srv.Close)

	roots := x509.NewCertPool()
	roots.AddCert(srv.Certificate())
	return srv, &http.Client{Transport: newBrowserTLSTransport(roots)}
}

func TestBrowserTLSTransportSendsBrowserClientHello(t *testing.T) {
	var hello tls.ClientHelloInfo
	srv, client := newTLSServer(t, false, &hello)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()

	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "HTTP/1.1", resp.Proto)
	assert.True(t, slices.ContainsFunc(hello.CipherSuites, isGREASE), "ClientHello has no GREASE cipher suite, so it is not Chrome's: %#04x", hello.CipherSuites)
}

func TestBrowserTLSTransportRejectsH2(t *testing.T) {
	srv, client := newTLSServer(t, true, nil)

	req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL, nil)
	require.NoError(t, err)
	resp, err := client.Do(req)
	if resp != nil {
		resp.Body.Close()
	}

	require.Error(t, err)
	assert.Contains(t, err.Error(), "negotiated h2")
}
