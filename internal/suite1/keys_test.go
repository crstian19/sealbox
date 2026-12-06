package suite1

import (
	"bytes"
	"errors"
	"testing"
)

func TestKeyScheduleLengths(t *testing.T) {
	k := make([]byte, KeySize)
	srv := make([]byte, KeySize)
	secretID := make([]byte, IDSize)
	root := make([]byte, KeySize)
	fileNonce := make([]byte, IDSize)
	fileID := make([]byte, IDSize)

	t.Run("short K rejected", func(t *testing.T) {
		if _, err := LookupToken(k[:KeySize-1], secretID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
		if _, err := Root(k[:KeySize-1], nil, secretID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
	})

	t.Run("short secret id rejected", func(t *testing.T) {
		if _, err := LookupToken(k, secretID[:IDSize-1]); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
		if _, err := Root(k, nil, secretID[:IDSize-1]); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
	})

	t.Run("bad password length rejected", func(t *testing.T) {
		if _, err := Root(k, make([]byte, KeySize-1), secretID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
	})

	t.Run("short root rejected", func(t *testing.T) {
		if _, err := ReadToken(root[:KeySize-1]); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
		if _, err := EncKey(root[:KeySize-1]); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
	})

	t.Run("FileKey rejects wrong sizes", func(t *testing.T) {
		if _, err := FileKey(root[:KeySize-1], srv, fileNonce, fileID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
		if _, err := FileKey(root, srv[:KeySize-1], fileNonce, fileID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
		if _, err := FileKey(root, srv, fileNonce[:IDSize-1], fileID); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
		if _, err := FileKey(root, srv, fileNonce, fileID[:IDSize-1]); !errors.Is(err, ErrInvalidLength) {
			t.Fatalf("err = %v, want ErrInvalidLength", err)
		}
	})
}

func TestKeyScheduleDeterministic(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)

	lt1, err := LookupToken(k, secretID)
	if err != nil {
		t.Fatalf("LookupToken: %v", err)
	}
	lt2, err := LookupToken(k, secretID)
	if err != nil {
		t.Fatalf("LookupToken: %v", err)
	}
	if !bytes.Equal(lt1, lt2) {
		t.Fatal("LookupToken not deterministic")
	}

	root, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	root2, err := Root(k, nil, secretID)
	if err != nil {
		t.Fatalf("Root: %v", err)
	}
	if !bytes.Equal(root, root2) {
		t.Fatal("Root not deterministic")
	}

	rt, err := ReadToken(root)
	if err != nil {
		t.Fatalf("ReadToken: %v", err)
	}
	if len(rt) != KeySize {
		t.Fatalf("ReadToken length = %d, want %d", len(rt), KeySize)
	}

	ek, err := EncKey(root)
	if err != nil {
		t.Fatalf("EncKey: %v", err)
	}
	if bytes.Equal(rt, ek) {
		t.Fatal("ReadToken and EncKey must differ")
	}
}

func TestTokenHash(t *testing.T) {
	token := bytes.Repeat([]byte{0xaa}, KeySize)
	h := TokenHash(token)
	if len(h) != 32 {
		t.Fatalf("hash length = %d, want 32", len(h))
	}
	// Same input, same output.
	h2 := TokenHash(token)
	if h != h2 {
		t.Fatal("TokenHash not deterministic")
	}
}

func TestKDFDescBytes(t *testing.T) {
	tests := []struct {
		name string
		d    KDFDesc
		want string // hex
	}{
		{
			name: "zero value is none",
			d:    KDFDesc{},
			want: "6e6f6e65", // "none"
		},
		{
			name: "set password",
			d:    KDFDesc{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: make([]byte, 16)},
			want: "6172676f6e32696400010000000000030000000100000000000000000000000000000000",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.d.Bytes()
			if len(got) == 0 {
				t.Fatal("Bytes() returned empty")
			}
			// Check that it starts with the expected prefix.
			if tt.d.Set() && !bytes.HasPrefix(got, []byte("argon2id")) {
				t.Fatalf("Bytes() must start with argon2id, got %x", got[:8])
			}
			if !tt.d.Set() && !bytes.Equal(got, []byte("none")) {
				t.Fatalf("Bytes() for zero value must be 'none', got %x", got)
			}
		})
	}
}

func TestKDFDescValidate(t *testing.T) {
	tests := []struct {
		name    string
		d       KDFDesc
		wantErr bool
	}{
		{"zero value is valid (no password)", KDFDesc{}, false},
		{"default params valid", DefaultKDF(make([]byte, 16)), false},
		{"memory too low", KDFDesc{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: make([]byte, 16)}, true},
		{"memory too high", KDFDesc{MemoryKiB: 300 * 1024, Time: 3, Threads: 1, Salt: make([]byte, 16)}, true},
		{"time too low", KDFDesc{MemoryKiB: 65536, Time: 1, Threads: 1, Salt: make([]byte, 16)}, true},
		{"time too high", KDFDesc{MemoryKiB: 65536, Time: 11, Threads: 1, Salt: make([]byte, 16)}, true},
		{"threads not 1", KDFDesc{MemoryKiB: 65536, Time: 3, Threads: 2, Salt: make([]byte, 16)}, true},
		{"salt too short", KDFDesc{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: make([]byte, 15)}, true},
		{"salt too long", KDFDesc{MemoryKiB: 65536, Time: 3, Threads: 1, Salt: make([]byte, 17)}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.d.Validate()
			if (err != nil) != tt.wantErr {
				t.Fatalf("Validate() err = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.wantErr && !errors.Is(err, ErrInvalidKDF) {
				t.Fatalf("err = %v, want ErrInvalidKDF", err)
			}
		})
	}
}

func TestDefaultKDF(t *testing.T) {
	salt := make([]byte, 16)
	d := DefaultKDF(salt)
	if d.MemoryKiB != 65536 {
		t.Fatalf("MemoryKiB = %d, want 65536", d.MemoryKiB)
	}
	if d.Time != 3 {
		t.Fatalf("Time = %d, want 3", d.Time)
	}
	if d.Threads != 1 {
		t.Fatalf("Threads = %d, want 1", d.Threads)
	}
	if !bytes.Equal(d.Salt, salt) {
		t.Fatal("Salt not preserved")
	}
}

func TestPasswordKey(t *testing.T) {
	pw := []byte("correct horse battery staple")
	salt := bytes.Repeat([]byte{0x42}, 16)
	d := KDFDesc{MemoryKiB: 19456, Time: 2, Threads: 1, Salt: salt}

	key, err := PasswordKey(pw, d)
	if err != nil {
		t.Fatalf("PasswordKey: %v", err)
	}
	if len(key) != KeySize {
		t.Fatalf("key length = %d, want %d", len(key), KeySize)
	}

	// Deterministic.
	key2, err := PasswordKey(pw, d)
	if err != nil {
		t.Fatalf("PasswordKey: %v", err)
	}
	if !bytes.Equal(key, key2) {
		t.Fatal("PasswordKey not deterministic")
	}

	// Different password, different key.
	key3, err := PasswordKey([]byte("wrong password"), d)
	if err != nil {
		t.Fatalf("PasswordKey: %v", err)
	}
	if bytes.Equal(key, key3) {
		t.Fatal("different passwords must produce different keys")
	}
}

func TestPasswordKeyInvalidDesc(t *testing.T) {
	pw := []byte("test")
	d := KDFDesc{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: make([]byte, 16)}
	if _, err := PasswordKey(pw, d); !errors.Is(err, ErrInvalidKDF) {
		t.Fatalf("err = %v, want ErrInvalidKDF", err)
	}
}

func TestDeriveKeys(t *testing.T) {
	k := bytes.Repeat([]byte{0x11}, KeySize)
	secretID := bytes.Repeat([]byte{0x22}, IDSize)

	t.Run("unset desc with empty password", func(t *testing.T) {
		got, err := DeriveKeys(k, secretID, nil, KDFDesc{})
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		root, err := Root(k, nil, secretID)
		if err != nil {
			t.Fatalf("Root: %v", err)
		}
		lt, err := LookupToken(k, secretID)
		if err != nil {
			t.Fatalf("LookupToken: %v", err)
		}
		rt, err := ReadToken(root)
		if err != nil {
			t.Fatalf("ReadToken: %v", err)
		}
		ek, err := EncKey(root)
		if err != nil {
			t.Fatalf("EncKey: %v", err)
		}
		if !bytes.Equal(got.Root, root) || !bytes.Equal(got.LookupToken, lt) ||
			!bytes.Equal(got.ReadToken, rt) || !bytes.Equal(got.EncKey, ek) {
			t.Fatal("DeriveKeys mismatch")
		}
	})

	t.Run("set desc with password", func(t *testing.T) {
		d := KDFDesc{MemoryKiB: 19456, Time: 2, Threads: 1, Salt: bytes.Repeat([]byte{0x77}, 16)}
		pw := []byte("hunter2")
		got, err := DeriveKeys(k, secretID, pw, d)
		if err != nil {
			t.Fatalf("DeriveKeys: %v", err)
		}
		pwKey, err := PasswordKey(pw, d)
		if err != nil {
			t.Fatalf("PasswordKey: %v", err)
		}
		root, err := Root(k, pwKey, secretID)
		if err != nil {
			t.Fatalf("Root: %v", err)
		}
		if !bytes.Equal(got.Root, root) {
			t.Fatal("DeriveKeys root mismatch")
		}
	})

	t.Run("set desc with empty password", func(t *testing.T) {
		d := KDFDesc{MemoryKiB: 19456, Time: 2, Threads: 1, Salt: bytes.Repeat([]byte{0x77}, 16)}
		if _, err := DeriveKeys(k, secretID, nil, d); err == nil {
			t.Fatal("DeriveKeys succeeded: set desc with empty password")
		}
	})

	t.Run("unset desc with password", func(t *testing.T) {
		if _, err := DeriveKeys(k, secretID, []byte("pw"), KDFDesc{}); err == nil {
			t.Fatal("DeriveKeys succeeded: unset desc with password")
		}
	})

	t.Run("out of range desc", func(t *testing.T) {
		d := KDFDesc{MemoryKiB: 1024, Time: 3, Threads: 1, Salt: make([]byte, 16)}
		if _, err := DeriveKeys(k, secretID, []byte("pw"), d); !errors.Is(err, ErrInvalidKDF) {
			t.Fatalf("err = %v, want ErrInvalidKDF", err)
		}
	})
}
