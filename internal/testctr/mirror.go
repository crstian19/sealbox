package testctr

import (
	"os"
	"strings"
)

// mirrorEnv names the registry that CI mirrors the test images to, for
// example ghcr.io/crstian19/sealbox/test-images. When it is set, the tests
// rewrite the image references they pin to the mirror through Mirror. A
// laptop without a login for the mirror leaves the variable unset and pulls
// upstream, like before.
const mirrorEnv = "SEALBOX_TEST_IMAGE_MIRROR"

// Mirror returns the mirrored reference for image when SEALBOX_TEST_IMAGE_MIRROR
// is set, and image unchanged otherwise. Tests call it on the reference they
// pin, so the pull and the container start use the same reference.
//
// The rewrite is deliberately narrow, because a mirror only ever holds what
// CI copied into it: a reference it cannot rewrite stays upstream, and an
// upstream pull still works, it just does not get the mirror. The mirror
// copies a reference by its last path element, so Mirror maps a reference
// the same way: the last path element of the upstream path, the registry host
// dropped (cgr.dev/chainguard/minio -> <mirror>/minio, valkey/valkey ->
// <mirror>/valkey). Only references that carry a digest are rewritten: the
// digest is the only part that pins the content, and the tag is dropped
// because the digest alone identifies the same content.
//
// The mirror name is a bare basename, so two upstream paths that end in the
// same basename collide on one mirror name: team-a/x and team-b/x both map
// to <mirror>/x. The pinned test images must keep unique basenames; the CI
// mirror step (the "Mirror test images" job in .github/workflows/ci.yml)
// derives the same names with the same last-path-element rule.
func Mirror(image string) string {
	mirror := strings.TrimSpace(os.Getenv(mirrorEnv))
	if mirror == "" {
		return image
	}
	mirror = strings.TrimSuffix(mirror, "/")

	name, digest, ok := splitRef(image)
	if !ok {
		return image
	}

	return mirror + "/" + name + "@" + digest
}

// splitRef splits a reference into the mirror name the reference maps to and
// its digest. The name is the last path element of the upstream path
// (cgr.dev/chainguard/minio -> minio, registry.example.org/team/x -> x): it
// is a bare basename, so paths that share a basename collide and the pinned
// images keep unique basenames. A reference must carry a digest: without one
// the mirror has nothing to copy by.
//
// The grammar it accepts is the one the CI mirror step greps the test files
// for: a registry host with an optional port, at least one path element, an
// optional tag, then a digest. A reference outside the grammar is not
// rewritten, and the mirror step does not copy it either.
func splitRef(image string) (name, digest string, ok bool) {
	at := strings.LastIndex(image, "@")
	if at < 0 {
		return "", "", false
	}
	digest = image[at+1:]
	if !validDigest(digest) {
		return "", "", false
	}

	// The repository part sits between the start and the digest, minus the
	// tag. A colon after a slash is the tag. A colon before any slash is the
	// tag, or a registry port when what follows is all digits up to the next
	// slash or the end, as in localhost:5000/team/x.
	repo := image[:at]
	if i := strings.LastIndex(repo, ":"); i >= 0 && strings.Contains(repo[:i], "/") {
		repo = repo[:i] // the tag after a slash
	} else if i := strings.LastIndex(repo, ":"); i >= 0 {
		tail := repo[i+1:]
		port := tail
		if j := strings.Index(port, "/"); j >= 0 {
			port = port[:j]
		}
		if port != "" && !validPort(port) {
			repo = repo[:i] // the tag in front of the host
		}
	}
	parts := strings.Split(repo, "/")
	// A registry host may carry a port, as in localhost:5000: split it off
	// before the path check, which takes the bare characters.
	if i := strings.Index(parts[0], ":"); i >= 0 {
		if !validPort(parts[0][i+1:]) {
			return "", "", false
		}
		parts[0] = parts[0][:i]
	}
	if len(parts) < 2 || !validPath(parts) {
		return "", "", false
	}

	return parts[len(parts)-1], digest, true
}

// validDigest accepts the digest forms a registry serves: the algorithm, then
// a hex or base64-safe digest of it.
func validDigest(d string) bool {
	alg, val, found := strings.Cut(d, ":")
	if !found || alg == "" || val == "" {
		return false
	}
	for _, r := range val {
		const allowed = "0123456789abcdefABCDEF-_=" +
			"ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz"
		if !strings.ContainsRune(allowed, r) {
			return false
		}
	}
	return true
}

// validPort accepts a registry port: digits only.
func validPort(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// validPath checks the path elements of a repository or registry host: the
// character sets registries accept, no empty element.
func validPath(parts []string) bool {
	for _, p := range parts {
		if p == "" {
			return false
		}
		for _, r := range p {
			const allowed = "abcdefghijklmnopqrstuvwxyz0123456789-." +
				"ABCDEFGHIJKLMNOPQRSTUVWXYZ"
			if !strings.ContainsRune(allowed, r) {
				return false
			}
		}
	}
	return true
}
