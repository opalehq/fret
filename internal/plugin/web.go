package plugin

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// maxBody bounds how much of API answers and pages is read (no file here, only JSON or HTML).
const maxBody = 4 << 20

// Web is an HTTP client for service APIs: short timeouts, Fret User-Agent.
type Web struct {
	Client    *http.Client
	UserAgent string
}

// NewWeb creates a client with a 30 s timeout per request.
func NewWeb(userAgent string) *Web {
	return &Web{Client: &http.Client{Timeout: 30 * time.Second}, UserAgent: userAgent}
}

// Request describes a call.
type Request struct {
	Method      string
	URL         string
	Bearer      string     // API key, sent as "Authorization: Bearer"
	Form        url.Values // application/x-www-form-urlencoded body
	JSON        any        // JSON body
	Body        []byte     // any other body, of type ContentType
	ContentType string
	Header      http.Header
	Client      *http.Client // specific client (cookies), otherwise the one from Web
	// SkipFile leaves the body unread when the answer is a file rather than a page or JSON
	// (some links answer either a confirmation page or the file itself).
	SkipFile bool
}

// Response is a fully read answer.
type Response struct {
	Status int
	Header http.Header
	Body   []byte
	URL    *url.URL // final URL, after redirects
}

// Do runs the request. Network errors are temporary; the HTTP status is left to the caller.
func (w *Web) Do(ctx context.Context, r Request) (*Response, error) {
	var body io.Reader
	ctype := ""
	switch {
	case r.Form != nil:
		body = strings.NewReader(r.Form.Encode())
		ctype = "application/x-www-form-urlencoded"
	case r.JSON != nil:
		b, err := json.Marshal(r.JSON)
		if err != nil {
			return nil, err
		}
		body = strings.NewReader(string(b))
		ctype = "application/json"
	case r.Body != nil:
		body, ctype = bytes.NewReader(r.Body), r.ContentType
	}
	method := r.Method
	if method == "" {
		method = http.MethodGet
		if body != nil {
			method = http.MethodPost
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, r.URL, body)
	if err != nil {
		return nil, Errorf(ErrPermanent, "invalid request: %v", err)
	}
	for k, vs := range r.Header {
		for _, v := range vs {
			req.Header.Add(k, v)
		}
	}
	if ctype != "" {
		req.Header.Set("Content-Type", ctype)
	}
	if r.Bearer != "" {
		req.Header.Set("Authorization", "Bearer "+r.Bearer)
	}
	if w.UserAgent != "" && req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", w.UserAgent)
	}
	client := w.Client
	if r.Client != nil {
		client = r.Client
	}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, &Error{Kind: ErrTemporary, Msg: "service unreachable", Err: stripURL(err)}
	}
	defer resp.Body.Close()
	if r.SkipFile && IsFile(resp.Header) {
		return &Response{Status: resp.StatusCode, Header: resp.Header, URL: resp.Request.URL}, nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return nil, &Error{Kind: ErrTemporary, Msg: "answer interrupted", Err: stripURL(err)}
	}
	return &Response{Status: resp.StatusCode, Header: resp.Header, Body: b, URL: resp.Request.URL}, nil
}

// IsFile reports whether an answer carries a file rather than a page or an API answer.
func IsFile(h http.Header) bool {
	if strings.HasPrefix(strings.ToLower(h.Get("Content-Disposition")), "attachment") {
		return true
	}
	ct := strings.ToLower(h.Get("Content-Type"))
	return ct != "" && !strings.HasPrefix(ct, "text/") && !strings.Contains(ct, "json") && !strings.Contains(ct, "xml")
}

// DispositionName returns the file name announced by Content-Disposition, or "".
func DispositionName(h http.Header) string {
	if _, params, err := mime.ParseMediaType(h.Get("Content-Disposition")); err == nil {
		return params["filename"]
	}
	return ""
}

// DecodeJSON reads the JSON body of an answer.
func (r *Response) DecodeJSON(v any) error {
	if err := json.Unmarshal(r.Body, v); err != nil {
		return Errorf(ErrTemporary, "unreadable answer from the service (HTTP %d)", r.Status)
	}
	return nil
}

// stripURL removes the URL from a network error: it may contain an API key or a token.
func stripURL(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		return fmt.Errorf("%s: %w", ue.Op, ue.Err)
	}
	return err
}

// HTTPStatusError classifies an unexpected API HTTP status.
func HTTPStatusError(status int, service string) error {
	switch {
	case status == http.StatusUnauthorized:
		return Errorf(ErrAuth, "%s refuses the API key (HTTP %d)", service, status)
	case status == http.StatusTooManyRequests:
		return &Error{Kind: ErrTemporary, Wait: time.Minute, Msg: fmt.Sprintf("%s asks to slow down (HTTP 429)", service)}
	case status >= 500:
		return Errorf(ErrTemporary, "%s is unavailable (HTTP %d)", service, status)
	default:
		return Errorf(ErrTemporary, "%s answered HTTP %d", service, status)
	}
}
