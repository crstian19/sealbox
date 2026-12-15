package localfile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	// maxNameBytes is the longest file name common filesystems allow.
	maxNameBytes = 255
	// maxExtBytes is the longest extension kept when a name is cut.
	maxExtBytes = 20
	// fallbackName is the name of a file whose own name cannot be used.
	fallbackName = "attachment"
)

// CreatePartial creates a hidden file with a random name for content whose
// final name is not known yet. SaveAs gives it one; Abort removes it. Only a
// killed process leaves it behind, as .sealbox-*.partial.
func (r *Root) CreatePartial() (*Draft, error) {
	return r.Create(".sealbox-" + rand.Text() + ".partial")
}

// SaveAs writes content over the reservation of a draft made by CreatePartial
// and then gives the file the first free name made from name. Until content
// ends without an error the file keeps its temporary name, and on any failure
// it is removed. It returns the final path and the byte count.
//
// name may come from a stranger: see SafeName. A name that is taken gets a
// number, because by now the view is spent and refusing would lose the file.
func (r *Root) SaveAs(d *Draft, name string, content io.Reader) (string, int64, error) {
	if d.done {
		return "", 0, errors.New("the file draft is already finished")
	}
	if _, err := d.file.Seek(0, io.SeekStart); err != nil {
		return "", 0, d.fail(err)
	}
	n, err := io.Copy(d.file, content)
	if err != nil {
		return "", 0, d.fail(err)
	}
	if err := d.file.Truncate(n); err != nil {
		return "", 0, d.fail(err)
	}
	if err := d.file.Sync(); err != nil {
		return "", 0, d.fail(err)
	}
	d.done = true
	if err := d.file.Close(); err != nil {
		return "", 0, errors.Join(err, d.remove())
	}
	tmp := filepath.Base(d.path)
	path, err := r.place(tmp, SafeName(name))
	if err != nil {
		// A filesystem can refuse a name that is fine elsewhere.
		path, err = r.place(tmp, fallbackName)
	}
	if err != nil {
		return "", 0, errors.Join(err, d.remove())
	}
	return path, n, nil
}

// place renames tmp to name, or to the first numbered form of it that is free.
// O_EXCL claims the name first, so the rename only ever replaces the empty file
// made here, never somebody's file or link.
func (r *Root) place(tmp, name string) (string, error) {
	for n := 0; ; n++ {
		candidate := numbered(name, n)
		if !filepath.IsLocal(candidate) { // device names and streams on Windows
			return "", fmt.Errorf("the name %q cannot be used here", candidate)
		}
		f, err := r.root.OpenFile(candidate, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
		if errors.Is(err, fs.ErrExist) {
			continue
		}
		if err != nil {
			return "", err
		}
		_ = f.Close()
		if err := r.root.Rename(tmp, candidate); err != nil {
			return "", errors.Join(err, r.root.Remove(candidate))
		}
		return filepath.Join(r.dir, candidate), nil
	}
}

// SafeName turns a name chosen by a stranger into one that is safe to create in
// a directory: the last path element, without control or invisible characters,
// at most 255 bytes. A leading dot or dash gets a "_" in front, so an attachment
// is never hidden, never a shell or tool configuration file, and never read as
// an option by a command that gets it from a wildcard.
func SafeName(name string) string {
	name = strings.Map(visible, name)
	if i := strings.LastIndexAny(name, `/\`); i >= 0 {
		name = name[i+1:]
	}
	// Windows drops trailing dots and spaces, so the file would get another
	// name than the one reported.
	name = strings.TrimRight(strings.TrimSpace(name), ". ")
	if name == "" {
		return fallbackName
	}
	if name[0] == '.' || name[0] == '-' {
		name = "_" + name
	}
	return strings.TrimRight(numbered(name, 0), ". ")
}

// DisplayName is a stranger's name made safe to print: no character that a
// terminal acts on or hides, and a bounded length. It is for people to read,
// never a path.
func DisplayName(name string) string {
	return cut(strings.Map(visible, name), maxNameBytes)
}

// visible drops the characters that move, recolour or hide text: control
// characters (C0, DEL, C1), format characters such as the bidirectional
// overrides, and the line separators.
func visible(r rune) rune {
	if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp) {
		return -1
	}
	return r
}

// numbered is name with " (n)" before its extension, nothing for 0, cut to the
// longest legal name.
func numbered(name string, n int) string {
	suffix := ""
	if n > 0 {
		suffix = fmt.Sprintf(" (%d)", n)
	}
	ext := filepath.Ext(name)
	if len(ext) > maxExtBytes {
		ext = ""
	}
	stem := strings.TrimSuffix(name, ext)
	return cut(stem, maxNameBytes-len(suffix)-len(ext)) + suffix + ext
}

// cut shortens s to at most limit bytes without splitting a character.
func cut(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	for limit > 0 && !utf8.RuneStart(s[limit]) {
		limit--
	}
	return s[:limit]
}
