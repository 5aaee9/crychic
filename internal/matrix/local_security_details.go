// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"context"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"maunium.net/go/mautrix/id"

	"crychic/internal/config"
	"crychic/internal/secretstore"
	"crychic/internal/state"
)

// CipherParams holds live SQLCipher settings observed from an open encrypted
// database alongside Crychic's key-derivation scheme.
type CipherParams struct {
	Active        bool
	Version       string
	Algorithm     string
	PageSize      int
	HMACAlgorithm string
	KDFAlgorithm  string
	KDFIter       int
	KeyDerivation string
}

// DatabaseFileStatus summarizes the on-disk state of one account SQLite file.
type DatabaseFileStatus struct {
	Name      string
	Exists    bool
	Encrypted bool
	SizeBytes int64
}

// AccountLocalSecurity summarizes credential storage and local database
// encryption state for a single account.
type AccountLocalSecurity struct {
	ID                   string
	UserID               id.UserID
	DisplayName          string
	Locked               bool
	CredentialProtection LocalCredentialProtection
	HasLegacyKeyFile     bool
	SecretProfileID      string
	DatabaseMode         DatabaseMode
	Databases            []DatabaseFileStatus
}

// LocalSecurityDetails is the read-only snapshot rendered by the Device Storage
// detail pages.
type LocalSecurityDetails struct {
	Backend                   secretstore.BackendInfo
	CredentialProtection      LocalCredentialProtection
	PassphraseEnabled         bool
	PassphraseUnlocked        bool
	DatabaseEncryptionEnabled bool
	Migrating                 bool
	HasLockedAccounts         bool
	Cipher                    CipherParams
	Accounts                  []AccountLocalSecurity
}

// SecretBackend reports metadata for the manager's configured secret store.
func (m *AccountManager) SecretBackend() secretstore.BackendInfo {
	if m == nil {
		return secretstore.BackendInfo{}
	}
	return secretstore.Describe(m.secrets)
}

// SecretBackend reports metadata for the service's configured secret store.
func (s *Service) SecretBackend() secretstore.BackendInfo {
	if s == nil {
		return secretstore.BackendInfo{}
	}
	return secretstore.Describe(s.secrets)
}

// LocalSecurityDetails collects read-only metadata about the active secret
// store backend and each account's local databases.
func (m *AccountManager) LocalSecurityDetails(ctx context.Context) LocalSecurityDetails {
	if m == nil {
		return LocalSecurityDetails{}
	}
	migrating := m.IsMigrating()
	details := LocalSecurityDetails{
		Backend:              secretstore.Describe(m.secrets),
		CredentialProtection: m.LocalCredentialProtection(),
		PassphraseEnabled:    m.PassphraseEnabled(),
		PassphraseUnlocked:   m.PassphraseUnlocked(),
		Migrating:            migrating,
		HasLockedAccounts:    m.HasLockedAccounts(),
	}
	if migrating {
		return details
	}
	details.DatabaseEncryptionEnabled = m.DatabaseEncryptionEnabled()

	m.mu.RLock()
	entries := make([]config.AccountEntry, len(m.registry.Accounts))
	copy(entries, m.registry.Accounts)
	sessionByID := make(map[string]*AccountSession, len(m.sessions))
	for _, s := range m.sessions {
		sessionByID[s.ID] = s
	}
	m.mu.RUnlock()

	accounts := make([]AccountLocalSecurity, 0, len(entries))
	for _, entry := range entries {
		sess := sessionByID[entry.ID]
		acc := AccountLocalSecurity{
			ID:          entry.ID,
			UserID:      id.UserID(entry.UserID),
			DisplayName: entry.DisplayName,
			Locked:      sess == nil && !details.Migrating,
		}
		var dirs config.Dirs
		var db *sql.DB
		if sess != nil {
			a := sess.account()
			if a.UserID != "" {
				acc.UserID = a.UserID
			}
			if a.DisplayName != "" {
				acc.DisplayName = a.DisplayName
			}
			dirs = sess.Dirs
			if sess.Service != nil {
				acc.CredentialProtection = sess.Service.LocalCredentialProtection()
				db = sess.Service.sqlDB
			}
			if sess.Prefs != nil {
				if mode, err := sess.Prefs.DatabaseMode(ctx); err == nil {
					acc.DatabaseMode = DatabaseMode(mode)
				}
			}
		} else {
			if details.PassphraseEnabled {
				acc.CredentialProtection = LocalCredentialProtectionPassphrase
			}
			if d, err := config.AccountDirs(m.baseDirs, entry.ID); err == nil {
				dirs = d
			}
			if m.globalPrefs != nil && m.globalPrefs.DB() != nil {
				if mode, err := m.globalPrefs.DB().DatabaseMode(ctx, entry.ID); err == nil {
					acc.DatabaseMode = DatabaseMode(mode)
				}
			}
		}
		populateAccountDiskSecurity(ctx, dirs, db, &acc, &details.Cipher)
		accounts = append(accounts, acc)
	}
	details.Accounts = accounts
	return details
}

// LocalSecurityDetails collects read-only metadata for a standalone Service.
func (s *Service) LocalSecurityDetails(ctx context.Context) LocalSecurityDetails {
	if s == nil {
		return LocalSecurityDetails{}
	}
	mode, _ := s.DatabaseMode()
	acc := AccountLocalSecurity{
		CredentialProtection: s.LocalCredentialProtection(),
		DatabaseMode:         mode,
	}
	if s.store != nil {
		s.store.WithRLock(func(st *state.Store) {
			acc.UserID = st.Account.UserID
			acc.DisplayName = st.Account.DisplayName
		})
	}
	details := LocalSecurityDetails{
		Backend:                   secretstore.Describe(s.secrets),
		CredentialProtection:      acc.CredentialProtection,
		DatabaseEncryptionEnabled: mode == DatabaseEncrypted,
	}
	populateAccountDiskSecurity(ctx, s.dirs, s.sqlDB, &acc, &details.Cipher)
	details.Accounts = []AccountLocalSecurity{acc}
	return details
}

func populateAccountDiskSecurity(ctx context.Context, dirs config.Dirs, db *sql.DB, acc *AccountLocalSecurity, cipher *CipherParams) {
	if dirs.Data != "" {
		acc.SecretProfileID = readSecretProfilePrefix(dirs.Data)
		acc.HasLegacyKeyFile = hasLegacyKeyFile(dirs.Data)
		matrixFile := inspectDatabaseFile(filepath.Join(dirs.Data, "matrix.db"))
		acc.Databases = append(acc.Databases, matrixFile)
		if !cipher.Active && db != nil && matrixFile.Encrypted {
			if params, ok := inspectCipherParams(ctx, db); ok {
				*cipher = params
			}
		}
	}
	if dirs.Cache != "" {
		acc.Databases = append(acc.Databases, inspectDatabaseFile(filepath.Join(dirs.Cache, "cache.db")))
	}
}

// hasLegacyKeyFile reports whether the root key is stored beside the database.
func hasLegacyKeyFile(dataDir string) bool {
	_, err := os.Lstat(filepath.Join(dataDir, "pickle.key"))
	return err == nil
}

// readSecretProfilePrefix returns the start of the ID that names an account's
// secrets, or nothing when it has none.
func readSecretProfilePrefix(dataDir string) string {
	raw, err := os.ReadFile(filepath.Join(dataDir, "secrets.id"))
	if err != nil {
		return ""
	}
	value := strings.TrimSpace(string(raw))
	decoded, err := hex.DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return ""
	}
	return value[:8]
}

func inspectDatabaseFile(path string) DatabaseFileStatus {
	status := DatabaseFileStatus{Name: filepath.Base(path)}
	info, err := os.Stat(path)
	if err != nil {
		return status
	}
	status.Exists = true
	status.SizeBytes = info.Size()
	for _, suffix := range []string{"-wal", "-shm", "-journal"} {
		if sidecar, err := os.Stat(path + suffix); err == nil {
			status.SizeBytes += sidecar.Size()
		}
	}
	if info.Size() >= 16 {
		if enc, err := encryptedHeader(path); err == nil {
			status.Encrypted = enc
		}
	}
	return status
}

func inspectCipherParams(ctx context.Context, db *sql.DB) (CipherParams, bool) {
	params := CipherParams{
		Algorithm:     "AES-256-CBC",
		KeyDerivation: "HKDF-SHA256",
	}
	if err := db.QueryRowContext(ctx, "PRAGMA cipher_version").Scan(&params.Version); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return CipherParams{}, false
		}
		return CipherParams{}, false
	}
	params.Version = strings.TrimSpace(params.Version)
	if params.Version == "" {
		return CipherParams{}, false
	}
	_ = db.QueryRowContext(ctx, "PRAGMA cipher_page_size").Scan(&params.PageSize)
	_ = db.QueryRowContext(ctx, "PRAGMA kdf_iter").Scan(&params.KDFIter)
	_ = db.QueryRowContext(ctx, "PRAGMA cipher_hmac_algorithm").Scan(&params.HMACAlgorithm)
	_ = db.QueryRowContext(ctx, "PRAGMA cipher_kdf_algorithm").Scan(&params.KDFAlgorithm)
	params.HMACAlgorithm = strings.TrimSpace(params.HMACAlgorithm)
	params.KDFAlgorithm = strings.TrimSpace(params.KDFAlgorithm)
	params.Active = true
	return params, true
}
