// Package mockhttp provides small [http.HandlerFunc] builders and server
// constructors for the providers' NewMockServer fixtures, so tests replay
// captured responses without reaching the real services.
package mockhttp

import (
	"net/http"
	"net/http/httptest"
)

// Write sends code and data as the response. An empty contentType leaves the
// Content-Type header unset.
func Write(w http.ResponseWriter, code int, contentType string, data []byte) {
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.WriteHeader(code)
	_, _ = w.Write(data)
}

// WriteJSON writes data as application/json.
func WriteJSON(w http.ResponseWriter, code int, data []byte) {
	Write(w, code, "application/json", data)
}

// WriteJSONUTF8 writes data as application/json with an explicit UTF-8 charset.
func WriteJSONUTF8(w http.ResponseWriter, code int, data []byte) {
	Write(w, code, "application/json; charset=utf-8", data)
}

// WriteHTML writes data as text/html with a UTF-8 charset.
func WriteHTML(w http.ResponseWriter, code int, data []byte) {
	Write(w, code, "text/html; charset=utf-8", data)
}

// Static returns a handler that always answers 200 with data as contentType.
func Static(contentType string, data []byte) http.HandlerFunc {
	return StaticStatus(http.StatusOK, contentType, data)
}

// StaticStatus is [Static] with an explicit status code.
func StaticStatus(code int, contentType string, data []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		Write(w, code, contentType, data)
	}
}

// JSON answers 200 with data as application/json.
func JSON(data []byte) http.HandlerFunc { return Static("application/json", data) }

// JSONUTF8 answers 200 with data as application/json with a UTF-8 charset.
func JSONUTF8(data []byte) http.HandlerFunc {
	return Static("application/json; charset=utf-8", data)
}

// HTML answers 200 with data as text/html with a UTF-8 charset.
func HTML(data []byte) http.HandlerFunc { return Static("text/html; charset=utf-8", data) }

// Text answers 200 with data as text/plain with a UTF-8 charset.
func Text(data []byte) http.HandlerFunc { return Static("text/plain; charset=utf-8", data) }

// XML answers 200 with data as application/xml.
func XML(data []byte) http.HandlerFunc { return Static("application/xml", data) }

// JSONStatus is [JSON] with an explicit status code.
func JSONStatus(code int, data []byte) http.HandlerFunc {
	return StaticStatus(code, "application/json", data)
}

// JSONUTF8Status is [JSONUTF8] with an explicit status code.
func JSONUTF8Status(code int, data []byte) http.HandlerFunc {
	return StaticStatus(code, "application/json; charset=utf-8", data)
}

// HTMLStatus is [HTML] with an explicit status code.
func HTMLStatus(code int, data []byte) http.HandlerFunc {
	return StaticStatus(code, "text/html; charset=utf-8", data)
}

// TextStatus is [Text] with an explicit status code.
func TextStatus(code int, data []byte) http.HandlerFunc {
	return StaticStatus(code, "text/plain; charset=utf-8", data)
}

// Status returns a handler that answers code with an empty body.
func Status(code int) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(code) }
}

// Redirect returns a handler that redirects every request to url with code.
func Redirect(url string, code int) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, url, code) }
}

// QuerySwitch dispatches on the value of the URL query parameter param: the
// handler in cases whose key equals that value, else fallback. A missing
// parameter reads as the empty string, so a "" case matches it.
func QuerySwitch(param string, cases map[string]http.HandlerFunc, fallback http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if h, ok := cases[r.URL.Query().Get(param)]; ok {
			h(w, r)
			return
		}
		fallback(w, r)
	}
}

func mux(routes map[string]http.HandlerFunc) *http.ServeMux {
	m := http.NewServeMux()
	for p, h := range routes {
		m.HandleFunc(p, h)
	}
	return m
}

// Server starts an httptest server serving routes. Keys are
// [http.ServeMux] patterns (method and wildcards allowed). The caller owns
// the server and must Close it.
func Server(routes map[string]http.HandlerFunc) *httptest.Server {
	return httptest.NewServer(mux(routes))
}

// TLSServer is [Server] over TLS; use the server's Client for requests.
func TLSServer(routes map[string]http.HandlerFunc) *httptest.Server {
	return httptest.NewTLSServer(mux(routes))
}
