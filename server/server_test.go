package server

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/glowingoatmeal/lokky"
)

func TestHandlerWireFormat(t *testing.T) {
	h := NewHandler(lokky.NewStore())
	for _, tc := range []struct {
		method, path, body string
		status             int
		want               string
	}{
		{"POST", "/v1/get", `{"key":"k"}`, 404, `"code":"no_key"`},
		{"POST", "/v1/put", `{"key":"k","value":"v","version":"0-0"}`, 200, ""},
		{"POST", "/v1/get", `{"key":"k"}`, 200, `{"value":"v","version":"0-1"}`},
		{"POST", "/v1/put", `{"key":"k","value":"v","version":"0-7"}`, 409, `"code":"version_mismatch"`},
		{"POST", "/v1/get", `{}`, 400, `"code":"invalid_key"`},
		{"POST", "/v1/put", `{"value":"v"}`, 400, `"code":"invalid_key"`},
		{"POST", "/v1/put", `{"key":"k","valeu":"v"}`, 400, `"code":"bad_request"`},
		{"POST", "/v1/put", `{"key":"a","key":"b"}`, 400, `"code":"bad_request"`},
		{"POST", "/v1/put", `{"key":"t","value":"v","ttl_ms":1000}`, 200, ""},
		{"POST", "/v1/put", `{"key":"t","value":"v","ttl_ms":-1}`, 400, `"code":"bad_request"`},
		{"POST", "/v1/put", `{"key":"k","value":"v","version":"x"}`, 400, `"code":"bad_request"`},
		{"POST", "/v1/put", `{"key":"k","value":"v","version":1}`, 400, `"code":"bad_request"`},
		{"POST", "/v1/put", `nope`, 400, `"code":"bad_request"`},
		{"POST", "/v1/get", ``, 400, `"code":"bad_request"`},
		{"POST", "/v1/put", `{"value":"` + strings.Repeat("x", maxBodyBytes) + `"}`, 413, `"code":"too_large"`},
		{"GET", "/v1/get", "", 405, ""},
	} {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(tc.method, tc.path, strings.NewReader(tc.body)))
		if w.Code != tc.status || !strings.Contains(w.Body.String(), tc.want) || (tc.status == 200 && tc.want == "" && w.Body.Len() > 0) {
			t.Errorf("%s %s = %d %s; want %d containing %s", tc.method, tc.path, w.Code, w.Body, tc.status, tc.want)
		}
	}
}
