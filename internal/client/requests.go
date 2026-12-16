package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/localfile"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
	"github.com/crstian19/sealbox/internal/suite2"
)

// This file is the request-a-secret flow (suite 2): request, respond, answer.
// The private link carries the request master M and never leaves the client
// (§4.2); the server only ever holds the X-Wing public key and ciphertext.

// RequestResult is what one request produced.
type RequestResult struct {
	// PublicLink goes to whoever has the secret: https://host/r/<id>#2.<H(pk)>.<R>.
	PublicLink string
	// PrivateLink opens the answer: https://host/r/<id>/open#2.<b64u(M)>. It
	// exists nowhere else, so losing it loses the answer.
	PrivateLink string
	// ExpiresAt is when the request stops accepting answers.
	ExpiresAt time.Time
}

// RequestOptions is one request creation.
type RequestOptions struct {
	// TTL is how long the request stays open; 0 means the server default
	// (§4.3).
	TTL time.Duration
	// TTLName is the word this surface uses for the TTL in a usage error.
	// Empty means "ttl".
	TTLName string
}

// Request publishes a post-quantum X-Wing public key and returns both links
// (§4.2).
func (c *Client) Request(ctx context.Context, o RequestOptions) (RequestResult, error) {
	res, err := c.reserveRequest(ctx)
	if err != nil {
		return RequestResult{}, err
	}
	ttlName := o.TTLName
	if ttlName == "" {
		ttlName = "ttl"
	}
	ttlSeconds, err := ttlSeconds(o.TTL, res.Limits.MaxTTLSeconds, ttlName)
	if err != nil {
		return RequestResult{}, err
	}
	id, err := decodeSized(res.ID, store.IDSize, "id")
	if err != nil {
		return RequestResult{}, fmt.Errorf("the server sent a bad id: %w", err)
	}
	creatorToken, err := decodeSized(res.CreatorToken, store.TokenSize, "token")
	if err != nil {
		return RequestResult{}, fmt.Errorf("the server sent a bad creator token: %w", err)
	}
	m := randomKey()
	keys, err := suite2.DeriveKeys(m, id)
	if err != nil {
		return RequestResult{}, fmt.Errorf("derive the request keys: %w", err)
	}
	readHash := suite1.TokenHash(keys.ReadToken)
	respondHash := suite1.TokenHash(keys.RespondToken)
	if err := c.completeRequest(ctx, res.ID, creatorToken, completeRequestBody{
		PK:          b64u(keys.PublicKey),
		ReadHash:    b64u(readHash[:]),
		RespondHash: b64u(respondHash[:]),
		TTLSeconds:  ttlSeconds,
	}); err != nil {
		return RequestResult{}, err
	}
	public, private, err := requestLinkURLs(c.base, res.ID, keys.HPK[:], keys.R, m)
	if err != nil {
		return RequestResult{}, err
	}
	return RequestResult{
		PublicLink:  public,
		PrivateLink: private,
		ExpiresAt:   effectiveRequestExpiry(o.TTL, res.Limits),
	}, nil
}

// effectiveRequestExpiry mirrors what the server does with the TTL it was
// given, so the caller can report the expiry without another call (§4.3).
func effectiveRequestExpiry(ttl time.Duration, lim requestLimits) time.Time {
	if ttl == 0 {
		ttl = time.Duration(lim.DefaultTTLSeconds) * time.Second
	}
	return time.Now().Add(ttl).UTC().Truncate(time.Second)
}

// Respond answers a public request link with a secret (§4.2, §4.3). The link's
// H(pk) is checked before anything is encrypted, and a mismatch sends nothing.
// With files the answer is a declared file response: everything else that can
// fail is checked before the declaration, which is its first write.
func (c *Client) Respond(ctx context.Context, publicLink, text string, files ...ShareFile) error {
	if strings.TrimSpace(text) == "" && len(files) == 0 {
		return ErrEmptyAnswer
	}
	l, err := parsePublicRequestLink(publicLink)
	if err != nil {
		return err
	}
	if l.origin != c.base {
		return ErrWrongHost
	}

	// R comes from the public link, so only its holders can fetch the key and
	// write the response (§4.2).
	respondToken, err := suite2.RespondToken(l.r, l.idBytes)
	if err != nil {
		return fmt.Errorf("derive the respond token: %w", err)
	}
	pk, err := c.requestKey(ctx, l.id, respondToken)
	if err != nil {
		return err
	}
	// The link carries the whole H(pk) so an attacker at the API or storage
	// layer cannot swap in its own key (§4.2): a mismatch
	// stops here and nothing is sent.
	if err := suite2.CheckKey(pk, l.hpk); err != nil {
		return ErrKeyMismatch
	}

	// Everything that can fail without a write runs before the declaration:
	// once declared, nobody else can answer until the reservation lapses.
	var declared []declaredFile
	if len(files) > 0 {
		lim, err := c.serverLimits(ctx)
		if err != nil {
			return err
		}
		declared, err = declareFiles(files, lim)
		if err != nil {
			return err
		}
		if lim.MaxTextBytes > 0 && len(text) > lim.MaxTextBytes {
			return Usagef("the text is %d bytes and this server accepts at most %d", len(text), lim.MaxTextBytes)
		}
		if err := checkFileSizes(files); err != nil {
			return err
		}
	}

	content := suite1.Payload{Kind: suite1.KindText, Text: text}
	if len(files) > 0 {
		content.Kind, content.Files = suite1.KindFiles, manifest(files, declared)
	}
	payload, err := suite1.MarshalPayload(content)
	if err != nil {
		return fmt.Errorf("encode the payload: %w", err)
	}
	envelope, root, err := suite2.SealWithRoot(pk, l.r, l.idBytes, payload)
	if err != nil {
		return fmt.Errorf("encrypt the answer: %w", err)
	}
	if len(files) == 0 {
		return c.sendResponse(ctx, l.id, respondToken, envelope)
	}

	reservation, err := c.reserveResponseFiles(ctx, l.id, respondToken, declared)
	if err != nil {
		return err
	}
	uploadToken, err := decodeSized(reservation.UploadToken, store.TokenSize, "upload token")
	if err != nil {
		return fmt.Errorf("the server sent a bad upload token: %w", err)
	}
	up := upload{
		filesURL: c.base + "/api/requests/" + l.id + "/response/files/",
		token:    uploadToken,
		newEncryptor: func(w io.Writer, fileID []byte, size int64) (io.WriteCloser, error) {
			return suite2.NewFileEncryptor(root, l.idBytes, fileID, w, size)
		},
		gone: errors.New("the server gave up on this response before its files were complete"),
	}
	for i, f := range files {
		if err := c.uploadFile(ctx, up, f, declared[i]); err != nil {
			return fmt.Errorf("the response was not sent, and the request opens again after the reservation lapses: %q: %w", f.Name, err)
		}
	}
	if err := c.completeResponse(ctx, l.id, uploadToken, envelope); err != nil {
		if code, _ := Classify(err); code == CodeUnreachable {
			return fmt.Errorf("the connection was lost while finishing: the response may have been sent, ask the requester: %w", err)
		}
		return fmt.Errorf("the response was not sent, and the request opens again after the reservation lapses: %w", err)
	}
	return nil
}

// checkFileSizes rejects a file that no longer has the size it was opened with,
// before a response declaration claims the request.
func checkFileSizes(files []ShareFile) error {
	for _, f := range files {
		st, err := f.File.Stat()
		if err != nil {
			return Errorf(CodeError, "cannot read %q: %v", f.Name, err)
		}
		if st.Size() != f.Size {
			return Errorf(CodeError, "%q changed size while it was being read", f.Name)
		}
	}
	return nil
}

// answerTarget is a private request link with its public response metadata:
// everything known before the single view is spent.
type answerTarget struct {
	link      link
	readToken []byte
	// files are the declared padded blob sizes, in the server's words.
	files []int64
}

// answerTarget parses the link and reads the response metadata, which never
// burns. A response with attachments is refused before the view is spent.
func (c *Client) answerTarget(ctx context.Context, privateLink string) (answerTarget, error) {
	l, err := parsePrivateRequestLink(privateLink)
	if err != nil {
		return answerTarget{}, err
	}
	if l.origin != c.base {
		return answerTarget{}, ErrWrongHost
	}
	readToken, err := suite2.RequestReadToken(l.m, l.idBytes)
	if err != nil {
		return answerTarget{}, fmt.Errorf("derive the read token: %w", err)
	}
	meta, err := c.responseMeta(ctx, l.id, readToken)
	if err != nil {
		return answerTarget{}, unansweredError(err)
	}
	files := make([]int64, len(meta.Files))
	for i, f := range meta.Files {
		files[i] = f.PaddedSize
	}
	return answerTarget{link: l, readToken: readToken, files: files}, nil
}

// unansweredError keeps a 404 before anyone answered useful: same code and
// exit, plus a hint to try again later.
func unansweredError(err error) error {
	if errors.Is(err, ErrNotFound) {
		return newError(CodeNotFound, 0,
			fmt.Errorf("%w, or nobody has answered yet: try again later", ErrNotFound))
	}
	return err
}

// Answer opens the answer of a private request link (§4.2). Reading burns the
// response: it has a single view, and the private link is the only key. An
// answer with files is refused by its metadata before the view is spent.
func (c *Client) Answer(ctx context.Context, privateLink string) (string, error) {
	t, err := c.answerTarget(ctx, privateLink)
	if err != nil {
		return "", err
	}
	if len(t.files) > 0 {
		return "", ErrAnswerHasFiles
	}
	read, err := c.readResponse(ctx, t.link.id, t.readToken)
	if err != nil {
		return "", unansweredError(err)
	}
	plaintext, err := suite2.Open(t.link.m, t.link.idBytes, read.envelope)
	if err != nil {
		return "", errors.New("the answer could not be decrypted: " +
			"the private link is wrong or the response was tampered with")
	}
	payload, err := suite1.UnmarshalPayload(plaintext)
	if err != nil {
		return "", errors.New("the decrypted answer is malformed")
	}
	if payload.Kind != suite1.KindText {
		return "", ErrAnswerHasFiles
	}
	return payload.Text, nil
}

// AnswerToDir reads the answer of a private request link once and saves its
// attachments, and its text as NoteName, in dir (§3.6, §4.3). The metadata is
// read first and never burns, room for everything is reserved, and only then is
// the single view spent. One file that fails does not stop the others.
func (c *Client) AnswerToDir(ctx context.Context, privateLink string, dir *localfile.Root) (OpenDirResult, error) {
	t, err := c.answerTarget(ctx, privateLink)
	if err != nil {
		return OpenDirResult{}, err
	}
	if err := checkDeclared(t.files); err != nil {
		return OpenDirResult{}, err
	}
	return c.saveToDir(ctx, dir, t.files, func(ctx context.Context) (dirView, error) {
		read, err := c.readResponse(ctx, t.link.id, t.readToken)
		if err != nil {
			return dirView{}, unansweredError(err)
		}
		plaintext, root, err := suite2.OpenWithRoot(t.link.m, t.link.idBytes, read.envelope)
		if err != nil {
			return dirView{}, errors.New("the answer could not be decrypted: " +
				"the private link is wrong or the response was tampered with")
		}
		payload, err := suite1.UnmarshalPayload(plaintext)
		if err != nil {
			return dirView{}, errors.New("the decrypted answer is malformed")
		}
		return dirView{
			payload: payload, grants: read.grants,
			fileURL: func(entry suite1.FileEntry) string {
				return c.base + "/api/requests/" + t.link.id + "/response/files/" + entry.ID
			},
			decrypt: func(entry suite1.FileEntry, fileID []byte, r io.Reader) (io.Reader, error) {
				return suite2.NewFileDecryptor(root, t.link.idBytes, fileID, entry.Size, r)
			},
		}, nil
	})
}
