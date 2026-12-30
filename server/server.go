// Package server is the HTTP server.
package server

import (
	"encoding/json/v2"
	"errors"
	"net/http"
	"time"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/internal"
)

const maxBodyBytes = 1 << 20

// NewHandler serves kv over HTTP:
//
//	POST /v1/get   {"key": "..."}
//	POST /v1/put   {"key": "...", "value": "...", "version": "0-1", "ttl_ms": 0}
//
// There is no authentication.
func NewHandler(kv lokky.KV) http.Handler {
	h := &handler{kv: kv}
	mux := http.NewServeMux()
	mux.HandleFunc("POST "+internal.GetPath, h.get)
	mux.HandleFunc("POST "+internal.PutPath, h.put)
	return mux
}

type handler struct{ kv lokky.KV }

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	var req internal.GetRequest
	if !readJSON(w, r, &req) {
		return
	}
	value, version, err := h.kv.Get(r.Context(), req.Key)
	if err != nil {
		writeError(w, err, version)
		return
	}
	writeJSON(w, http.StatusOK, internal.GetResponse{Value: value, Version: version})
}

func (h *handler) put(w http.ResponseWriter, r *http.Request) {
	var req internal.PutRequest
	if !readJSON(w, r, &req) {
		return
	}
	ttl := time.Duration(req.TTLMillis) * time.Millisecond
	if err := h.kv.PutTTL(r.Context(), req.Key, req.Value, req.Version, ttl); err != nil {
		writeError(w, err, lokky.Version{})
		return
	}
	w.WriteHeader(http.StatusOK)
}

// readJSON decodes the body into req. On failure it writes an error and returns
// false.
func readJSON(w http.ResponseWriter, r *http.Request, req any) bool {
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	err := json.UnmarshalRead(body, req, json.RejectUnknownMembers(true))
	if err == nil {
		return true
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		writeJSON(w, http.StatusRequestEntityTooLarge, internal.Error{Code: internal.CodeTooLarge, Message: "request body is too large"})
		return false
	}
	writeJSON(w, http.StatusBadRequest, internal.Error{Code: internal.CodeBadRequest, Message: "invalid JSON body: " + err.Error()})
	return false
}

func writeError(w http.ResponseWriter, err error, version lokky.Version) {
	status, code := http.StatusInternalServerError, internal.CodeInternal
	for _, we := range internal.Errors {
		if errors.Is(err, we.Err) {
			status, code = we.Status, we.Code
			break
		}
	}
	writeJSON(w, status, internal.Error{Code: code, Message: err.Error(), Version: version})
}

func writeJSON(w http.ResponseWriter, status int, body any) {
	// Marshal fails if the value is not valid UTF-8.
	data, err := json.Marshal(body)
	if err != nil {
		http.Error(w, "cannot encode response", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(data)
}
