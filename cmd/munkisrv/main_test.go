package main

import (
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"testing/fstest"

	"github.com/aws/aws-sdk-go-v2/feature/cloudfront/sign"
	"github.com/go-chi/chi/v5"

	"github.com/stripe/munkisrv/munkirepo"
)

func newTestRouter(t *testing.T) *chi.Mux {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate key: %v", err)
	}
	signer := sign.NewURLSigner("KTEST", key)

	repo := fstest.MapFS{
		"catalogs/all":           {Data: []byte("catalog")},
		"manifests/site_default": {Data: []byte("manifest")},
	}
	etags, err := munkirepo.ETags(repo)
	if err != nil {
		t.Fatalf("ETags: %v", err)
	}

	r := chi.NewRouter()
	r.Get("/repo/*", munkiRepoFunc(repo, etags))
	r.Get("/repo/pkgs/*", munkiPkgFunc("https://cdn.example.com", signer))
	r.Head("/repo/pkgs/*", munkiPkgFunc("https://cdn.example.com", signer))
	return r
}

func do(r http.Handler, method, target string, header http.Header) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for k, v := range header {
		req.Header[k] = v
	}
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func TestMunkiPkgRedirect(t *testing.T) {
	r := newTestRouter(t)

	tests := []struct {
		name        string
		target      string
		wantPath    string
		wantEscaped string
	}{
		{"plain", "/repo/pkgs/apps/chrome.dmg", "/repo/pkgs/apps/chrome.dmg", "/repo/pkgs/apps/chrome.dmg"},
		{"space", "/repo/pkgs/apps/Google%20Chrome.pkg", "/repo/pkgs/apps/Google Chrome.pkg", "/repo/pkgs/apps/Google%20Chrome.pkg"},
		{"plus", "/repo/pkgs/apps/Notepad%2B%2B.pkg", "/repo/pkgs/apps/Notepad++.pkg", "/repo/pkgs/apps/Notepad++.pkg"},
		{"parens", "/repo/pkgs/apps/Foo%20%28x%29.pkg", "/repo/pkgs/apps/Foo (x).pkg", "/repo/pkgs/apps/Foo%20%28x%29.pkg"},
		{"percent", "/repo/pkgs/apps/100%25.pkg", "/repo/pkgs/apps/100%.pkg", "/repo/pkgs/apps/100%25.pkg"},
		{"double dot in name", "/repo/pkgs/apps/foo..bar.pkg", "/repo/pkgs/apps/foo..bar.pkg", "/repo/pkgs/apps/foo..bar.pkg"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := do(r, http.MethodGet, tt.target, nil)
			if w.Code != http.StatusTemporaryRedirect {
				t.Fatalf("status = %d, want %d; body: %s", w.Code, http.StatusTemporaryRedirect, w.Body)
			}
			loc, err := url.Parse(w.Header().Get("Location"))
			if err != nil {
				t.Fatalf("parse Location: %v", err)
			}
			if loc.Host != "cdn.example.com" {
				t.Errorf("host = %q, want cdn.example.com", loc.Host)
			}
			if loc.Path != tt.wantPath {
				t.Errorf("path = %q, want %q", loc.Path, tt.wantPath)
			}
			if got := loc.EscapedPath(); got != tt.wantEscaped {
				t.Errorf("escaped path = %q, want %q", got, tt.wantEscaped)
			}
			q := loc.Query()
			for _, p := range []string{"Expires", "Signature", "Key-Pair-Id"} {
				if q.Get(p) == "" {
					t.Errorf("signed URL missing %s", p)
				}
			}
		})
	}
}

func TestMunkiPkgRejectsTraversal(t *testing.T) {
	r := newTestRouter(t)
	for _, target := range []string{
		"/repo/pkgs/apps/%2E%2E/%2E%2E/secret",
		"/repo/pkgs/..%2Fsecret",
	} {
		if w := do(r, http.MethodGet, target, nil); w.Code != http.StatusBadRequest {
			t.Errorf("%s: status = %d, want %d", target, w.Code, http.StatusBadRequest)
		}
	}
}

func TestMunkiRepoETag(t *testing.T) {
	r := newTestRouter(t)

	w := do(r, http.MethodGet, "/repo/catalogs/all", nil)
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", w.Code)
	}
	if w.Body.String() != "catalog" {
		t.Errorf("body = %q, want %q", w.Body, "catalog")
	}
	etag := w.Header().Get("ETag")
	if etag == "" {
		t.Fatal("missing ETag header")
	}

	w = do(r, http.MethodGet, "/repo/catalogs/all", http.Header{"If-None-Match": {etag}})
	if w.Code != http.StatusNotModified {
		t.Errorf("matching If-None-Match: status = %d, want 304", w.Code)
	}
	if w.Body.Len() != 0 {
		t.Errorf("304 response has body %q", w.Body)
	}

	w = do(r, http.MethodGet, "/repo/catalogs/all", http.Header{"If-None-Match": {`"stale"`}})
	if w.Code != http.StatusOK {
		t.Errorf("stale If-None-Match: status = %d, want 200", w.Code)
	}

	w = do(r, http.MethodGet, "/repo/manifests/site_default", nil)
	if got := w.Header().Get("ETag"); got == "" || got == etag {
		t.Errorf("manifest ETag = %q, want a distinct non-empty value", got)
	}
}

func TestMunkiRepoNoDirectoryListing(t *testing.T) {
	r := newTestRouter(t)
	if w := do(r, http.MethodGet, "/repo/catalogs/", nil); w.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", w.Code)
	}
}
