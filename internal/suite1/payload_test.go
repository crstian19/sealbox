package suite1

import (
	"errors"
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
					{ID: "abc", Name: "test.txt", Type: "text/plain", Size: 100},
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
			data: []byte(`{"kind":"files","files":[{"id":"abc","name":"test.txt","type":"text/plain","size":100}]}`),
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
