// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package keywrap

import (
	"bytes"
	"crypto/rand"
	"errors"
	"testing"
)

func testParams(t *testing.T) Params {
	t.Helper()
	salt := make([]byte, SaltSize)
	if _, err := rand.Read(salt); err != nil {
		t.Fatal(err)
	}
	return Params{
		Algorithm: AlgorithmArgon2idV1,
		Salt:      salt,
		Time:      1,
		MemoryKiB: 8 * 1024,
		Threads:   1,
	}
}

func randomKey(t *testing.T) []byte {
	t.Helper()
	key := make([]byte, KeySize)
	if _, err := rand.Read(key); err != nil {
		t.Fatal(err)
	}
	return key
}

func TestDefaultParams(t *testing.T) {
	p1, err := DefaultParams()
	if err != nil {
		t.Fatal(err)
	}
	if err := p1.Validate(); err != nil {
		t.Fatal(err)
	}
	p2, err := DefaultParams()
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(p1.Salt, p2.Salt) {
		t.Fatal("expected distinct salts")
	}
}

func TestVaultWrapUnwrapAndRotate(t *testing.T) {
	p1 := testParams(t)
	v1, vaultKey, err := NewVaultWithParams("correct horse battery staple", p1)
	if err != nil {
		t.Fatal(err)
	}
	got, err := UnwrapVaultKey("correct horse battery staple", v1)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, vaultKey) {
		t.Fatal("unwrapped vault key mismatch")
	}
	if _, err := UnwrapVaultKey("wrong passphrase", v1); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("wrong passphrase = %v, want ErrWrongPassphrase", err)
	}

	root := randomKey(t)
	wrappedRoot, err := WrapAccountKey(vaultKey, root, "acc-1")
	if err != nil {
		t.Fatal(err)
	}

	p2 := testParams(t)
	v2, err := WrapVaultKey("rotated passphrase", vaultKey, p2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnwrapVaultKey("correct horse battery staple", v2); !errors.Is(err, ErrWrongPassphrase) {
		t.Fatalf("old passphrase on rotated vault = %v, want ErrWrongPassphrase", err)
	}
	rotatedKey, err := UnwrapVaultKey("rotated passphrase", v2)
	if err != nil {
		t.Fatal(err)
	}
	gotRoot, err := UnwrapAccountKey(rotatedKey, wrappedRoot, "acc-1")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(gotRoot, root) {
		t.Fatal("account root mismatch after vault rotation")
	}
}

func TestVaultTamperDetection(t *testing.T) {
	v, _, err := NewVaultWithParams("pw", testParams(t))
	if err != nil {
		t.Fatal(err)
	}
	tamper := func(name string, mutate func(*Vault)) {
		t.Run(name, func(t *testing.T) {
			cp := v
			cp.WrappedKey = bytes.Clone(v.WrappedKey)
			cp.Params.Salt = append([]byte(nil), v.Params.Salt...)
			mutate(&cp)
			if _, err := UnwrapVaultKey("pw", cp); err == nil {
				t.Fatal("expected tamper failure")
			}
		})
	}
	tamper("ciphertext", func(v *Vault) { v.WrappedKey[len(v.WrappedKey)-1] ^= 0xff })
	tamper("salt", func(v *Vault) { v.Params.Salt[0] ^= 0xff })
	tamper("time", func(v *Vault) { v.Params.Time++ })
	tamper("memory", func(v *Vault) { v.Params.MemoryKiB += 1024 })
	tamper("threads", func(v *Vault) { v.Params.Threads++ })
	tamper("truncated", func(v *Vault) { v.WrappedKey = v.WrappedKey[:4] })
}

func TestAccountKeyBoundToID(t *testing.T) {
	vaultKey := randomKey(t)
	root := randomKey(t)
	wrapped, err := WrapAccountKey(vaultKey, root, "acc-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := UnwrapAccountKey(vaultKey, wrapped, "acc-b"); !errors.Is(err, ErrUnwrapFailed) {
		t.Fatalf("cross-account unwrap = %v, want ErrUnwrapFailed", err)
	}
	if _, err := UnwrapAccountKey(randomKey(t), wrapped, "acc-a"); !errors.Is(err, ErrUnwrapFailed) {
		t.Fatalf("wrong vault key unwrap = %v, want ErrUnwrapFailed", err)
	}
	corrupted := append([]byte(nil), wrapped...)
	corrupted[0] ^= 0x01
	if _, err := UnwrapAccountKey(vaultKey, corrupted, "acc-a"); !errors.Is(err, ErrUnwrapFailed) {
		t.Fatalf("corrupted unwrap = %v, want ErrUnwrapFailed", err)
	}
}

func TestValidationErrors(t *testing.T) {
	p := testParams(t)
	if _, _, err := NewVaultWithParams("", p); !errors.Is(err, ErrEmptyPassphrase) {
		t.Fatalf("empty passphrase = %v", err)
	}
	if _, err := DeriveKEK("pw", Params{Algorithm: "unknown", Salt: p.Salt, Time: 1, MemoryKiB: 8192, Threads: 1}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("bad alg = %v", err)
	}
	if _, err := DeriveKEK("pw", Params{Algorithm: AlgorithmArgon2idV1, Salt: make([]byte, 4), Time: 1, MemoryKiB: 8192, Threads: 1}); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("short salt = %v", err)
	}
	if _, err := WrapVaultKey("pw", make([]byte, 16), p); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("short vault key = %v", err)
	}
	if _, err := WrapAccountKey(make([]byte, 16), randomKey(t), "acc"); !errors.Is(err, ErrInvalidKey) {
		t.Fatalf("short wrap key = %v", err)
	}
	if _, err := WrapAccountKey(randomKey(t), randomKey(t), ""); err == nil {
		t.Fatal("expected error for empty account ID")
	}
}

func TestVaultVersionRejected(t *testing.T) {
	v, _, err := NewVaultWithParams("pw", testParams(t))
	if err != nil {
		t.Fatal(err)
	}
	if v.Version != CurrentVaultVersion {
		t.Fatalf("new vault version = %d, want %d", v.Version, CurrentVaultVersion)
	}
	v.Version = 0
	if _, err := UnwrapVaultKey("pw", v); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("zero vault version = %v", err)
	}
	v.Version = CurrentVaultVersion + 1
	if _, err := UnwrapVaultKey("pw", v); !errors.Is(err, ErrInvalidParams) {
		t.Fatalf("newer vault version = %v, want ErrInvalidParams", err)
	}
}
