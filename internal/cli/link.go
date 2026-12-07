package cli

import (
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/crstian19/sealbox/internal/suite2"
)

// envServer is the environment variable that carries the default server URL.
const envServer = "SEALBOX_SERVER"

// errInvalidLink is the base of every link error: the value is never a link
// sealbox understands.
var errInvalidLink = errors.New("not a sealbox link")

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
}

// parseLink parses any sealbox link. The fragment is mandatory: the CLI has no
// separate key-entry step, so a link without its key is not usable.
func parseLink(raw string) (link, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return link{}, fmt.Errorf("%w: the link is empty", errInvalidLink)
	}
	u, err := url.Parse(raw)
	if err != nil {
		return link{}, fmt.Errorf("%w: it is not a valid URL", errInvalidLink)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return link{}, fmt.Errorf("%w: the URL must start with https://", errInvalidLink)
	}
	if u.Host == "" {
		return link{}, fmt.Errorf("%w: the URL has no host", errInvalidLink)
	}
	origin := u.Scheme + "://" + u.Host
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")

	switch {
	case len(segs) == 2 && segs[0] == "s":
		id, idErr := decodeID(segs[1])
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", errInvalidLink, idErr)
		}
		k, kErr := parseSecretFragment(u.Fragment)
		if kErr != nil {
			return link{}, kErr
		}
		return link{kind: linkSecret, origin: origin, id: segs[1], idBytes: id, key: k}, nil

	case len(segs) == 3 && segs[0] == "s" && segs[2] == "manage":
		id, idErr := decodeID(segs[1])
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", errInvalidLink, idErr)
		}
		return link{kind: linkManage, origin: origin, id: segs[1], idBytes: id}, nil

	case len(segs) == 2 && segs[0] == "r":
		id, idErr := decodeID(segs[1])
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", errInvalidLink, idErr)
		}
		hpk, r, fragErr := suite2.ParsePublicFragment(u.Fragment)
		if fragErr != nil {
			return link{}, fmt.Errorf("%w: the part after # of a request link is #2.<H(pk)>.<R>", errInvalidLink)
		}
		return link{kind: linkRequestPublic, origin: origin, id: segs[1], idBytes: id, hpk: hpk, r: r}, nil

	case len(segs) == 3 && segs[0] == "r" && segs[2] == "open":
		id, idErr := decodeID(segs[1])
		if idErr != nil {
			return link{}, fmt.Errorf("%w: %w", errInvalidLink, idErr)
		}
		m, fragErr := suite2.ParsePrivateFragment(u.Fragment)
		if fragErr != nil {
			return link{}, fmt.Errorf("%w: the part after # of a private request link is #2.<M>", errInvalidLink)
		}
		return link{kind: linkRequestPrivate, origin: origin, id: segs[1], idBytes: id, m: m}, nil
	}

	return link{}, fmt.Errorf("%w: expected https://host/s/<id>#1.<key>, "+
		"https://host/r/<id>#2.<H(pk)>.<R> or https://host/r/<id>/open#2.<M>", errInvalidLink)
}

// parseSecretFragment parses the fragment of a secret link: "1.<b64u(K)>" (§3.2).
// The prefix is the flow/suite number, not the envelope version byte.
func parseSecretFragment(fragment string) ([]byte, error) {
	if fragment == "" {
		return nil, fmt.Errorf("%w: the link has no key: the full link carries one after #", errInvalidLink)
	}
	rest, ok := strings.CutPrefix(fragment, "1.")
	if !ok {
		return nil, fmt.Errorf("%w: a secret link fragment starts with #1", errInvalidLink)
	}
	k, err := decodeKey(rest)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", errInvalidLink, err)
	}
	return k, nil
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
			"open the link that ends in #1.<key>", errInvalidLink)
	default:
		return link{}, fmt.Errorf("%w: this is a request link, not a secret link", errInvalidLink)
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
			"answer the public link that ends in #2.<H(pk)>.<R>", errInvalidLink)
	default:
		return link{}, fmt.Errorf("%w: this is a secret link, not a request link", errInvalidLink)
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
			"the answer opens with the private link that ends in /open#2.<M>", errInvalidLink)
	default:
		return link{}, fmt.Errorf("%w: this is a secret link, not a request link", errInvalidLink)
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

// serverURL resolves the server of a command (§5 of the task): --server, else
// SEALBOX_SERVER, else the link's own origin, and validates it.
func (a *app) serverURL(linkOrigin string) (string, error) {
	raw := strings.TrimSpace(a.server)
	if raw == "" {
		raw = strings.TrimSpace(a.getenv(envServer))
	}
	if raw == "" {
		raw = linkOrigin
	}
	if raw == "" {
		return "", usageErrorf("a server URL is required: pass --server or set %s", envServer)
	}
	return normalizeServer(raw)
}

// normalizeServer validates a server URL and returns its origin. Encryption
// travels in the URL fragment, so plain HTTP would expose the secret to anyone
// on the path; it is allowed only on loopback.
func normalizeServer(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", usageErrorf("%q is not a server URL: use https://host[:port]", raw)
	}
	switch u.Scheme {
	case "https":
	case "http":
		if !isLoopbackHost(u.Hostname()) {
			return "", usageErrorf("refusing plain HTTP to %s: use https "+
				"(plain HTTP is allowed only to 127.0.0.1, localhost or ::1)", u.Host)
		}
	default:
		return "", usageErrorf("unsupported scheme %q in %q: use https", u.Scheme, raw)
	}
	if u.Path != "" && u.Path != "/" {
		return "", usageErrorf("the server URL must not carry a path: %q", raw)
	}
	if u.RawQuery != "" || u.Fragment != "" {
		return "", usageErrorf("the server URL must not carry a query or a fragment: %q", raw)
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
