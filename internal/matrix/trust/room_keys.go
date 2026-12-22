// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package trust

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"

	"crychic/internal/hicli"
	"crychic/internal/hicli/jsoncmd"
	"crychic/internal/matrix/mxerr"

	"maunium.net/go/mautrix/crypto"
	"maunium.net/go/mautrix/id"
)

// RerequestSession queues a fresh backup lookup and key request. Success
// means queued, not decrypted; EventsDecrypted delivers recovered messages.
func (s *Trust) RerequestSession(ctx context.Context, roomID id.RoomID, sessionID id.SessionID, sender id.UserID) error {
	if s.client() == nil || s.client().API == nil || s.client().DB == nil {
		return mxerr.ErrClientUnavailable
	}
	if roomID == "" {
		return mxerr.ErrNoRoomSelected
	}
	if sessionID == "" || sender == "" {
		return errors.New("missing session ID or sender")
	}
	return s.client().API.RerequestSession(ctx, &jsoncmd.RerequestSessionParams{
		RoomID: roomID, SessionID: sessionID, Sender: sender,
	})
}

// Key export file layout from the Matrix spec "Key exports" section.
const (
	keyFilePrefix     = "-----BEGIN MEGOLM SESSION DATA-----\n"
	keyFileSuffix     = "-----END MEGOLM SESSION DATA-----\n"
	keyFileVersion    = 0x01
	keyFileHeaderLen  = 1 + 16 + 16 + 4 // version, salt, IV, rounds
	keyFileHMACLen    = 32
	keyFileRoundsAt   = 1 + 16 + 16
	keyFileMinDataLen = keyFileHeaderLen + keyFileHMACLen
)

// maxKeyFileRounds caps the PBKDF2 rounds an imported file may ask for. The
// derivation cannot be cancelled, so an unbounded count lets a hostile file
// pin a CPU for hours. Exports use 100,000 rounds, the spec minimum.
const maxKeyFileRounds = 10_000_000

var (
	ErrNoRoomKeys        = errors.New("there are no room keys to export")
	ErrKeyFileInvalid    = errors.New("not a valid key file")
	ErrKeyFilePassphrase = errors.New("wrong passphrase or damaged key file")
)

// ExportRoomKeys returns every stored Megolm session as a passphrase
// encrypted key file.
func (s *Trust) ExportRoomKeys(ctx context.Context, passphrase string) ([]byte, error) {
	if s.client() == nil || s.client().CryptoStore == nil {
		return nil, hicli.ErrCryptoStoreUnavailable
	}
	return exportRoomKeys(ctx, s.client().CryptoStore, passphrase)
}

func exportRoomKeys(ctx context.Context, store crypto.Store, passphrase string) ([]byte, error) {
	data, err := crypto.ExportKeysIter(passphrase, store.GetAllGroupSessions(ctx))
	if errors.Is(err, crypto.ErrNoSessionsForExport) {
		return nil, ErrNoRoomKeys
	}
	return data, err
}

// ImportRoomKeys loads a key file. Stored sessions are only replaced by
// better ones, and events that failed to decrypt are retried. imported
// counts the entries accepted without error, including ones that were not
// better than the stored session; total counts all entries in the file.
func (s *Trust) ImportRoomKeys(ctx context.Context, passphrase string, data []byte) (imported, total int, err error) {
	if s.client() == nil || s.client().Crypto == nil {
		return 0, 0, hicli.ErrCryptoStoreUnavailable
	}
	return importRoomKeys(ctx, s.client().Crypto, passphrase, data)
}

func importRoomKeys(ctx context.Context, mach *crypto.OlmMachine, passphrase string, data []byte) (int, int, error) {
	data, err := checkKeyFile(data)
	if err != nil {
		return 0, 0, err
	}
	imported, total, err := mach.ImportKeys(ctx, passphrase, data)
	switch {
	case errors.Is(err, crypto.ErrMismatchingExportHash):
		return 0, 0, ErrKeyFilePassphrase
	case err != nil && total == 0:
		return 0, 0, fmt.Errorf("%w: %w", ErrKeyFileInvalid, err)
	}
	return imported, total, err
}

// checkKeyFile validates the parts of a key file that mautrix reads without
// bounds checks: it indexes the header directly, so a short body panics, and
// it trusts the round count. It also restores a missing final newline,
// which mautrix requires but hand-copied files often lack.
func checkKeyFile(data []byte) ([]byte, error) {
	data = bytes.ReplaceAll(bytes.TrimSpace(data), []byte("\r\n"), []byte("\n"))
	data = append(data, '\n')
	body, ok := bytes.CutPrefix(data, []byte(keyFilePrefix))
	if !ok {
		return nil, ErrKeyFileInvalid
	}
	body, ok = bytes.CutSuffix(body, []byte(keyFileSuffix))
	if !ok {
		return nil, ErrKeyFileInvalid
	}
	raw := make([]byte, base64.StdEncoding.DecodedLen(len(body)))
	n, err := base64.StdEncoding.Decode(raw, body)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrKeyFileInvalid, err)
	}
	raw = raw[:n]
	if len(raw) < keyFileMinDataLen || raw[0] != keyFileVersion {
		return nil, ErrKeyFileInvalid
	}
	if binary.BigEndian.Uint32(raw[keyFileRoundsAt:]) > maxKeyFileRounds {
		return nil, ErrKeyFileInvalid
	}
	return data, nil
}
