package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// apiBase is the NINA API (documented at https://nina.api.bund.dev).
	apiBase = "https://warnung.bund.de/api31"
	// requestTimeout bounds every call, on top of the deadline of its context.
	requestTimeout = 20 * time.Second
	// maxResponse caps what is read of an answer.
	maxResponse = 4 << 20
	userAgent   = "HSP-NINA/0.1.0 (HomeSphere plugin)"
)

var (
	errInvalidReply = errors.New("invalid reply from NINA")
	errTooLarge     = errors.New("reply from NINA is larger than 4 MiB")
	// validID restricts warning IDs used in a URL path.
	validID = regexp.MustCompile(`^[A-Za-z0-9._:@-]{1,200}$`)
)

// statusError is an unexpected HTTP status. It carries the number only: a
// response body can hold anything and is never kept.
type statusError struct{ code int }

func (e *statusError) Error() string { return "NINA answered with HTTP " + strconv.Itoa(e.code) }

// client talks to the NINA API (public, no authentication).
type client struct {
	base string // without trailing slash
	http *http.Client
}

func newClient(base string) *client {
	return &client{base: strings.TrimRight(base, "/"), http: &http.Client{
		Timeout: requestTimeout,
		// Redirects stay on the same host (and scheme); anything else is
		// not followed and ends up as an unexpected status.
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > 3 || req.URL.Host != via[0].URL.Host || req.URL.Scheme != via[0].URL.Scheme {
				return http.ErrUseLastResponse
			}
			return nil
		},
	}}
}

// validators are the cache validators of an answer.
type validators struct{ etag, lastModified string }

func (v validators) zero() bool { return v.etag == "" && v.lastModified == "" }

// get fetches path and decodes the JSON answer into out. With a non-zero
// since it sends the conditional headers; notModified reports a 304.
func (c *client) get(ctx context.Context, path string, since validators, out any) (v validators, notModified bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/"+path, nil)
	if err != nil {
		return v, false, errors.New("invalid request URL")
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", userAgent)
	if since.etag != "" {
		req.Header.Set("If-None-Match", since.etag)
	}
	if since.lastModified != "" {
		req.Header.Set("If-Modified-Since", since.lastModified)
	}
	resp, err := c.http.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return v, false, fmt.Errorf("request to NINA failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotModified && !since.zero() {
		return since, true, nil
	}
	if resp.StatusCode >= 300 {
		return v, false, &statusError{resp.StatusCode}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxResponse+1))
	if err != nil {
		return v, false, fmt.Errorf("reading the reply from NINA failed: %w", err)
	}
	if len(data) > maxResponse {
		return v, false, errTooLarge
	}
	if err := json.Unmarshal(data, out); err != nil {
		return v, false, errInvalidReply
	}
	return validators{etag: resp.Header.Get("ETag"), lastModified: resp.Header.Get("Last-Modified")}, false, nil
}

// dashItem is one entry of /dashboard/{ARS}.json (fields as in the OpenAPI
// description of bund.dev; start and expires appear in newer answers).
type dashItem struct {
	ID      string `json:"id"`
	Payload struct {
		Hash string `json:"hash"`
		Data struct {
			Headline string `json:"headline"`
			Provider string `json:"provider"`
			Severity string `json:"severity"`
			MsgType  string `json:"msgType"`
		} `json:"data"`
	} `json:"payload"`
	I18nTitle map[string]any `json:"i18nTitle"`
	Sent      string         `json:"sent"`
	Start     string         `json:"start"`
	Expires   string         `json:"expires"`
}

// dashboard returns the active warnings of a (normalised) ARS. A null answer
// is an invalid reply; an empty list is "no warnings".
func (c *client) dashboard(ctx context.Context, ars string, since validators) ([]dashItem, validators, bool, error) {
	var out []dashItem
	v, nm, err := c.get(ctx, "dashboard/"+url.PathEscape(ars)+".json", since, &out)
	if err == nil && !nm && out == nil {
		return nil, v, false, errInvalidReply
	}
	return out, v, nm, err
}

type kv struct {
	ValueName string `json:"valueName"`
	Value     string `json:"value"`
}

// detail is /warnings/{id}.json (CAP-like).
type detail struct {
	Identifier string `json:"identifier"`
	Sender     string `json:"sender"`
	Sent       string `json:"sent"`
	MsgType    string `json:"msgType"`
	Info       []struct {
		Event       string `json:"event"`
		Urgency     string `json:"urgency"`
		Severity    string `json:"severity"`
		Certainty   string `json:"certainty"`
		Effective   string `json:"effective"`
		Onset       string `json:"onset"`
		Expires     string `json:"expires"`
		SenderName  string `json:"senderName"`
		Headline    string `json:"headline"`
		Description string `json:"description"`
		Instruction string `json:"instruction"`
		Parameter   []kv   `json:"parameter"`
	} `json:"info"`
}

// detail fetches one warning.
func (c *client) detail(ctx context.Context, id string) (detail, error) {
	var d detail
	if !validID.MatchString(id) {
		return d, errors.New("warning ID has an unexpected form")
	}
	_, _, err := c.get(ctx, "warnings/"+url.PathEscape(id)+".json", validators{}, &d)
	return d, err
}
