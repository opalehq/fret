// Package plugin defines Fret's carriers (hosters) and forwarders (debrid services).
// Plugins are compiled into the binary and registered at startup.
//
// A plugin knows neither the database nor the queue: it receives a link and, when needed, an account
// (API key already decrypted), and returns a Delivery (direct link) or a classified error.
package plugin

import (
	"context"
	"crypto/cipher"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Kind tells carriers and forwarders apart.
type Kind string

const (
	KindHoster Kind = "hoster" // carrier: 1fichier…
	KindDebrid Kind = "debrid" // forwarder: AllDebrid, Real-Debrid…
)

// Account is a ready-to-use account (decrypted credentials).
type Account struct {
	ID     int64
	Plugin string
	Login  string // user name or e-mail, for services that ask for one (see Credentials)
	APIKey string // API key, token, premium key or password, depending on the service
}

// Credentials tells what an account of a service is made of.
type Credentials string

const (
	CredKey           Credentials = "key"            // an API key or token (default)
	CredLoginPassword Credentials = "login_password" // a user name and a password
	CredLoginKey      Credentials = "login_key"      // a user name and a premium key
	CredNone          Credentials = "none"           // no account: free mode only
)

// CredentialsOf returns what an account of this plugin needs. Plugins that do not say are keyed.
func CredentialsOf(p any) Credentials {
	if c, ok := p.(interface{ Credentials() Credentials }); ok {
		return c.Credentials()
	}
	return CredKey
}

// AccountStatus is the state of an account as checked with the service.
type AccountStatus struct {
	Premium   bool
	ExpiresAt time.Time // zero if unknown or not applicable
	Username  string
	Detail    string // readable extra info (quota, points…)
}

// Delivery is the result of a resolution: what is needed to download the file.
type Delivery struct {
	URL         string      // direct link
	Filename    string      // suggested name, "" if unknown
	Size        int64       // -1 if unknown
	MaxSegments int         // 0: no imposed limit; 1: a single stream
	NoRanges    bool        // the server refuses partial requests: whole file, one connection, no resume
	Via         string      // name of the forwarder used, "" otherwise
	Header      http.Header // headers the file server expects (cookie, authorisation, referer), or nil
	// Decrypt, when set, returns the keystream that turns the bytes served from offset onwards
	// into the file (files encrypted by the carrier, such as MEGA's).
	Decrypt func(offset int64) cipher.Stream
}

// Folder is a carrier that also recognises folder links (several files behind one link).
// A folder is opened before any forwarder is asked: its files then travel one by one.
type Folder interface {
	IsFolder(u *url.URL) bool
	// List returns the files of the folder, as links this carrier resolves; acc is nil without an account.
	List(ctx context.Context, link, password string, acc *Account) (Listing, error)
}

// Listing is the content of a folder.
type Listing struct {
	Name  string // folder name, "" if unknown
	Files []Entry
}

// Entry is a file of a folder, or a subfolder that List does not open itself.
type Entry struct {
	URL    string
	Name   string
	Size   int64  // -1 if unknown
	Dir    string // subfolder inside the listed folder ("a/b"), "" at its root
	Folder bool   // the entry is a subfolder link: it is opened in turn, its files go into Dir/Name
}

// FileInfo describes a remote file before departure (waybill check).
type FileInfo struct {
	Name   string
	Size   int64 // -1 if unknown
	Online Availability
}

// Availability is a file's availability.
type Availability string

const (
	Online  Availability = "online"
	Offline Availability = "offline"
	Unknown Availability = "unknown"
)

// Hoster is a carrier: it recognises its links and turns them into a direct link.
type Hoster interface {
	Name() string          // stable identifier, e.g. "1fichier"
	Title() string         // display name
	Domains() []string     // recognised domains (to pick a forwarder)
	Match(u *url.URL) bool // is this link mine?
	FreeSlots() int        // dock doors usable without a premium account (0 = no limit)
	Check(ctx context.Context, link string) (FileInfo, error)
	// Resolve returns the direct link; acc is nil without a premium account.
	Resolve(ctx context.Context, link, password string, acc *Account) (Delivery, error)
	AccountInfo(ctx context.Context, acc Account) (AccountStatus, error)
}

// Debrid is a forwarder: with an account, it turns a carrier link into a direct link.
type Debrid interface {
	Name() string
	Title() string
	// Hosts returns the supported domains (cached by the caller).
	Hosts(ctx context.Context, acc Account) ([]string, error)
	Unrestrict(ctx context.Context, link, password string, acc Account) (Delivery, error)
	AccountInfo(ctx context.Context, acc Account) (AccountStatus, error)
}

// ErrorKind classifies plugin errors to decide what happens next.
type ErrorKind int

const (
	ErrTemporary   ErrorKind = iota // retry later (missed delivery)
	ErrOffline                      // dead link: return to sender
	ErrWait                         // wait imposed by the carrier: held at customs
	ErrAuth                         // account refused (invalid, blocked or expired key)
	ErrQuota                        // valid account but limit reached (traffic, daily quota)
	ErrUnsupported                  // this forwarder does not support the link
	ErrPassword                     // missing or wrong password
	ErrPremium                      // premium accounts only
	ErrPermanent                    // no point retrying as is
)

// Error is a classified plugin error.
type Error struct {
	Kind ErrorKind
	Wait time.Duration // for ErrWait (and possibly ErrTemporary): suggested delay
	Msg  string
	Err  error
}

func (e *Error) Error() string {
	if e.Err != nil {
		return e.Msg + ": " + e.Err.Error()
	}
	return e.Msg
}

func (e *Error) Unwrap() error { return e.Err }

// Errorf creates a classified error.
func Errorf(kind ErrorKind, format string, args ...any) *Error {
	return &Error{Kind: kind, Msg: fmt.Sprintf(format, args...)}
}

// WaitFor creates an imposed-wait error.
func WaitFor(d time.Duration, format string, args ...any) *Error {
	return &Error{Kind: ErrWait, Wait: d, Msg: fmt.Sprintf(format, args...)}
}

// KindOf returns the kind of an error; an unclassified error is temporary.
func KindOf(err error) ErrorKind {
	var e *Error
	if errors.As(err, &e) {
		return e.Kind
	}
	return ErrTemporary
}

// WaitOf returns the wait suggested by a classified error.
func WaitOf(err error) time.Duration {
	var e *Error
	if errors.As(err, &e) {
		return e.Wait
	}
	return 0
}

// MatchDomain reports whether host is domain or one of its subdomains.
func MatchDomain(host, domain string) bool {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	domain = strings.ToLower(domain)
	return host == domain || strings.HasSuffix(host, "."+domain)
}
