package server

import (
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHandlerWireFormat(t *testing.T) {
	h := NewHandler(NewStore())
	for _, tc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"GET", "/v1/keys/k", "", 404, `"code":"no_key"`},
		{"PUT", "/v1/keys/k", `{"value":"v","version":0}`, 200, `{"version":1}`},
		{"GET", "/v1/keys/k", "", 200, `{"value":"v","version":1}`},
		{"PUT", "/v1/keys/k", `{"value":"v","version":7}`, 409, `"code":"version_mismatch"`},
		{"PUT", "/v1/keys/k", `{"valeu":"v"}`, 400, `"code":"bad_request"`},
		{"PUT", "/v1/keys/k", `{"value":"a","value":"b"}`, 400, `"code":"bad_request"`},
		{"PUT", "/v1/keys/k", `nope`, 400, `"code":"bad_request"`},
		{"PUT", "/v1/keys/k", `{"value":"` + strings.Repeat("x", maxBodyBytes) + `"}`, 413, `"code":"too_large"`},
		{"GET", "/v1/keys/", "", 400, `"code":"bad_request"`},
		{"DELETE", "/v1/keys/k", "", 405, ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) {
			t.Errorf("%s %s = %d %s; want %d containing %s", tc.method, tc.path, w.Code, w.Body, tc.status, tc.want)
		}
	}
}
