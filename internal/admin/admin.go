// Package admin implements the operator-only server commands: taking down a
// reported secret or request by id without its key. The command reads the
// same environment as the server, talks to the store and blob backend
// directly and never opens an HTTP endpoint. It reports only "burned" or
// "not found" and never prints the id or any link fragment.
package admin

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"

	"encoding/base64"

	"github.com/valkey-io/valkey-go"

	"github.com/crstian19/sealbox/internal/blob"
	"github.com/crstian19/sealbox/internal/blob/fsblob"
	"github.com/crstian19/sealbox/internal/blob/s3blob"
	"github.com/crstian19/sealbox/internal/config"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/store/valkeystore"
)

// Deps are the backends the operator burn acts on.
type Deps struct {
	Secrets  store.Store
	Requests store.RequestStore
	Blobs    blob.Store
}

// ParseTarget extracts the secret or request id from a raw id or a link
// (secret, request, private request or manage link). A #fragment is dropped
// before anything else, so a pasted full link never keeps its key in memory
// here and is never printed in an error.
func ParseTarget(raw string) (store.ID, error) {
	if i := strings.IndexByte(raw, '#'); i >= 0 {
		raw = raw[:i]
	}
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errors.New("invalid target")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return nil, errors.New("invalid target")
	}
	path := strings.Trim(u.Path, "/")
	var candidate string
	if !strings.Contains(path, "/") {
		candidate = path
	} else {
		segments := strings.Split(path, "/")
		for i := 0; i+1 < len(segments); i++ {
			if segments[i] == "s" || segments[i] == "r" {
				candidate = segments[i+1]
				break
			}
		}
	}
	if candidate == "" {
		return nil, errors.New("invalid target")
	}
	id, err := base64.RawURLEncoding.Strict().DecodeString(candidate)
	if err != nil || len(id) != store.IDSize {
		return nil, errors.New("invalid target")
	}
	return store.ID(id), nil
}

// Burn deletes one secret or request by id, atomic in its store, then removes
// the blobs under its key prefix. It reports whether the id existed. Errors
// never carry the id, a token or blob keys.
func Burn(ctx context.Context, dep Deps, id store.ID) (bool, error) {
	err := dep.Secrets.AdminBurn(ctx, id)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return false, fmt.Errorf("store operation failed: %T", err)
		}
		err = dep.Requests.AdminBurn(ctx, id)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				return false, fmt.Errorf("store operation failed: %T", err)
			}
			return false, nil
		}
	}
	if dep.Blobs != nil {
		if err := deleteBlobs(ctx, dep.Blobs, id); err != nil {
			return true, errors.New("blob cleanup failed")
		}
	}
	return true, nil
}

// deleteBlobs removes every blob stored for one id. The prefix carries the id,
// so the keys are never logged; an error is reduced to a generic sentinel by
// the caller.
func deleteBlobs(ctx context.Context, bs blob.Store, id store.ID) error {
	prefix := blob.KeyPrefix + "/" + id.String() + "/"
	var keys []string
	if err := bs.List(ctx, prefix, func(key string) error {
		keys = append(keys, key)
		return nil
	}); err != nil {
		return err
	}
	for _, key := range keys {
		if err := bs.Delete(ctx, key); err != nil {
			return err
		}
	}
	return nil
}

// wallClock is the real clock for the Valkey store.
type wallClock struct{}

func (wallClock) Now() time.Time { return time.Now() }

// Run executes `sealbox admin <args...>`: currently only `burn <id-or-link>`.
// It loads the server configuration, opens the store and blob backends, burns
// the target and writes exactly "burned" or "not found" to stdout.
func Run(ctx context.Context, args []string, getenv func(string) string, stdout, _ io.Writer) error {
	if len(args) != 2 || args[0] != "burn" {
		return errors.New("usage: sealbox admin burn <id-or-link>")
	}
	id, err := ParseTarget(args[1])
	if err != nil {
		// An unparseable id or link is simply not found; never echo it back.
		_, _ = fmt.Fprintln(stdout, "not found")
		return nil
	}
	cfg, err := config.Load(getenv)
	if err != nil {
		return err
	}

	var secrets store.Store
	var requests store.RequestStore
	var vk valkey.Client
	if cfg.ValkeyURL != "" {
		opt, err := valkey.ParseURL(cfg.ValkeyURL)
		if err != nil {
			return errors.New("store URL is invalid")
		}
		vk, err = valkey.NewClient(opt)
		if err != nil {
			return errors.New("cannot connect to the store")
		}
		defer vk.Close()
		secrets = valkeystore.New(vk, wallClock{})
		requests = valkeystore.NewRequests(vk, wallClock{})
	} else {
		// SEALBOX_DEV without a Valkey URL: an in-memory store, matching the
		// server's development mode. It starts empty in its own process.
		stored := store.NewStoredBytes(0)
		secrets = store.NewMemoryWithStoredBytes(wallClock{}, stored)
		requests = store.NewRequestMemoryWithStoredBytes(wallClock{}, stored)
	}

	var blobs blob.Store
	switch cfg.Blob.Backend {
	case "":
		// Files off and no blob environment configured.
	case "fs":
		blobs = fsblob.New(cfg.Blob.Dir)
	case "s3":
		blobs, err = s3blob.New(s3blob.Config{
			Endpoint:  cfg.Blob.S3.Endpoint,
			Bucket:    cfg.Blob.S3.Bucket,
			Region:    cfg.Blob.S3.Region,
			AccessKey: cfg.Blob.S3.AccessKey,
			SecretKey: cfg.Blob.S3.SecretKey,
			UseSSL:    cfg.Blob.S3.UseSSL,
		})
		if err != nil {
			return errors.New("cannot open the blob backend")
		}
	default:
		return errors.New("unknown blob backend")
	}

	found, err := Burn(ctx, Deps{Secrets: secrets, Requests: requests, Blobs: blobs}, id)
	if err != nil {
		return err
	}
	if found {
		_, _ = fmt.Fprintln(stdout, "burned")
	} else {
		_, _ = fmt.Fprintln(stdout, "not found")
	}
	return nil
}
