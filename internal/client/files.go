package client

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/crstian19/sealbox/internal/localfile"
	"github.com/crstian19/sealbox/internal/store"
	"github.com/crstian19/sealbox/internal/suite1"
)

// This file is the attachment side of the link flow (§3.4, §3.6): what a share
// declares, and opening a secret into a directory.

// discardTimeout bounds the burn of a record whose files did not arrive. It
// runs after a Ctrl+C too, so it is short.
const discardTimeout = 5 * time.Second

// ShareFile is one attachment of a share.
type ShareFile struct {
	// Name is what the recipient sees: a base name, never a path.
	Name string
	// File is the open file. It is read with ReadAt, so a retry starts over.
	File *os.File
	// Size is the size of File when it was opened. A file that does not have
	// it any more when it is read fails the share.
	Size int64
}

// declareFiles checks the files against the server limits (§9) and gives each
// one a fresh id, before anything is reserved.
func declareFiles(files []ShareFile, lim limits) ([]declaredFile, error) {
	if len(files) == 0 {
		return nil, nil
	}
	if lim.MaxFiles == 0 {
		return nil, Errorf(CodeRefused, "this server does not accept files: it is set up for text only")
	}
	if len(files) > lim.MaxFiles {
		return nil, Usagef("%d files were given and this server accepts at most %d", len(files), lim.MaxFiles)
	}
	out := make([]declaredFile, len(files))
	var total int64
	for i, f := range files {
		if f.Size > lim.MaxFileBytes {
			return nil, Usagef("%q is %d bytes and this server accepts at most %d per file", f.Name, f.Size, lim.MaxFileBytes)
		}
		padded, err := suite1.BlobSize(f.Size)
		if err != nil {
			return nil, Usagef("%q is too large to send", f.Name)
		}
		total += padded
		out[i] = declaredFile{FileID: b64u(suite1.RandomBytes(suite1.IDSize)), PaddedSize: padded}
	}
	if total > lim.MaxUploadBytes {
		return nil, Usagef("the files take %d bytes once encrypted and this server accepts at most %d per secret",
			total, lim.MaxUploadBytes)
	}
	return out, nil
}

// manifest lists the files for the encrypted payload (§3.4).
func manifest(files []ShareFile, declared []declaredFile) []suite1.FileEntry {
	out := make([]suite1.FileEntry, len(files))
	for i, f := range files {
		out[i] = suite1.FileEntry{ID: declared[i].FileID, Name: f.Name, Size: f.Size}
	}
	return out
}

// discard burns a record whose share failed, so its blobs do not wait for the
// record to expire. It is best effort: nobody has the link either way.
func (c *Client) discard(ctx context.Context, res secretReservation) {
	token, err := decodeSized(res.ManageToken, store.TokenSize, "token")
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), discardTimeout)
	defer cancel()
	_ = c.burn(ctx, res.ID, token)
}

// NoteName is the file the text of a secret is saved under.
const NoteName = "note.txt"

// SavedFile is one file OpenToDir wrote, complete and verified.
type SavedFile struct {
	// Name is the name the sender gave it, without control characters.
	Name string
	// Path is where it is.
	Path string
	// Bytes is its size.
	Bytes int64
}

// FailedFile is one file OpenToDir could not save.
type FailedFile struct {
	// Name is the name the sender gave it, without control characters.
	Name string
	// Err is why.
	Err error
}

// OpenDirResult is what one open into a directory produced.
type OpenDirResult struct {
	// Note is the text of the secret, nil when it has none.
	Note *SavedFile
	// Files are the saved attachments, in the sender's order.
	Files []SavedFile
	// Failed is everything that could not be saved, the note included.
	Failed []FailedFile
	// ViewsLeft is how many views remain after this one.
	ViewsLeft int
}

// OpenToDir reads a secret link once and saves its attachments, and its text as
// NoteName, in dir (§3.6). Room for everything is reserved before the view is
// spent. One file that fails does not stop the others: the error then says what
// was saved and what was not, and the result carries both lists.
func (c *Client) OpenToDir(ctx context.Context, o OpenOptions, dir *localfile.Root) (OpenDirResult, error) {
	t, err := c.openTarget(ctx, o.Link)
	if err != nil {
		return OpenDirResult{}, err
	}
	if err := checkDeclared(t.files); err != nil {
		return OpenDirResult{}, err
	}
	keys, err := t.unlock(o.Password)
	if err != nil {
		return OpenDirResult{}, err
	}
	return c.saveToDir(ctx, dir, t.files, func(ctx context.Context) (dirView, error) {
		payload, read, err := c.spendView(ctx, t, keys)
		if err != nil {
			return dirView{}, err
		}
		return dirView{
			payload: payload, viewsLeft: read.viewsLeft, grants: read.grants,
			fileURL: func(entry suite1.FileEntry) string {
				return c.base + "/api/secrets/" + t.link.id + "/files/" + entry.ID
			},
			decrypt: func(entry suite1.FileEntry, fileID []byte, r io.Reader) (io.Reader, error) {
				// Checked per file: the view is spent, and the note needs no share.
				srv, err := decodeSized(read.srv, store.TokenSize, "server key share")
				if err != nil {
					return nil, err
				}
				return suite1.NewFileDecryptor(keys.Root, srv, t.link.idBytes, fileID, entry.Size, r)
			},
		}, nil
	})
}

// dirView is what one spent view gives a directory save: the manifest, the
// downloads, and how to decrypt each blob of its flow.
type dirView struct {
	payload   suite1.Payload
	viewsLeft int
	grants    map[string]string
	fileURL   func(entry suite1.FileEntry) string
	decrypt   func(entry suite1.FileEntry, fileID []byte, r io.Reader) (io.Reader, error)
}

// saveToDir reserves DIR for the declared padded sizes and the note, then spends
// the view and saves everything the manifest names. Room for everything comes
// first, so a full disk costs no view.
func (c *Client) saveToDir(ctx context.Context, dir *localfile.Root, declared []int64,
	spend func(context.Context) (dirView, error),
) (OpenDirResult, error) {
	// The names are unknown until the payload is open, so every draft has a
	// temporary one. The first draft is the note's.
	var drafts []*localfile.Draft
	defer func() {
		for _, d := range drafts {
			_ = d.Abort() // a no-op for the ones that were saved
		}
	}()
	for _, size := range append([]int64{localfile.MaxTextBytes}, declared...) {
		d, err := dir.CreatePartial()
		if err != nil {
			return OpenDirResult{}, Errorf(CodeError, "cannot write to the output directory, no view was spent: %v", err)
		}
		drafts = append(drafts, d)
		if err := d.ReserveSize(ctx, size); err != nil {
			if ctx.Err() != nil {
				return OpenDirResult{}, ErrInterrupted
			}
			return OpenDirResult{}, Errorf(CodeError, "not enough room for the files, no view was spent: %v", err)
		}
	}

	view, err := spend(ctx)
	if err != nil {
		return OpenDirResult{}, err
	}
	out := OpenDirResult{ViewsLeft: view.viewsLeft}
	if view.payload.Text != "" {
		path, n, err := dir.SaveAs(drafts[0], NoteName, strings.NewReader(view.payload.Text))
		if err != nil {
			out.Failed = append(out.Failed, FailedFile{Name: NoteName, Err: err})
		} else {
			out.Note = &SavedFile{Name: NoteName, Path: path, Bytes: n}
		}
	}
	for i, entry := range view.payload.Files {
		// The metadata and the manifest count the same files, unless the server
		// or the sender lied: such a file was never announced, so it has no room.
		saved, err := SavedFile{}, errors.New("the server did not announce it before the view was spent")
		if i+1 < len(drafts) {
			saved, err = c.saveFile(ctx, view, entry, dir, drafts[i+1])
		}
		if err != nil {
			out.Failed = append(out.Failed, FailedFile{Name: localfile.DisplayName(entry.Name), Err: err})
			continue
		}
		out.Files = append(out.Files, saved)
	}
	return out, out.failure()
}

// checkDeclared bounds what the metadata can make this client reserve: the
// sizes are the server's word (§9 hard maxima).
func checkDeclared(sizes []int64) error {
	var total uint64
	for _, n := range sizes {
		if n < 0 || uint64(n) > store.MaxDeclaredSize {
			return errors.New("the server declared a file size outside the limits of the protocol")
		}
		total += uint64(n)
	}
	if total > store.MaxTotalDeclaredSize {
		return errors.New("the server declared more bytes than the protocol allows")
	}
	return nil
}

// saveFile downloads, decrypts and saves one attachment. The decryptor returns
// the end of the file only after its last chunk verified, and the file has no
// final name before that.
func (c *Client) saveFile(ctx context.Context, view dirView, entry suite1.FileEntry,
	dir *localfile.Root, draft *localfile.Draft,
) (SavedFile, error) {
	ctx, cancel := context.WithTimeoutCause(ctx, c.fileTimeout, errFileTimeout)
	defer cancel()
	fileID, err := decodeSized(entry.ID, suite1.IDSize, "file id")
	if err != nil {
		return SavedFile{}, err
	}
	grant, err := decodeSized(view.grants[entry.ID], store.TokenSize, "download grant")
	if err != nil {
		return SavedFile{}, errors.New("the server sent no download grant for it")
	}
	size, err := suite1.BlobSize(entry.Size)
	if err != nil {
		return SavedFile{}, err
	}
	blob := &blobReader{
		c: c, ctx: ctx, grant: grant, size: size, url: view.fileURL(entry),
	}
	defer blob.close()
	plain, err := view.decrypt(entry, fileID, blob)
	if err != nil {
		return SavedFile{}, err
	}
	path, n, err := dir.SaveAs(draft, entry.Name, plain)
	if err != nil {
		for _, bad := range []error{
			suite1.ErrStreamAuth, suite1.ErrStreamBadPadding, suite1.ErrStreamTooShort,
			suite1.ErrStreamTruncated, suite1.ErrStreamMissingLast, suite1.ErrStreamTrailingData,
		} {
			if errors.Is(err, bad) {
				return SavedFile{}, errors.New("it did not pass verification: it was damaged or tampered with")
			}
		}
		return SavedFile{}, err
	}
	return SavedFile{Name: localfile.DisplayName(entry.Name), Path: path, Bytes: n}, nil
}

// failure is the error of an open that could not save everything, nil when it
// did. It names every file, because the view is spent.
func (r OpenDirResult) failure() error {
	if len(r.Failed) == 0 {
		return nil
	}
	var b strings.Builder
	b.WriteString("the view was spent, but not everything was saved. Not saved:")
	for _, f := range r.Failed {
		fmt.Fprintf(&b, " %q (%v);", f.Name, f.Err)
	}
	b.WriteString(" saved:")
	saved := r.Files
	if r.Note != nil {
		saved = append([]SavedFile{*r.Note}, saved...)
	}
	for _, f := range saved {
		fmt.Fprintf(&b, " %s;", f.Path)
	}
	if len(saved) == 0 {
		b.WriteString(" nothing;")
	}
	fmt.Fprintf(&b, " views left: %d", r.ViewsLeft)
	return newError(CodeError, 0, errors.New(b.String()))
}
