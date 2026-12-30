package bundle

import (
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestPreviewRoutes(t *testing.T) {
	project, err := FromFS("Docs", fstest.MapFS{
		"index.html":               {Data: []byte("home")},
		"guide/index.html":         {Data: []byte("guide")},
		"guide/part #1/index.html": {Data: []byte("part")},
		"app.mjs":                  {Data: []byte("script")},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		method, url, accept string
		spa                 bool
		status              int
		body                string
	}{
		{"GET", "/", "", false, 200, "home"},
		{"HEAD", "/", "", false, 200, ""},
		{"GET", "/guide/?p=1", "", true, 200, "guide"},
		{"GET", "/app.mjs", "text/html", true, 200, "script"},
		{"GET", "/user/42", "text/html", false, 404, ""},
		{"GET", "/user/42", "text/html", true, 200, "home"},
		{"GET", "/user/42", "application/json", true, 404, ""},
		{"GET", "/missing.js", "text/html", true, 404, ""},
		{"GET", "/a/../guide", "text/html", true, 404, ""},
		{"POST", "/", "", false, 405, ""},
	} {
		req := httptest.NewRequest(tc.method, tc.url, nil)
		req.Header.Set("Accept", tc.accept)
		w := httptest.NewRecorder()
		project.SPA = tc.spa
		project.ServeHTTP(w, req)
		if w.Code != tc.status || (tc.status == 200 && w.Body.String() != tc.body) {
			t.Errorf("%+v: got %d %q", tc, w.Code, w.Body.String())
		}
	}
	req := httptest.NewRequest("GET", "/guide/part%20%231?mode=docs", nil)
	w := httptest.NewRecorder()
	project.ServeHTTP(w, req)
	if w.Code != 307 || w.Header().Get("Location") != "/guide/part%20%231/?mode=docs" {
		t.Errorf("incorrect directory redirect: %d %v", w.Code, w.Header())
	}
	req = httptest.NewRequest("GET", "/app.mjs", nil)
	req.Header.Set("Range", "bytes=1-3")
	w = httptest.NewRecorder()
	project.ServeHTTP(w, req)
	if w.Code != 206 || w.Body.String() != "cri" || w.Header().Get("Content-Type") != "text/javascript; charset=utf-8" {
		t.Errorf("incorrect module response: %d %v %q", w.Code, w.Header(), w.Body.String())
	}
}
