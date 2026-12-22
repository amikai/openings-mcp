package job104

import (
	"context"
	"crypto/x509"
	"fmt"
	"net"
	"net/http"

	utls "github.com/refraction-networking/utls"
)

// BrowserTransport adds the headers 104's edge (Cloudflare) requires to see
// on every request, or it returns an HTML challenge page instead of JSON.
// Wrap it around an *http.Client and pass that to NewClient via WithClient.
//
// A nil Base sends requests with a Chrome TLS handshake (see
// newBrowserTLSTransport): the edge also 403s Go's own ClientHello on
// keep-alive connections, even with every header below in place.
type BrowserTransport struct {
	Base http.RoundTripper
}

func (t BrowserTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	req = req.Clone(req.Context())
	req.Header.Set("User-Agent", "Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/124.0.0.0 Safari/537.36")
	req.Header.Set("Accept", "application/json, text/plain, */*")
	req.Header.Set("Accept-Language", "zh-TW,zh;q=0.9,en-US;q=0.8,en;q=0.7")
	// A same-origin Referer and Fetch Metadata headers are required —
	// 104's edge 403s otherwise; a generic Referer (not the exact source
	// page) is accepted for every path.
	req.Header.Set("Referer", "https://www.104.com.tw/")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	base := t.Base
	if base == nil {
		base = browserTLSTransport
	}
	return base.RoundTrip(req)
}

var browserTLSTransport = newBrowserTLSTransport(nil)

// newBrowserTLSTransport returns an http.Transport whose TLS handshake is
// Chrome's ClientHello (via utls) rather than crypto/tls's. rootCAs nil
// means the system roots.
//
// It speaks HTTP/1.1 only: http.Transport can't run HTTP/2 over a non-
// crypto/tls conn, and 104 negotiates http/1.1 even when Chrome offers h2.
// If that ever changes, the dial fails loudly instead of garbling the
// connection.
func newBrowserTLSTransport(rootCAs *x509.CertPool) *http.Transport {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.ForceAttemptHTTP2 = false
	tr.DialTLSContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			return nil, fmt.Errorf("job104: split %q: %w", addr, err)
		}
		raw, err := (&net.Dialer{}).DialContext(ctx, network, addr)
		if err != nil {
			return nil, fmt.Errorf("job104: dial %s: %w", addr, err)
		}
		conn := utls.UClient(raw, &utls.Config{ServerName: host, RootCAs: rootCAs}, utls.HelloChrome_Auto)
		if err := conn.HandshakeContext(ctx); err != nil {
			raw.Close()
			return nil, fmt.Errorf("job104: browser TLS handshake with %s: %w", addr, err)
		}
		if proto := conn.ConnectionState().NegotiatedProtocol; proto == "h2" {
			conn.Close()
			return nil, fmt.Errorf("job104: %s negotiated h2, but the browser TLS transport speaks HTTP/1.1 only", addr)
		}
		return conn, nil
	}
	return tr
}
