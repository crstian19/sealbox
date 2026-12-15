// Package localfile writes and reads local files with the rules the CLI and
// the MCP server share: new files are 0600 and created with O_EXCL, a failed
// write removes the file it created, and the MCP file tools are confined to one
// dedicated directory through an os.Root.
package localfile

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// MaxTextBytes bounds a text file the file tools read, before any server limit
// applies. It matches the cap the CLI applies to stdin and --text-file.
const MaxTextBytes = 1 << 20

// Root is a directory the file tools may touch. Every operation goes through
// an os.Root, so a relative name cannot leave the directory, including through
// a symbolic link.
type Root struct {
	root *os.Root
	dir  string
}

// Open validates dir and opens it as a Root. The directory must exist, be a
// directory and not be writable by group or others: it is a dedicated place
// for secrets the model may use, not a home directory or a repository.
func Open(dir string) (*Root, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, errors.New("the files directory is empty")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, fmt.Errorf("resolve the files directory %q: %w", dir, err)
	}
	root, err := os.OpenRoot(abs)
	if err != nil {
		return nil, fmt.Errorf("open the files directory %q: %w", abs, err)
	}
	st, err := root.Stat(".")
	if err != nil {
		_ = root.Close()
		return nil, fmt.Errorf("inspect the files directory %q: %w", abs, err)
	}
	if !st.IsDir() {
		_ = root.Close()
		return nil, fmt.Errorf("the files directory %q is not a directory", abs)
	}
	if runtime.GOOS != "windows" {
		if perm := st.Mode().Perm(); perm&0o022 != 0 {
			_ = root.Close()
			return nil, fmt.Errorf("the files directory %q is writable by group or others (mode %04o): chmod 700 it",
				abs, perm)
		}
	}
	return &Root{root: root, dir: abs}, nil
}

// Close releases the directory handle.
func (r *Root) Close() error { return r.root.Close() }

// Dir is the absolute path of the files directory.
func (r *Root) Dir() string { return r.dir }

// validateName accepts only a clean relative path inside the directory: no
// absolute path, no "..", no empty or "." element and no backslash separator.
func validateName(name string) error {
	if name == "" || name == "." || filepath.IsAbs(name) || strings.ContainsAny(name, "\\\x00") || !fs.ValidPath(name) {
		return fmt.Errorf("the name %q is not a relative path inside the files directory", name)
	}
	return nil
}

// Path resolves name inside the directory without touching the filesystem.
func (r *Root) Path(name string) (string, error) {
	if err := validateName(name); err != nil {
		return "", err
	}
	return filepath.Join(r.dir, filepath.FromSlash(name)), nil
}

// Create opens a new empty file inside the directory with mode 0600 and O_EXCL.
// It never overwrites or follows an existing file.
func (r *Root) Create(name string) (*Draft, error) {
	path, err := r.Path(name)
	if err != nil {
		return nil, err
	}
	f, err := r.root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("the file %q already exists: refusing to overwrite it", path)
		}
		return nil, fmt.Errorf("create the file %q: %w", path, err)
	}
	return &Draft{
		path:   path,
		file:   f,
		remove: func() error { return r.root.Remove(name) },
	}, nil
}

// ReadText reads the text file name from the directory, through the os.Root.
// It refuses anything larger than MaxTextBytes and refuses non-regular files.
func (r *Root) ReadText(name string) ([]byte, error) {
	path, err := r.Path(name)
	if err != nil {
		return nil, err
	}
	st, err := r.root.Stat(name)
	if err != nil {
		return nil, fmt.Errorf("read the file %q: %w", path, err)
	}
	if !st.Mode().IsRegular() {
		return nil, fmt.Errorf("the file %q is not a regular file", path)
	}
	f, err := r.root.Open(name)
	if err != nil {
		return nil, fmt.Errorf("read the file %q: %w", path, err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, MaxTextBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read the file %q: %w", path, err)
	}
	if len(b) > MaxTextBytes {
		return nil, fmt.Errorf("the file %q is larger than %d bytes", path, MaxTextBytes)
	}
	return b, nil
}

// Draft is a newly created empty file waiting for its content. Reserve claims
// room for the largest text before a view is spent, Commit writes and keeps
// the content, and Abort removes the file.
type Draft struct {
	path   string
	file   *os.File
	remove func() error
	done   bool
	// write and writeAt are replaceable in tests to inject a failing write.
	write   func([]byte) error
	writeAt func([]byte) error
}

// Path is the absolute path of the file.
func (d *Draft) Path() string { return d.path }

// Abort closes and removes the file this draft created.
func (d *Draft) Abort() error {
	if d.done {
		return nil
	}
	d.done = true
	closeErr := d.file.Close()
	removeErr := d.remove()
	return errors.Join(closeErr, removeErr)
}

// Reserve claims room for the largest text the server can hold before any
// view is spent: it writes MaxTextBytes zeros and fsyncs them. A later Commit
// overwrites the start and truncates the file to the content length, so the
// zeros never stay behind on success, and any failure removes the file.
func (d *Draft) Reserve() error {
	if d.done {
		return errors.New("the file draft is already finished")
	}
	zeros := make([]byte, MaxTextBytes)
	if err := d.writeSeq(zeros); err != nil {
		return d.fail(fmt.Errorf("reserve %d bytes in %q: %w", MaxTextBytes, d.path, err))
	}
	if err := d.file.Sync(); err != nil {
		return d.fail(fmt.Errorf("sync the reserved file %q: %w", d.path, err))
	}
	return nil
}

// Commit writes content at offset 0, truncates the reservation to its length,
// fsyncs and closes the file, and keeps it. On any failure it removes the file
// it created and returns the error; it never includes content in the error.
func (d *Draft) Commit(content string) (int, error) {
	if d.done {
		return 0, errors.New("the file draft is already finished")
	}
	data := []byte(content)
	if err := d.writeContent(data); err != nil {
		return 0, d.fail(fmt.Errorf("write %d bytes to %q: %w", len(data), d.path, err))
	}
	if err := d.file.Truncate(int64(len(data))); err != nil {
		return 0, d.fail(fmt.Errorf("truncate %q: %w", d.path, err))
	}
	if err := d.file.Sync(); err != nil {
		return 0, d.fail(fmt.Errorf("sync the file %q: %w", d.path, err))
	}
	if err := d.file.Close(); err != nil {
		d.done = true
		removeErr := d.remove()
		return 0, errors.Join(fmt.Errorf("close the file %q: %w", d.path, err), removeErr)
	}
	d.done = true
	return len(data), nil
}

// writeSeq writes data at the current offset.
func (d *Draft) writeSeq(data []byte) error {
	if d.write != nil {
		return d.write(data)
	}
	return writeAll(d.file, data)
}

// writeContent writes data at offset 0.
func (d *Draft) writeContent(data []byte) error {
	if d.writeAt != nil {
		return d.writeAt(data)
	}
	return writeAllAt(d.file, data)
}

// fail closes and removes the file after a failed write, sync or truncate.
func (d *Draft) fail(cause error) error {
	d.done = true
	closeErr := d.file.Close()
	removeErr := d.remove()
	return errors.Join(cause, closeErr, removeErr)
}

// writeAll writes every byte of data to f.
func writeAll(f *os.File, data []byte) error {
	for len(data) > 0 {
		n, err := f.Write(data)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
	}
	return nil
}

// writeAllAt writes every byte of data to f starting at offset 0.
func writeAllAt(f *os.File, data []byte) error {
	offset := int64(0)
	for len(data) > 0 {
		n, err := f.WriteAt(data, offset)
		if err != nil {
			return err
		}
		if n == 0 {
			return io.ErrShortWrite
		}
		data = data[n:]
		offset += int64(n)
	}
	return nil
}

// CreatePath creates a new file at an explicit path with mode 0600 and O_EXCL.
// It is the CLI --output form, where the caller names the file and there is no
// directory root to confine it to.
func CreatePath(path string) (*Draft, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return nil, fmt.Errorf("resolve the output path %q: %w", path, err)
	}
	f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // --output names the file the caller wants written
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("the file %q already exists: refusing to overwrite it", abs)
		}
		return nil, fmt.Errorf("create the file %q: %w", abs, err)
	}
	return &Draft{
		path:   abs,
		file:   f,
		remove: func() error { return os.Remove(abs) },
	}, nil
}
