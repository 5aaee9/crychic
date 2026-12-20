// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package keywrap

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
	"fmt"

	"golang.org/x/crypto/argon2"
)

const (
	KeySize  = 32
	SaltSize = 32

	AlgorithmArgon2idV1 = "argon2id-aes256gcm-v1"

	DefaultTime      uint32 = 3
	DefaultMemoryKiB uint32 = 64 * 1024
	DefaultThreads   uint8  = 4

	minTime      uint32 = 1
	maxTime      uint32 = 32
	minMemoryKiB uint32 = 8 * 1024
	maxMemoryKiB uint32 = 1024 * 1024
	minThreads   uint8  = 1
	maxThreads   uint8  = 64
)

var (
	ErrEmptyPassphrase = errors.New("passphrase is empty")
	ErrInvalidParams   = errors.New("invalid key derivation parameters")
	ErrInvalidKey      = errors.New("expected a 32-byte key")
	ErrWrongPassphrase = errors.New("wrong passphrase or corrupted wrapped key")
	ErrUnwrapFailed    = errors.New("could not authenticate wrapped key")
)

// Params describes the Argon2id parameters used to derive a vault KEK.
type Params struct {
	Algorithm string
	Salt      []byte
	Time      uint32
	MemoryKiB uint32
	Threads   uint8
}

// CurrentVaultVersion is the vault record format. A record whose version is newer
// than this build understands is refused, never read as the current format.
const CurrentVaultVersion uint32 = 1

// Vault holds the versioned device key wrapped under the passphrase and its KDF parameters.
type Vault struct {
	Params     Params
	WrappedKey []byte
	Version    uint32
}

// DefaultParams returns fresh Argon2id parameters with a random salt.
func DefaultParams() (Params, error) {
	salt := make([]byte, SaltSize)
	if _, err := rand.Read(salt); err != nil {
		return Params{}, err
	}
	return Params{
		Algorithm: AlgorithmArgon2idV1,
		Salt:      salt,
		Time:      DefaultTime,
		MemoryKiB: DefaultMemoryKiB,
		Threads:   DefaultThreads,
	}, nil
}

// Validate checks that p uses a supported algorithm and safe resource bounds.
func (p Params) Validate() error {
	if p.Algorithm != AlgorithmArgon2idV1 {
		return fmt.Errorf("%w: unsupported algorithm %q", ErrInvalidParams, p.Algorithm)
	}
	if len(p.Salt) < 16 || len(p.Salt) > 64 {
		return fmt.Errorf("%w: salt length %d", ErrInvalidParams, len(p.Salt))
	}
	if p.Time < minTime || p.Time > maxTime {
		return fmt.Errorf("%w: time %d", ErrInvalidParams, p.Time)
	}
	if p.MemoryKiB < minMemoryKiB || p.MemoryKiB > maxMemoryKiB {
		return fmt.Errorf("%w: memory %d KiB", ErrInvalidParams, p.MemoryKiB)
	}
	if p.Threads < minThreads || p.Threads > maxThreads {
		return fmt.Errorf("%w: threads %d", ErrInvalidParams, p.Threads)
	}
	return nil
}

// DeriveKEK derives a 32-byte key-encryption key from passphrase and p.
func DeriveKEK(passphrase string, p Params) ([]byte, error) {
	if passphrase == "" {
		return nil, ErrEmptyPassphrase
	}
	if err := p.Validate(); err != nil {
		return nil, err
	}
	return argon2.IDKey([]byte(passphrase), p.Salt, p.Time, p.MemoryKiB, p.Threads, KeySize), nil
}

// Seal encrypts plaintext with AES-256-GCM using a random nonce prepended to the output.
func Seal(key, plaintext, aad []byte) ([]byte, error) {
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	return aead.Seal(nil, nil, plaintext, aad), nil
}

// Open decrypts a ciphertext produced by Seal.
func Open(key, ciphertext, aad []byte) ([]byte, error) {
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	if len(ciphertext) < aead.NonceSize()+aead.Overhead() {
		return nil, ErrUnwrapFailed
	}
	plain, err := aead.Open(nil, nil, ciphertext, aad)
	if err != nil {
		return nil, ErrUnwrapFailed
	}
	return plain, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func vaultKeyAAD(v Vault) []byte {
	p := v.Params
	return fmt.Appendf(nil, "crychic/vault-key/v%d\x00%s\x00%d\x00%d\x00%d\x00%x", v.Version, p.Algorithm, p.Time, p.MemoryKiB, p.Threads, p.Salt)
}

func accountKeyAAD(accountID string) []byte {
	return []byte("crychic/account-key/v1\x00" + accountID)
}

// WrapVaultKey wraps the device vault key under the passphrase.
func WrapVaultKey(passphrase string, vaultKey []byte, p Params) (Vault, error) {
	if len(vaultKey) != KeySize {
		return Vault{}, ErrInvalidKey
	}
	v := Vault{Params: p, Version: CurrentVaultVersion}
	kek, err := DeriveKEK(passphrase, p)
	if err != nil {
		return Vault{}, err
	}
	defer clear(kek)
	wrapped, err := Seal(kek, vaultKey, vaultKeyAAD(v))
	if err != nil {
		return Vault{}, err
	}
	p.Salt = append([]byte(nil), p.Salt...)
	v.Params = p
	v.WrappedKey = wrapped
	return v, nil
}

// NewVault generates a random device vault key and wraps it with DefaultParams.
func NewVault(passphrase string) (Vault, []byte, error) {
	p, err := DefaultParams()
	if err != nil {
		return Vault{}, nil, err
	}
	return NewVaultWithParams(passphrase, p)
}

// NewVaultWithParams generates a random device vault key and wraps it with p.
func NewVaultWithParams(passphrase string, p Params) (Vault, []byte, error) {
	vaultKey := make([]byte, KeySize)
	if _, err := rand.Read(vaultKey); err != nil {
		return Vault{}, nil, err
	}
	vault, err := WrapVaultKey(passphrase, vaultKey, p)
	if err != nil {
		clear(vaultKey)
		return Vault{}, nil, err
	}
	return vault, vaultKey, nil
}

// UnwrapVaultKey authenticates the device vault key and its metadata.
func UnwrapVaultKey(passphrase string, v Vault) ([]byte, error) {
	if err := v.CheckVersion(); err != nil {
		return nil, err
	}
	kek, err := DeriveKEK(passphrase, v.Params)
	if err != nil {
		return nil, err
	}
	defer clear(kek)
	key, err := Open(kek, v.WrappedKey, vaultKeyAAD(v))
	if err != nil {
		return nil, ErrWrongPassphrase
	}
	if len(key) != KeySize {
		clear(key)
		return nil, ErrWrongPassphrase
	}
	return key, nil
}

// CheckVersion rejects unsupported vault formats before key derivation.
func (v Vault) CheckVersion() error {
	if v.Version != CurrentVaultVersion {
		return fmt.Errorf("%w: vault version %d", ErrInvalidParams, v.Version)
	}
	return nil
}

// WrapAccountKey wraps an account's 32-byte root key under vaultKey, bound to accountID.
func WrapAccountKey(vaultKey, root []byte, accountID string) ([]byte, error) {
	if len(root) != KeySize {
		return nil, ErrInvalidKey
	}
	if accountID == "" {
		return nil, errors.New("account ID is empty")
	}
	return Seal(vaultKey, root, accountKeyAAD(accountID))
}

// UnwrapAccountKey decrypts an account's wrapped root key bound to accountID.
func UnwrapAccountKey(vaultKey, wrapped []byte, accountID string) ([]byte, error) {
	if accountID == "" {
		return nil, errors.New("account ID is empty")
	}
	root, err := Open(vaultKey, wrapped, accountKeyAAD(accountID))
	if err != nil {
		return nil, err
	}
	if len(root) != KeySize {
		clear(root)
		return nil, ErrUnwrapFailed
	}
	return root, nil
}
