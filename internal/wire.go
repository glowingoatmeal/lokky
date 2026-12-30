// Package internal holds the JSON types used by client and server.
package internal

import (
	"net/http"

	"github.com/glowingoatmeal/lokky"
)

// KeysPath is the URL prefix for keys.
const KeysPath = "/v1/keys/"

// Error codes used in [Error].
const (
	CodeNoKey      = "no_key"
	CodeVersion    = "version_mismatch"
	CodeMaybe      = "maybe"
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
}

// GetResponse is the response to GET.
type GetResponse struct {
	Value   string        `json:"value"`
	Version lokky.Version `json:"version"`
}

// PutRequest is the body of PUT.
type PutRequest struct {
	Value   string        `json:"value"`
	Version lokky.Version `json:"version"`
}

// PutResponse is the response to PUT.
type PutResponse struct {
	Version lokky.Version `json:"version"`
}

// Error is the body of an error response.
type Error struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}
