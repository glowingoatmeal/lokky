// Package internal holds the JSON types used by client and server.
package internal

import (
	"net/http"

	"github.com/glowingoatmeal/lokky"
)

// URL paths.
const (
	GetPath = "/v1/get"
	PutPath = "/v1/put"
)

// Error codes used in [Error].
const (
	CodeNoKey      = "no_key"
	CodeVersion    = "version_mismatch"
	CodeMaybe      = "maybe"
	CodeInvalidKey = "invalid_key"
	CodeBadRequest = "bad_request"
	CodeTooLarge   = "too_large"
	CodeInternal   = "internal"
)

// Errors maps errors to HTTP statuses and codes.
var Errors = []struct {
	Err    error
	Status int
	Code   string
}{
	{lokky.ErrNoKey, http.StatusNotFound, CodeNoKey},
	{lokky.ErrVersion, http.StatusConflict, CodeVersion},
	{lokky.ErrMaybe, http.StatusConflict, CodeMaybe},
	{lokky.ErrInvalidKey, http.StatusBadRequest, CodeInvalidKey},
}

// GetRequest is the body of a get request.
type GetRequest struct {
	Key string `json:"key"`
}

// GetResponse is the response to a get request.
type GetResponse struct {
	Value   string        `json:"value"`
	Version lokky.Version `json:"version"`
}

// PutRequest is the body of a put request.
type PutRequest struct {
	Key       string        `json:"key"`
	Value     string        `json:"value"`
	Version   lokky.Version `json:"version,omitzero"`
	TTLMillis uint32        `json:"ttl_ms,omitzero"` // 0 means no limit
}

// Error is the body of an error response.
type Error struct {
	Code    string        `json:"code"`
	Message string        `json:"message"`
	Version lokky.Version `json:"version,omitzero"` // set for CodeNoKey in a get
}
