// Package clienttest starts the real sealbox API for tests of the client, the
// terminal client and the MCP server. It mounts internal/server with the
// in-memory stores and the limits of the spec, so a test talks to the real huma
// handlers, the real token scheme and the real uniform 404, not to a stub.
package clienttest

import (
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/secret"
	"github.com/crstian19/sealbox/internal/server"
	"github.com/crstian19/sealbox/internal/store"
)

// clock is a plain clock for the in-memory stores.
type clock struct{}

// Now is the current time.
func (clock) Now() time.Time { return time.Now() }

// spaStub keeps every non-API path out of the way.
var spaStub = http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})

// NewHandler returns the whole sealbox API with the in-memory stores and the
// limits the existing tests use (64 KiB of text, 100 views, 7 days).
func NewHandler() http.Handler {
	return newHandler(nil, secret.Config{})
}

// NewFilesHandler is NewHandler on a server that accepts files, with the blobs
// in dir. Only the three file limits of files are used.
func NewFilesHandler(dir string, files secret.Config) http.Handler {
	return newHandler(fsblob.New(dir), files)
}

func newHandler(blobs blob.Store, files secret.Config) http.Handler {
	c := clock{}
	h := server.New(server.Deps{
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
		SPA:    spaStub,
		Store:  store.NewMemory(c),
		SecretConfig: &secret.Config{
			MaxTextBytes:  65536,
			DefaultViews:  1,
			MaxViews:      100,
			DefaultExpiry: 24 * time.Hour,
			MaxExpiry:     7 * 24 * time.Hour,

			MaxFiles:       files.MaxFiles,
			MaxFileBytes:   files.MaxFileBytes,
			MaxUploadBytes: files.MaxUploadBytes,
		},
		BlobStore:    blobs,
		RequestStore: store.NewRequestMemory(c),
		RequestConfig: &secret.RequestConfig{
			MaxTextBytes:   65536,
			MaxTTL:         30 * 24 * time.Hour,
			MaxFiles:       files.MaxFiles,
			MaxFileBytes:   files.MaxFileBytes,
			MaxUploadBytes: files.MaxUploadBytes,
		},
	})
	return h.Public
}
