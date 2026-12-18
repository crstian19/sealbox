package suite1

import (
	"encoding/base64"
	"errors"
	"fmt"
	"strings"
	"testing"
)

func TestMarshalPayload(t *testing.T) {
	tests := []struct {
		name    string
		payload Payload
		wantErr bool
	}{
		{
			name:    "text kind",
			payload: Payload{Kind: KindText, Text: "hello"},
		},
		{
			name: "files kind",
			payload: Payload{
				Kind: KindFiles,
				Files: []FileEntry{
					{ID: b64u16(), Name: "test.txt", Type: "text/plain", Size: 100},
				},
			},
		},
		{
			name:    "unknown kind rejected",
			payload: Payload{Kind: "unknown"},
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := MarshalPayload(tt.payload)
			if (err != nil) != tt.wantErr {
				t.Fatalf("MarshalPayload err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrUnknownKind) {
				t.Fatalf("err = %v, want ErrUnknownKind", err)
			}
		})
	}
}

func TestUnmarshalPayload(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr bool
	}{
		{
			name: "valid text",
			data: []byte(`{"kind":"text","text":"hello"}`),
		},
		{
			name: "valid files",
			data: []byte(`{"kind":"files","files":[{"id":"` + b64u16() + `","name":"test.txt","type":"text/plain","size":100}]}`),
		},
		{
			name:    "unknown kind rejected",
			data:    []byte(`{"kind":"unknown","text":"hello"}`),
			wantErr: true,
		},
		{
			name:    "invalid json rejected",
			data:    []byte(`{"kind":"text"`),
			wantErr: true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := UnmarshalPayload(tt.data)
			if (err != nil) != tt.wantErr {
				t.Fatalf("UnmarshalPayload err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrUnknownKind) && !errors.Is(err, ErrUnknownKind) {
				// Allow JSON errors too
				if err.Error()[:7] != "suite1:" {
					t.Fatalf("err = %v, expected suite1 error", err)
				}
			}
		})
	}
}

func TestPayloadRoundTrip(t *testing.T) {
	original := Payload{
		Kind: KindText,
		Text: "secret message",
	}
	data, err := MarshalPayload(original)
	if err != nil {
		t.Fatalf("MarshalPayload: %v", err)
	}
	got, err := UnmarshalPayload(data)
	if err != nil {
		t.Fatalf("UnmarshalPayload: %v", err)
	}
	if got.Kind != original.Kind || got.Text != original.Text {
		t.Fatalf("round trip mismatch: %+v != %+v", got, original)
	}
}

// b64u16 returns the unpadded base64url of IDSize zero bytes.
func b64u16() string {
	return base64.RawURLEncoding.EncodeToString(make([]byte, IDSize))
}

func validFilesJSON(n int) string {
	var b strings.Builder
	b.WriteString(`{"kind":"files","files":[`)
	for i := range n {
		if i > 0 {
			b.WriteString(",")
		}
		fmt.Fprintf(&b, `{"id":%q,"name":"f%d.bin","type":"application/octet-stream","size":10}`, b64u16(), i)
	}
	b.WriteString("]}")
	return b.String()
}

func TestUnmarshalPayloadStrict(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr error
	}{
		{"unknown key rejected", []byte(`{"kind":"text","extra":1}`), ErrInvalidPayload},
		{"case-insensitive key rejected", []byte(`{"KIND":"text"}`), ErrInvalidPayload},
		{"trailing data rejected", []byte(`{"kind":"text"} {}`), ErrInvalidPayload},
		{"trailing garbage rejected", []byte(`{"kind":"text"}x`), ErrInvalidPayload},
		{"trailing whitespace ok", []byte("{\"kind\":\"text\"}\n "), nil},
		{"case-insensitive file key rejected", []byte(`{"kind":"files","files":[{"ID":"` + b64u16() + `","name":"a","type":"t","size":1}]}`), ErrInvalidPayload},
		{"unknown file key rejected", []byte(`{"kind":"files","files":[{"id":"` + b64u16() + `","name":"a","type":"t","size":1,"path":"/etc"}]}`), ErrInvalidPayload},
		{"kind files with no files rejected", []byte(`{"kind":"files"}`), ErrInvalidPayload},
		{"kind files with 51 files rejected", []byte(validFilesJSON(51)), ErrInvalidPayload},
		{"kind text with files rejected", []byte(`{"kind":"text","files":[{"id":"` + b64u16() + `","name":"a","type":"t","size":1}]}`), ErrInvalidPayload},
		{"file id with padding rejected", []byte(`{"kind":"files","files":[{"id":"` + base64.URLEncoding.EncodeToString(make([]byte, IDSize)) + `","name":"a","type":"t","size":1}]}`), ErrInvalidPayload},
		{"file id wrong length rejected", []byte(`{"kind":"files","files":[{"id":"` + base64.RawURLEncoding.EncodeToString(make([]byte, IDSize-1)) + `","name":"a","type":"t","size":1}]}`), ErrInvalidPayload},
		{"file id with non-canonical trailing bits rejected", []byte(`{"kind":"files","files":[{"id":"AAAAAAAAAAAAAAAAAAAAAB","name":"a","type":"t","size":1}]}`), ErrInvalidPayload},
		{"file id with embedded newline rejected", []byte("{\"kind\":\"files\",\"files\":[{\"id\":\"AAAAAAAAAA\\nAAAAAAAAAAAw\",\"name\":\"a\",\"type\":\"t\",\"size\":1}]}"), ErrInvalidPayload},
		{"negative size rejected", []byte(`{"kind":"files","files":[{"id":"` + b64u16() + `","name":"a","type":"t","size":-1}]}`), ErrInvalidPayload},
		{"empty name rejected", []byte(`{"kind":"files","files":[{"id":"` + b64u16() + `","name":"","type":"t","size":1}]}`), ErrInvalidPayload},
		{"valid files ok", []byte(validFilesJSON(3)), nil},
		{"valid text ok", []byte(`{"kind":"text","text":"hello"}`), nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := UnmarshalPayload(tt.data)
			if tt.wantErr == nil {
				if err != nil {
					t.Fatalf("UnmarshalPayload err = %v, want nil", err)
				}
				return
			}
			if !errors.Is(err, tt.wantErr) {
				t.Fatalf("err = %v, want %v", err, tt.wantErr)
			}
		})
	}
}

// TestUnmarshalPayloadAcceptsInvalidUTF8 pins the behaviour the decoder had before
// it moved to encoding/json/v2: text that is not valid UTF-8 is mangled to U+FFFD
// instead of rejecting the payload. A browser writes a lone surrogate (which
// JSON.parse accepts) as the escape "\ud800", so a secret created that way must
// still open.
func TestUnmarshalPayloadAcceptsInvalidUTF8(t *testing.T) {
	tests := []struct {
		name string
		data string
		want string
	}{
		{"lone surrogate escape", `{"kind":"text","text":"a\ud800b"}`, "a\uFFFDb"},
		{"raw invalid byte", "{\"kind\":\"text\",\"text\":\"a\xffb\"}", "a\uFFFDb"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := UnmarshalPayload([]byte(tt.data))
			if err != nil {
				t.Fatalf("UnmarshalPayload: %v", err)
			}
			if got.Text != tt.want {
				t.Fatalf("text = %q, want %q", got.Text, tt.want)
			}
		})
	}
}

func TestMarshalPayloadStrict(t *testing.T) {
	tests := []struct {
		name    string
		payload Payload
		wantErr bool
	}{
		{"text with files rejected", Payload{Kind: KindText, Files: []FileEntry{{ID: b64u16(), Name: "a", Size: 1}}}, true},
		{"files with no entries rejected", Payload{Kind: KindFiles}, true},
		{"files with 51 entries rejected", Payload{Kind: KindFiles, Files: filesN(51)}, true},
		{"file id with padding rejected", Payload{Kind: KindFiles, Files: []FileEntry{{ID: base64.URLEncoding.EncodeToString(make([]byte, IDSize)), Name: "a", Size: 1}}}, true},
		{"file id wrong length rejected", Payload{Kind: KindFiles, Files: []FileEntry{{ID: base64.RawURLEncoding.EncodeToString(make([]byte, IDSize-1)), Name: "a", Size: 1}}}, true},
		{"negative size rejected", Payload{Kind: KindFiles, Files: []FileEntry{{ID: b64u16(), Name: "a", Size: -1}}}, true},
		{"empty name rejected", Payload{Kind: KindFiles, Files: []FileEntry{{ID: b64u16(), Name: "", Size: 1}}}, true},
		{"valid files ok", Payload{Kind: KindFiles, Files: filesN(3)}, false},
		{"valid text ok", Payload{Kind: KindText, Text: "hi"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := MarshalPayload(tt.payload)
			if (err != nil) != tt.wantErr {
				t.Fatalf("MarshalPayload err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrInvalidPayload) {
				t.Fatalf("err = %v, want ErrInvalidPayload", err)
			}
		})
	}
}

func filesN(n int) []FileEntry {
	out := make([]FileEntry, n)
	for i := range out {
		out[i] = FileEntry{ID: b64u16(), Name: fmt.Sprintf("f%d.bin", i), Size: 1}
	}
	return out
}

// TestMarshalPayloadEscapes pins the bytes of the characters JSON encoders
// differ on. The same cases run in web/src/lib/crypto/payload.test.ts: the two
// clients must write the same bytes, and markup must not grow past the envelope
// limit of a text within the text limit (§9).
func TestMarshalPayloadEscapes(t *testing.T) {
	for text, escaped := range map[string]string{
		`<a href="x">&</a>`: `<a href=\"x\">&</a>`,
		"a\tb\nc\\":         `a\tb\nc\\`,
		"\u2028\u2029":      `\u2028\u2029`,
		"\x1b[0m":           `\u001b[0m`,
	} {
		got, err := MarshalPayload(Payload{Kind: KindText, Text: text})
		if err != nil {
			t.Fatalf("marshal %q: %v", text, err)
		}
		if want := `{"kind":"text","text":"` + escaped + `"}`; string(got) != want {
			t.Errorf("marshal %q = %s, want %s", text, got, want)
		}
		back, err := UnmarshalPayload(got)
		if err != nil || back.Text != text {
			t.Errorf("round trip of %q = %q, %v", text, back.Text, err)
		}
	}
}
