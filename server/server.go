// Package server is the HTTP server and in-memory store.
package server

import (
	"encoding/json/v2"
	"errors"
	"net/http"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/internal"
)

const maxBodyBytes = 1 << 20

// NewHandler serves kv over HTTP:
//
//	GET /v1/keys/{key}
//	PUT /v1/keys/{key}   {"value": "...", "version": 0}
//
// There is no authentication.
func NewHandler(kv lokky.KV) http.Handler {
	h := &handler{kv: kv}
	mux := http.NewServeMux()
	// {key} does not match the key "/", {key...} does.
	mux.HandleFunc("GET "+internal.KeysPath+"{key...}", h.get)
	mux.HandleFunc("PUT "+internal.KeysPath+"{key...}", h.put)
	return mux
}

type handler struct{ kv lokky.KV }

func (h *handler) get(w http.ResponseWriter, r *http.Request) {
	value, version, err := h.kv.Get(r.Context(), r.PathValue("key"))
	if err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, internal.GetResponse{Value: value, Version: version})
}

func (h *handler) put(w http.ResponseWriter, r *http.Request) {
	var req internal.PutRequest
	body := http.MaxBytesReader(w, r.Body, maxBodyBytes)
	if err := json.UnmarshalRead(body, &req, json.RejectUnknownMembers(true)); err != nil {
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			writeJSON(w, http.StatusRequestEntityTooLarge, internal.Error{Code: internal.CodeTooLarge, Message: "request body is too large"})
			return
		}
		writeJSON(w, http.StatusBadRequest, internal.Error{Code: internal.CodeBadRequest, Message: "invalid JSON body: " + err.Error()})
		return
	}
	if err := h.kv.Put(r.Context(), r.PathValue("key"), req.Value, req.Version); err != nil {
		writeError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, internal.PutResponse{Version: req.Version + 1})
}

func writeError(w http.ResponseWriter, err error) {
	status, code := http.StatusInternalServerError, internal.CodeInternal
	if errors.Is(err, lokky.ErrInvalidKey) {
		status, code = http.StatusBadRequest, internal.CodeBadRequest
	}
	for _, we := range internal.Errors {
		if errors.Is(err, we.Err) {
			status, code = we.Status, we.Code
			break
		}
	}
	writeJSON(w, status, internal.Error{Code: code, Message: err.Error()})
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
