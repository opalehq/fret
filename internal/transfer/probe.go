// Package transfer downloads a file over HTTP: probe, parallel segments, resume, speed limit.
// It knows neither the database nor the queue: the caller provides segment state and reads progress back.
package transfer

import (
	"context"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"path"
	"strconv"
	"strings"
)

// Info describes a remote file.
type Info struct {
	URL          string // final URL, after redirects
	Size         int64  // -1 if unknown
	AcceptRanges bool   // the server accepts partial requests (resume and segments possible)
	Filename     string // name suggested by the server (Content-Disposition) or taken from the URL, not sanitised
	ContentType  string // type announced by the server
	// ETag and LastModified identify the version of the file, to check on resume that it has not
	// changed. ETag is empty when the server gives none, or only a weak one (W/"…") or one without
	// its quotes, which HTTP does not allow in If-Range.
	ETag         string
	LastModified string
}

// Probe asks the server with a "Range: bytes=0-0" request: a 206 answer means ranges are supported
// and gives the size; a 200 answer gives the size without ranges. The body is not read.
// header carries what the server expects (cookie, authorisation…), or nil.
func (c *Client) Probe(ctx context.Context, rawURL string, header http.Header) (Info, error) {
	return c.probe(ctx, rawURL, header, true)
}

// ProbeWhole is Probe for a server that refuses partial requests instead of ignoring them: it asks
// for the whole file and leaves the body unread.
func (c *Client) ProbeWhole(ctx context.Context, rawURL string, header http.Header) (Info, error) {
	return c.probe(ctx, rawURL, header, false)
}

func (c *Client) probe(ctx context.Context, rawURL string, header http.Header, ranged bool) (Info, error) {
	req, err := c.newRequest(ctx, rawURL, header)
	if err != nil {
		return Info{}, err
	}
	if ranged {
		req.Header.Set("Range", "bytes=0-0")
	}

	resp, err := c.http.Do(req)
	if err != nil {
		return Info{}, temporary(fmt.Errorf("connection: %w", err))
	}
	defer drainClose(resp)

	if resp.StatusCode == http.StatusRequestedRangeNotSatisfiable {
		// The first byte does not exist: the file is empty (Google Drive answers so). It is then
		// fetched as a single stream, which an empty file completes at once.
		return Info{URL: resp.Request.URL.String(), Size: 0}, nil
	}
	if err := statusError(resp); err != nil {
		return Info{}, err
	}

	info := Info{URL: resp.Request.URL.String(), Size: -1, ContentType: resp.Header.Get("Content-Type")}
	switch resp.StatusCode {
	case http.StatusPartialContent:
		start, _, total, ok := parseContentRange(resp.Header.Get("Content-Range"))
		if ok && start == 0 && total >= 0 {
			info.AcceptRanges = true
			info.Size = total
		}
	case http.StatusOK:
		info.Size = resp.ContentLength
	default:
		return Info{}, permanent(fmt.Errorf("unexpected server response: %s", resp.Status))
	}
	info.Filename = filenameFrom(resp)
	if etag := strings.TrimSpace(resp.Header.Get("ETag")); strings.HasPrefix(etag, `"`) {
		info.ETag = etag
	}
	info.LastModified = strings.TrimSpace(resp.Header.Get("Last-Modified"))
	return info, nil
}

// Validator returns what identifies this version of the file in an If-Range header: the ETag,
// otherwise Last-Modified, "" when the server gave neither.
func (i Info) Validator() string {
	if i.ETag != "" {
		return i.ETag
	}
	return i.LastModified
}

// statusError classifies HTTP error codes: dead link, definitive refusal or transient problem.
func statusError(resp *http.Response) error {
	code := resp.StatusCode
	switch {
	case code < 400:
		return nil
	case code == http.StatusNotFound || code == http.StatusGone || code == http.StatusUnavailableForLegalReasons:
		return &Error{Kind: KindOffline, Err: fmt.Errorf("the server no longer has the file (%s)", resp.Status)}
	case code == http.StatusTooManyRequests || code == http.StatusRequestTimeout || code >= 500:
		return temporary(fmt.Errorf("the server is unavailable for now (%s)", resp.Status))
	case code == http.StatusRequestedRangeNotSatisfiable:
		return &Error{Kind: KindRange, Err: fmt.Errorf("range refused by the server (%s)", resp.Status)}
	default:
		return &Error{Kind: KindOffline, Err: fmt.Errorf("the server refuses access (%s)", resp.Status)}
	}
}

// parseContentRange reads "bytes 0-0/1234". total is -1 when the server says "*".
func parseContentRange(h string) (start, end, total int64, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(h), "bytes ")
	if !found {
		return 0, 0, 0, false
	}
	rng, size, found := strings.Cut(rest, "/")
	if !found {
		return 0, 0, 0, false
	}
	a, b, found := strings.Cut(rng, "-")
	if !found {
		return 0, 0, 0, false
	}
	var err error
	if start, err = strconv.ParseInt(a, 10, 64); err != nil {
		return 0, 0, 0, false
	}
	if end, err = strconv.ParseInt(b, 10, 64); err != nil || end < start {
		return 0, 0, 0, false
	}
	if size == "*" {
		return start, end, -1, true
	}
	if total, err = strconv.ParseInt(size, 10, 64); err != nil || total <= end {
		return 0, 0, 0, false
	}
	return start, end, total, true
}

// filenameFrom reads Content-Disposition (filename* then filename), otherwise the last URL segment.
func filenameFrom(resp *http.Response) string {
	if cd := resp.Header.Get("Content-Disposition"); cd != "" {
		// mime.ParseMediaType decodes filename* (RFC 5987) and prefers it to filename.
		if _, params, err := mime.ParseMediaType(cd); err == nil && params["filename"] != "" {
			return params["filename"]
		}
	}
	return filenameFromURL(resp.Request.URL)
}

func filenameFromURL(u *url.URL) string {
	name := path.Base(u.Path)
	if name == "/" || name == "." {
		return ""
	}
	return name
}

// FilenameFromURL returns the name suggested by a raw URL (last path segment), or "".
func FilenameFromURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return filenameFromURL(u)
}

// ErrorKind classifies errors to decide what happens next: retry, return to sender…
type ErrorKind int

const (
	KindTemporary ErrorKind = iota // network, 5xx, 429: retry later
	KindOffline                    // 404, 410, 403…: dead link
	KindPermanent                  // inconsistent answer: no point retrying as is
	KindRange                      // the server refuses the requested range: start over without resume
)

// Error is a classified transfer error.
type Error struct {
	Kind ErrorKind
	Err  error
}

func (e *Error) Error() string { return e.Err.Error() }
func (e *Error) Unwrap() error { return e.Err }

func temporary(err error) error { return &Error{Kind: KindTemporary, Err: err} }
func permanent(err error) error { return &Error{Kind: KindPermanent, Err: err} }

// KindOf returns the kind of an error; an unclassified error is considered temporary.
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return KindTemporary
}
