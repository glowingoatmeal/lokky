// Package client is the HTTP client and lock.
package client

import (
	"bytes"
	"context"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"math"
	"math/rand/v2"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/glowingoatmeal/lokky"
	"github.com/glowingoatmeal/lokky/internal"
)

const (
	defaultAttemptTimeout = 5 * time.Second
	minBackoff            = 20 * time.Millisecond
	maxBackoff            = 2 * time.Second
	maxIdleConns          = 100
)

// Client is a [lokky.KV] that calls a lokky server. It is safe for concurrent use.
//
// It retries network errors and 5xx responses until ctx ends.
// Use a context with a deadline.
type Client struct {
	baseURL string
	http    *http.Client
}

var _ lokky.KV = (*Client)(nil)

// Option configures a [Client].
type Option func(*Client)

// WithHTTPClient sets the HTTP client. hc.Timeout applies to each attempt.
// The default timeout is 5 seconds.
func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) { c.http = hc }
}

// New returns a Client for baseURL, for example "http://localhost:7070".
func New(baseURL string, opts ...Option) (*Client, error) {
	u, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("lokky: parse base URL: %w", err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("lokky: base URL %q must look like http://host:port", baseURL)
	}
	c := &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		http:    defaultHTTPClient(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c, nil
}

// defaultHTTPClient raises the idle connection limit. The net/http default is 2
// per host.
func defaultHTTPClient() *http.Client {
	hc := &http.Client{Timeout: defaultAttemptTimeout}
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		t = t.Clone()
		t.MaxIdleConnsPerHost = maxIdleConns
		hc.Transport = t
	}
	return hc
}

// Get implements [lokky.KV].
func (c *Client) Get(ctx context.Context, key string) (string, lokky.Version, error) {
	var resp internal.GetResponse
	if _, err := c.do(ctx, internal.GetPath, internal.GetRequest{Key: key}, &resp); err != nil {
		return "", resp.Version, err
	}
	return resp.Value, resp.Version, nil
}

// Put implements [lokky.KV]. The key and value must be valid UTF-8.
//
// It returns [lokky.ErrMaybe] on a version mismatch after a retry. If ctx ends,
// the server may still apply the write.
func (c *Client) Put(ctx context.Context, key, value string, version lokky.Version) error {
	return c.PutTTL(ctx, key, value, version, 0)
}

// PutTTL implements [lokky.KV]. It rounds ttl up to a millisecond. The maximum
// is 49 days.
func (c *Client) PutTTL(ctx context.Context, key, value string, version lokky.Version, ttl time.Duration) error {
	millis := (ttl + time.Millisecond - 1) / time.Millisecond
	if ttl < 0 || millis > math.MaxUint32 {
		return lokky.ErrInvalidTTL
	}
	req := internal.PutRequest{Key: key, Value: value, Version: version, TTLMillis: uint32(millis)}
	retried, err := c.do(ctx, internal.PutPath, req, nil)
	if retried && errors.Is(err, lokky.ErrVersion) {
		return lokky.ErrMaybe
	}
	return err
}

// do sends a request and retries until ctx ends.
func (c *Client) do(ctx context.Context, path string, in, out any) (retried bool, err error) {
	body, err := json.Marshal(in)
	if err != nil {
		return false, fmt.Errorf("lokky: encode request: %w", err)
	}
	backoff := minBackoff
	for {
		retryable, err := c.attempt(ctx, path, body, out)
		if !retryable {
			return retried, err
		}
		retried = true
		if ctxErr := sleep(ctx, backoff); ctxErr != nil {
			return retried, fmt.Errorf("lokky: %w (last attempt: %w)", ctxErr, err)
		}
		backoff = min(backoff*2, maxBackoff)
	}
}

// attempt sends one request.
func (c *Client) attempt(ctx context.Context, path string, body []byte, out any) (retryable bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(body))
	if err != nil {
		return false, fmt.Errorf("lokky: build request: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return true, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return true, fmt.Errorf("read response: %w", err)
	}
	if resp.StatusCode == http.StatusOK && out == nil {
		if len(data) > 0 {
			return false, errors.New("lokky: unexpected response body, check the base URL")
		}
		return false, nil
	}
	if resp.StatusCode == http.StatusOK {
		if err := json.Unmarshal(data, out); err != nil {
			return false, fmt.Errorf("lokky: decode response: %w", err)
		}
		return false, nil
	}
	if resp.StatusCode >= 500 {
		return true, fmt.Errorf("server returned %s", resp.Status)
	}

	// Use the code, not the status. A wrong base URL also returns 404.
	var e internal.Error
	_ = json.Unmarshal(data, &e)
	for _, we := range internal.Errors {
		if e.Code == we.Code {
			if get, ok := out.(*internal.GetResponse); ok {
				get.Version = e.Version
			}
			return false, we.Err
		}
	}
	return false, fmt.Errorf("lokky: server returned %s: %s", resp.Status, e.Message)
}

// sleep waits a random time between d/2 and d.
func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d/2 + rand.N(d/2+1))
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
