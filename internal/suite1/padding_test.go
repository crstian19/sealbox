package suite1

import (
	"bytes"
	"errors"
	"testing"
)

func TestPaddedLen(t *testing.T) {
	tests := []struct {
		name    string
		n       int
		want    int
		wantErr bool
	}{
		{"empty payload", 0, 256, false},
		{"one byte", 1, 256, false},
		{"two bytes", 2, 256, false},
		{"just under floor", 253, 256, false},
		{"254", 254, 256, false},
		{"255", 255, 256, false},
		{"crosses floor", 256, 272, false},
		{"next bucket", 257, 272, false},
		{"thousand", 1000, 1024, false},
		{"four k", 4096, 4352, false},
		{"64k minus one", 65535, 65536, false},
		{"64k", 65536, 67584, false},
		{"1M minus one", 1048575, 1048576, false},
		{"1M", 1048576, 1081344, false},
		{"1M plus one", 1048577, 1081344, false},
		{"negative rejected", -1, 0, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := PaddedLen(tt.n)
			if (err != nil) != tt.wantErr {
				t.Fatalf("PaddedLen(%d) err = %v, wantErr %v", tt.n, err, tt.wantErr)
			}
			if !tt.wantErr && got != tt.want {
				t.Fatalf("PaddedLen(%d) = %d, want %d", tt.n, got, tt.want)
			}
			if !tt.wantErr && got < tt.n+1 {
				t.Fatalf("PaddedLen(%d) = %d < %d (must be at least n+1)", tt.n, got, tt.n+1)
			}
		})
	}
}

func TestPaddedLenMonotonic(t *testing.T) {
	prev := 0
	for n := 0; n <= 200000; n++ {
		p, err := PaddedLen(n)
		if err != nil {
			t.Fatalf("PaddedLen(%d): %v", n, err)
		}
		if p < prev {
			t.Fatalf("PaddedLen not monotonic at n=%d: %d < %d", n, p, prev)
		}
		prev = p
	}
}

func TestPadUnpad(t *testing.T) {
	tests := []struct {
		name    string
		payload []byte
	}{
		{"empty", []byte{}},
		{"one byte", []byte{0x42}},
		{"short text", []byte("hello sealbox")},
		{"crosses 255", bytes.Repeat([]byte("x"), 255)},
		{"crosses 256", bytes.Repeat([]byte("x"), 256)},
		{"large", bytes.Repeat([]byte("y"), 1000)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			padded, err := Pad(tt.payload)
			if err != nil {
				t.Fatalf("Pad: %v", err)
			}
			want, err := PaddedLen(len(tt.payload))
			if err != nil {
				t.Fatalf("PaddedLen: %v", err)
			}
			if len(padded) != want {
				t.Fatalf("len(padded) = %d, want %d", len(padded), want)
			}
			// Find the 0x80 marker.
			i := len(padded) - 1
			for i >= 0 && padded[i] == 0x00 {
				i--
			}
			if i < 0 || padded[i] != 0x80 {
				t.Fatalf("no 0x80 marker found at position %d", i)
			}
			// Everything after the marker must be zero.
			for j := i + 1; j < len(padded); j++ {
				if padded[j] != 0x00 {
					t.Fatalf("byte after marker at %d is %02x, want 0x00", j, padded[j])
				}
			}
			// Unpad must recover the payload.
			got, err := Unpad(padded)
			if err != nil {
				t.Fatalf("Unpad: %v", err)
			}
			if !bytes.Equal(got, tt.payload) {
				t.Fatalf("Unpad(Pad(p)) != p")
			}
		})
	}
}

func TestUnpadStrict(t *testing.T) {
	tests := []struct {
		name    string
		input   []byte
		wantErr bool
	}{
		{"empty input", []byte{}, true},
		{"all zeros", bytes.Repeat([]byte{0x00}, 256), true},
		{"no 0x80 marker", bytes.Repeat([]byte{0x42}, 256), true},
		{"marker not last non-zero", []byte{0x80, 0x00, 0x42, 0x00}, true},
		{"wrong padded length", []byte{0x01, 0x80}, true}, // 1 byte payload needs 256
		{"valid short", func() []byte {
			b := make([]byte, 256)
			b[0] = 0x01
			b[1] = 0x80
			return b
		}(), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Unpad(tt.input)
			if (err != nil) != tt.wantErr {
				t.Fatalf("Unpad err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrInvalidPadding) {
				t.Fatalf("err = %v, want ErrInvalidPadding", err)
			}
		})
	}
}

// TestUnpadMutationRejection verifies that mutating a valid padded block in
// any way that breaks the strict padding invariant is rejected.
func TestUnpadMutationRejection(t *testing.T) {
	// Use a payload that crosses the bucket boundary (256 → PaddedLen 272)
	// so the padded block has padding bytes we can mutate.
	payload := bytes.Repeat([]byte("x"), 256) // PaddedLen 272
	valid, err := Pad(payload)
	if err != nil {
		t.Fatalf("Pad: %v", err)
	}
	marker := len(payload) // 256
	if len(valid) != 272 {
		t.Fatalf("expected padded len 272, got %d", len(valid))
	}

	tests := []struct {
		name  string
		input []byte
	}{
		{
			"non-zero padding byte",
			func() []byte {
				b := append([]byte(nil), valid...)
				b[marker+1] = 0x01 // replace a zero with 0x01
				return b
			}(),
		},
		{
			"dropped trailing zero",
			func() []byte {
				return valid[:len(valid)-1]
			}(),
		},
		{
			"added trailing zero",
			func() []byte {
				return append(append([]byte(nil), valid...), 0x00)
			}(),
		},
		{
			"last non-zero byte not 0x80",
			func() []byte {
				b := append([]byte(nil), valid...)
				b[marker] = 0x7f // replace 0x80 with 0x7f
				return b
			}(),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Unpad(tt.input)
			if err == nil {
				t.Fatalf("Unpad accepted mutated input %q", tt.name)
			}
			if !errors.Is(err, ErrInvalidPadding) {
				t.Fatalf("err = %v, want ErrInvalidPadding", err)
			}
		})
	}
}
