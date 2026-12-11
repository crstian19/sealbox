package audit

import (
	"context"
	"fmt"
	"io"
	"os"
	"sync"
	"time"
)

// Config is the audit log configuration (§10). It lives here, next to the sink
// it configures, so neither this package nor the config loader depends on the
// other.
type Config struct {
	// Mode is from SEALBOX_AUDIT: off, stdout or file (default off). "stdout"
	// writes JSON lines next to the request log, tagged "log":"audit".
	Mode string
	// File is the JSON-lines log path when Mode is "file", from
	// SEALBOX_AUDIT_FILE: an absolute path, created with mode 0600.
	File string
	// RecordIP includes the client IP in every audit event, from
	// SEALBOX_AUDIT_IP (default false). It is personal data: turning it on is
	// a decision the operator documents.
	RecordIP bool
}

// Options configure a Sink.
type Options struct {
	// RecordIP includes the client IP in every event. The IP is personal
	// data, so it is off unless the operator sets SEALBOX_AUDIT_IP=true.
	RecordIP bool
	// Now is the clock; nil means time.Now.
	Now func() time.Time
}

// Sink writes one JSON line per event. It is safe for concurrent use: one
// mutex serializes the writes, so lines never interleave.
type Sink struct {
	mu sync.Mutex
	w  io.Writer
	// file is set only when the sink owns a file; nil for stdout.
	file     io.Closer
	now      func() time.Time
	recordIP bool
	closed   bool
}

// NewSink returns an Auditor that appends one JSON line per event to w. It
// never closes w.
func NewSink(w io.Writer, opts Options) *Sink {
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	return &Sink{w: w, now: now, recordIP: opts.RecordIP}
}

// Open builds the Auditor cfg asks for: Nop for "off", a Sink on stdout for
// "stdout" and a Sink on a file for "file". The close function releases the
// file and is nil when there is nothing to release; the caller must run it on
// shutdown.
func Open(cfg Config, stdout io.Writer) (Auditor, func() error, error) {
	opts := Options{RecordIP: cfg.RecordIP}
	switch cfg.Mode {
	case "stdout":
		return NewSink(stdout, opts), nil, nil
	case "file":
		// The least privilege the log needs: append only, created with 0600
		// so only the sealbox user can read who created which secret.
		f, err := os.OpenFile(cfg.File, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600) //nolint:gosec // G304: SEALBOX_AUDIT_FILE is operator configuration.
		if err != nil {
			return nil, nil, fmt.Errorf("audit: cannot open the log file: %w", err)
		}
		s := NewSink(f, opts)
		s.file = f
		return s, s.Close, nil
	default:
		return Nop{}, nil, nil
	}
}

// Audit writes e as one JSON line. The client IP is included only when the
// sink was built with RecordIP: otherwise it never reaches the event at all.
func (s *Sink) Audit(ctx context.Context, e Event) {
	// A failed read is anyone guessing ids or tokens: writing a line for each
	// one would let a guesser grow the log without bound. The metrics count
	// them (the counting auditor runs before the sink); the log keeps only
	// reads that succeeded.
	if isFailedRead(e) {
		return
	}
	ip := ""
	if s.recordIP {
		ip = ClientIPFromContext(ctx)
	}
	line, err := e.Marshal(s.now(), ip)
	if err != nil {
		// A value that cannot be marshalled: drop the event rather than write
		// a partial line. It cannot happen with the current field types.
		return
	}
	line = append(line, '\n')

	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return
	}
	// A failed write loses the record: the audit log must never fail a
	// request, and the caller has no way to retry it.
	_, _ = s.w.Write(line)
}

// Close stops the sink and closes the log file it owns, if any.
func (s *Sink) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil
	}
	s.closed = true
	if s.file != nil {
		return s.file.Close()
	}
	return nil
}

// isFailedRead reports whether e is a failed secret or request read.
func isFailedRead(e Event) bool {
	return e.Outcome == OutcomeFailure && (e.Name == EventSecretRead || e.Name == EventRequestRead)
}
