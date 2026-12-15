package client

import (
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/suite2"
)

// EnvServer is the environment variable that carries the default server URL.
const EnvServer = "SEALBOX_SERVER"

// linkKind is one of the four links of the protocol.
type linkKind int

const (
	// linkSecret is https://host/s/<id>#1.<b64u(K)> (§3.2).
	linkSecret linkKind = iota
	// linkManage is https://host/s/<id>/manage#1.<b64u(manage_token)> (§3.7).
	linkManage
	// linkRequestPublic is https://host/r/<id>#2.<b64u(H(pk))>.<b64u(R)> (§4.2).
	linkRequestPublic
	// linkRequestPrivate is https://host/r/<id>/open#2.<b64u(M)> (§4.2).
	linkRequestPrivate
)

// link is a parsed sealbox link. origin is scheme://host[:port]; the key
// material is raw bytes, never text.
type link struct {
	kind    linkKind
	origin  string
	id      string
	idBytes []byte
	key     []byte // linkSecret: K
	hpk     []byte // linkRequestPublic: H(pk)
	r       []byte // linkRequestPublic: respond secret R
	m       []byte // linkRequestPrivate: request master M
	manage  []byte // linkManage: manage token, status and burn only (§3.7)
}

// parseLink parses any sealbox link. The fragment is mandatory: the client has no
// separate key-entry step, so a link without its key is not usable.
func parseLink(raw string) (link, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return link{}, fmt.Errorf("%w: the link is empty", ErrInvalidLink)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return link{}, fmt.Errorf("%w: it is not a valid URL", ErrInvalidLink)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return link{}, fmt.Errorf("%w: the URL must start with https://", ErrInvalidLink)
	}
	if u.Host == "" {
		return link{}, fmt.Errorf("%w: the URL has no host", ErrInvalidLink)
	}
	origin := u.Scheme + "://" + u.Host
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")

	switch {
	case len(segs) == 2 && segs[0] == "s":
		id, idErr := decodeSized(segs[1], store.IDSize, "id")
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", ErrInvalidLink, idErr)
		}
		k, kErr := parse1Fragment(u.Fragment, "secret link", "key", suite1.KeySize)
		if kErr != nil {
			return link{}, kErr
		}
		return link{kind: linkSecret, origin: origin, id: segs[1], idBytes: id, key: k}, nil

	case len(segs) == 3 && segs[0] == "s" && segs[2] == "manage":
		id, idErr := decodeSized(segs[1], store.IDSize, "id")
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", ErrInvalidLink, idErr)
		}
		tok, tokErr := parse1Fragment(u.Fragment, "manage link", "token", store.TokenSize)
		if tokErr != nil {
			return link{}, tokErr
		}
		return link{kind: linkManage, origin: origin, id: segs[1], idBytes: id, manage: tok}, nil

	case len(segs) == 2 && segs[0] == "r":
		id, idErr := decodeSized(segs[1], store.IDSize, "id")
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", ErrInvalidLink, idErr)
		}
		hpk, r, fragErr := suite2.ParsePublicFragment(u.Fragment)
		if fragErr != nil {
			return link{}, fmt.Errorf("%w: the part after # of a request link is #2.<H(pk)>.<R>", ErrInvalidLink)
		}
		return link{kind: linkRequestPublic, origin: origin, id: segs[1], idBytes: id, hpk: hpk, r: r}, nil

	case len(segs) == 3 && segs[0] == "r" && segs[2] == "open":
		id, idErr := decodeSized(segs[1], store.IDSize, "id")
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", ErrInvalidLink, idErr)
		}
		m, fragErr := suite2.ParsePrivateFragment(u.Fragment)
		if fragErr != nil {
			return link{}, fmt.Errorf("%w: the part after # of a private request link is #2.<M>", ErrInvalidLink)
		}
		return link{kind: linkRequestPrivate, origin: origin, id: segs[1], idBytes: id, m: m}, nil
	}

	return link{}, fmt.Errorf("%w: expected https://host/s/<id>#1.<key>, "+
		"https://host/r/<id>#2.<H(pk)>.<R> or https://host/r/<id>/open#2.<M>", ErrInvalidLink)
}

// parse1Fragment parses the fragment of a version-1 link,
// "1.<b64u(value)>", and decodes exactly n bytes. The prefix is the
// flow/suite number, not the envelope version byte. link and noun name the
// link and the value it carries, for the error of an unusable one.
func parse1Fragment(fragment, link, noun string, n int) ([]byte, error) {
	if fragment == "" {
		return nil, fmt.Errorf("%w: the %s has no %s: the full link carries one after #",
			ErrInvalidLink, link, noun)
	}
	rest, ok := strings.CutPrefix(fragment, "1.")
	if !ok {
		return nil, fmt.Errorf("%w: a %s fragment starts with #1", ErrInvalidLink, link)
	}
	v, err := decodeSized(rest, n, noun)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidLink, err)
	}
	return v, nil
}

// parseManageLink parses a link for `status` and `burn`: /s/<id>/manage#1.<token>.
func parseManageLink(raw string) (link, error) {
	l, err := parseLink(raw)
	if err != nil {
		return link{}, err
	}
	if l.kind != linkManage {
		return link{}, fmt.Errorf("%w: this needs the manage link that ends in /manage#1.<token>", ErrInvalidLink)
	}
	return l, nil
}

// LinkOrigin returns the scheme://host[:port] a link points at, without
// touching the network, so a caller can resolve the server before it parses
// the link again for its key (or refuse a link that names another server).
func LinkOrigin(raw string) (string, error) {
	l, err := parseLink(raw)
	if err != nil {
		return "", err
	}
	return l.origin, nil
}

// parseSecretLink parses a link for `open`: only /s/<id>#1.<key> is valid.
func parseSecretLink(raw string) (link, error) {
	l, err := parseLink(raw)
	if err != nil {
		return link{}, err
	}
	switch l.kind {
	case linkSecret:
		return l, nil
	case linkManage:
		return link{}, fmt.Errorf("%w: this is a manage link (status and burn only); "+
			"open the link that ends in #1.<key>", ErrInvalidLink)
	default:
		return link{}, fmt.Errorf("%w: this is a request link, not a secret link", ErrInvalidLink)
	}
}

// parsePublicRequestLink parses a link for `respond`: /r/<id>#2.<H(pk)>.<R>.
func parsePublicRequestLink(raw string) (link, error) {
	l, err := parseLink(raw)
	if err != nil {
		return link{}, err
	}
	switch l.kind {
	case linkRequestPublic:
		return l, nil
	case linkRequestPrivate:
		return link{}, fmt.Errorf("%w: this is the requester's private link; "+
			"answer the public link that ends in #2.<H(pk)>.<R>", ErrInvalidLink)
	default:
		return link{}, fmt.Errorf("%w: this is a secret link, not a request link", ErrInvalidLink)
	}
}

// parsePrivateRequestLink parses a link for `answer`: /r/<id>/open#2.<M>.
func parsePrivateRequestLink(raw string) (link, error) {
	l, err := parseLink(raw)
	if err != nil {
		return link{}, err
	}
	switch l.kind {
	case linkRequestPrivate:
		return l, nil
	case linkRequestPublic:
		return link{}, fmt.Errorf("%w: this is the public link you give away; "+
			"the answer opens with the private link that ends in /open#2.<M>", ErrInvalidLink)
	default:
		return link{}, fmt.Errorf("%w: this is a secret link, not a request link", ErrInvalidLink)
	}
}

// secretLinkURL builds the one-time link of a secret (§3.2).
func secretLinkURL(server, id string, k []byte) string {
	return server + "/s/" + id + "#1." + b64u(k)
}

// manageLinkURL builds the manage link of a secret (§3.7). The manage token is
// already base64url text in the reservation response.
func manageLinkURL(server, id, manageToken string) string {
	return server + "/s/" + id + "/manage#1." + manageToken
}

// requestLinkURLs builds both links of a request (§4.2).
func requestLinkURLs(server, id string, hpk, r, m []byte) (public, private string, err error) {
	publicFragment, err := suite2.PublicFragment(hpk, r)
	if err != nil {
		return "", "", fmt.Errorf("build the public link: %w", err)
	}
	privateFragment, err := suite2.PrivateFragment(m)
	if err != nil {
		return "", "", fmt.Errorf("build the private link: %w", err)
	}
	base := server + "/r/" + id
	return base + "#" + publicFragment, base + "/open#" + privateFragment, nil
}

// normalizeServer validates a server URL and returns its origin. Encryption
// travels in the URL fragment, so plain HTTP would expose the secret to anyone
// on the path; it is allowed only on loopback.
func normalizeServer(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", Usagef("%q is not a server URL: use https://host[:port]", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", Errorf(CodePlainHTTP, "refusing plain HTTP to %s: use https "+
				"(plain HTTP is allowed only to 127.0.0.1, localhost or ::1)", u.Host)
		}
	default:
		return "", Usagef("unsupported scheme %q in %q: use https", u.Scheme, raw)
	}
	if u.Path != "" && u.Path != "/" {
		return "", Usagef("the server URL must not carry a path: %q", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", Usagef("the server URL must not carry a query or a fragment: %q", raw)
	}
	return u.Scheme + "://" + u.Host, nil
}

// isLoopbackHost reports whether host is a loopback name or address, the only
// hosts where plain HTTP is accepted.
func isLoopbackHost(host string) bool {
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
