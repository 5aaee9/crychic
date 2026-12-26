// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

// Package nfcverify implements Crychic's mutual authenticated ISO-DEP NFC
// identity and key-verification exchange over Android Reader mode and HCE.
package nfcverify

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/nsgo-dev/nsgo/nfc"
)

const (
	// CrychicAID is Crychic's proprietary ISO 7816-4 AID: F0 + "CRYCHIC" + 0x01.
	CrychicAID = "F04352594348494301"

	protocolVersion byte = 0x01
	insHello        byte = 0x01
	insProof        byte = 0x02

	transcriptDomain = "crychic.nfc.verify.v1\x00"
)

// Role identifies which side of the ISO-DEP link this device played.
type Role uint8

const (
	RoleReader Role = 1
	RoleHCE    Role = 2
)

func (r Role) String() string {
	switch r {
	case RoleReader:
		return "reader"
	case RoleHCE:
		return "hce"
	default:
		return "unknown"
	}
}

var (
	swOK        = []byte{0x90, 0x00}
	swWrongData = []byte{0x6A, 0x80}
	swNotFound  = []byte{0x6A, 0x82}
	swBadState  = []byte{0x69, 0x85}
	swBadINS    = []byte{0x6D, 0x00}
)

// CardPayload is the compact Matrix identity and key material exchanged over NFC.
type CardPayload struct {
	Version   byte
	UserID    string
	DeviceID  string
	MasterKey [ed25519.PublicKeySize]byte
	DeviceKey [ed25519.PublicKeySize]byte
	Nonce     [32]byte
}

// LocalIdentity holds the local Matrix account identity and signing callback
// used to prove live possession of DeviceKey over NFC.
type LocalIdentity struct {
	UserID    string
	DeviceID  string
	MasterKey [ed25519.PublicKeySize]byte
	DeviceKey [ed25519.PublicKeySize]byte
	// Sign produces a raw 64-byte Ed25519 signature over msg using DeviceKey.
	Sign func(msg []byte) ([]byte, error)
}

// ExchangeResult is the mutually authenticated outcome of one NFC tap.
type ExchangeResult struct {
	Role     Role
	Peer     CardPayload
	Duration time.Duration
}

func (id LocalIdentity) buildCard() (CardPayload, error) {
	if id.UserID == "" || id.DeviceID == "" || id.Sign == nil {
		return CardPayload{}, errors.New("nfcverify: incomplete local identity")
	}
	c := CardPayload{
		Version:   protocolVersion,
		UserID:    id.UserID,
		DeviceID:  id.DeviceID,
		MasterKey: id.MasterKey,
		DeviceKey: id.DeviceKey,
	}
	if _, err := rand.Read(c.Nonce[:]); err != nil {
		return CardPayload{}, fmt.Errorf("nfcverify: generate nonce: %w", err)
	}
	return c, nil
}

func encodeCard(c CardPayload) ([]byte, error) {
	if len(c.UserID) > 255 {
		return nil, fmt.Errorf("nfcverify: user ID too long (%d bytes)", len(c.UserID))
	}
	if len(c.DeviceID) > 255 {
		return nil, fmt.Errorf("nfcverify: device ID too long (%d bytes)", len(c.DeviceID))
	}
	buf := make([]byte, 0, 1+1+len(c.UserID)+1+len(c.DeviceID)+96)
	buf = append(buf, c.Version)
	buf = append(buf, byte(len(c.UserID)))
	buf = append(buf, c.UserID...)
	buf = append(buf, byte(len(c.DeviceID)))
	buf = append(buf, c.DeviceID...)
	buf = append(buf, c.MasterKey[:]...)
	buf = append(buf, c.DeviceKey[:]...)
	buf = append(buf, c.Nonce[:]...)
	return buf, nil
}

func decodeCard(raw []byte) (CardPayload, int, error) {
	var c CardPayload
	if len(raw) < 1 {
		return c, 0, errors.New("nfcverify: truncated card version")
	}
	pos := 0
	c.Version = raw[pos]
	pos++
	if c.Version != protocolVersion {
		return c, 0, fmt.Errorf("nfcverify: unsupported card version %d", c.Version)
	}
	readStr := func() (string, error) {
		if pos >= len(raw) {
			return "", errors.New("nfcverify: truncated string length")
		}
		n := int(raw[pos])
		pos++
		if pos+n > len(raw) {
			return "", errors.New("nfcverify: truncated string body")
		}
		s := string(raw[pos : pos+n])
		pos += n
		return s, nil
	}
	var err error
	if c.UserID, err = readStr(); err != nil {
		return c, 0, err
	}
	if c.DeviceID, err = readStr(); err != nil {
		return c, 0, err
	}
	if pos+96 > len(raw) {
		return c, 0, errors.New("nfcverify: truncated cryptographic fields")
	}
	copy(c.MasterKey[:], raw[pos:pos+32])
	pos += 32
	copy(c.DeviceKey[:], raw[pos:pos+32])
	pos += 32
	copy(c.Nonce[:], raw[pos:pos+32])
	pos += 32
	return c, pos, nil
}

func transcriptHash(cardABytes, cardBBytes []byte) [32]byte {
	h := sha256.New()
	h.Write([]byte(transcriptDomain))
	var lenBuf [2]byte
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(cardABytes)))
	h.Write(lenBuf[:])
	h.Write(cardABytes)
	binary.BigEndian.PutUint16(lenBuf[:], uint16(len(cardBBytes)))
	h.Write(lenBuf[:])
	h.Write(cardBBytes)
	var out [32]byte
	copy(out[:], h.Sum(nil))
	return out
}

func buildCommandAPDU(ins byte, data []byte) ([]byte, error) {
	if len(data) > 255 {
		return nil, fmt.Errorf("nfcverify: APDU payload too large (%d > 255)", len(data))
	}
	apdu := make([]byte, 0, 6+len(data))
	apdu = append(apdu, 0x80, ins, 0x00, 0x00, byte(len(data)))
	apdu = append(apdu, data...)
	apdu = append(apdu, 0x00) // Le = 256
	return apdu, nil
}

func parseCommandAPDUData(apdu []byte) (cla, ins byte, data []byte, ok bool) {
	if len(apdu) < 4 {
		return 0, 0, nil, false
	}
	cla, ins = apdu[0], apdu[1]
	if len(apdu) == 4 {
		return cla, ins, nil, true
	}
	lc := int(apdu[4])
	if len(apdu) < 5+lc {
		return 0, 0, nil, false
	}
	return cla, ins, apdu[5 : 5+lc], true
}

func splitResponseSW(resp []byte) (body []byte, sw1, sw2 byte, ok bool) {
	if len(resp) < 2 {
		return nil, 0, 0, false
	}
	return resp[:len(resp)-2], resp[len(resp)-2], resp[len(resp)-1], true
}

// RunReaderExchange runs the ISO-DEP Reader side of the mutual authenticated
// exchange against a peer running HCEExchangeState.
func RunReaderExchange(ctx context.Context, tag *nfc.IsoDepTag, local LocalIdentity) (ExchangeResult, error) {
	start := time.Now()
	selectCmd, err := nfc.SelectAIDAPDU(CrychicAID)
	if err != nil {
		return ExchangeResult{}, err
	}
	resp, err := tag.Transceive(ctx, selectCmd)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("SELECT AID: %w", err)
	}
	body, sw1, sw2, ok := splitResponseSW(resp)
	if !ok || sw1 != 0x90 || sw2 != 0x00 {
		return ExchangeResult{}, fmt.Errorf("SELECT AID rejected (SW=%02X%02X)", sw1, sw2)
	}
	if len(body) < 1 || body[0] != protocolVersion {
		return ExchangeResult{}, fmt.Errorf("unsupported peer protocol version: %X", body)
	}

	cardA, err := local.buildCard()
	if err != nil {
		return ExchangeResult{}, err
	}
	cardABytes, err := encodeCard(cardA)
	if err != nil {
		return ExchangeResult{}, err
	}
	helloAPDU, err := buildCommandAPDU(insHello, cardABytes)
	if err != nil {
		return ExchangeResult{}, err
	}
	resp, err = tag.Transceive(ctx, helloAPDU)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("HELLO: %w", err)
	}
	body, sw1, sw2, ok = splitResponseSW(resp)
	if !ok || sw1 != 0x90 || sw2 != 0x00 {
		return ExchangeResult{}, fmt.Errorf("HELLO rejected (SW=%02X%02X)", sw1, sw2)
	}

	cardB, consumed, err := decodeCard(body)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("decode peer card: %w", err)
	}
	if len(body)-consumed != ed25519.SignatureSize {
		return ExchangeResult{}, fmt.Errorf("unexpected peer signature size %d", len(body)-consumed)
	}
	cardBBytes := body[:consumed]
	sigB := body[consumed:]

	transcript := transcriptHash(cardABytes, cardBBytes)
	if !ed25519.Verify(ed25519.PublicKey(cardB.DeviceKey[:]), transcript[:], sigB) {
		return ExchangeResult{}, errors.New("peer Ed25519 proof signature invalid")
	}

	sigA, err := local.Sign(transcript[:])
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("sign proof: %w", err)
	}
	if len(sigA) != ed25519.SignatureSize {
		return ExchangeResult{}, fmt.Errorf("unexpected local signature size %d", len(sigA))
	}
	proofAPDU, err := buildCommandAPDU(insProof, sigA)
	if err != nil {
		return ExchangeResult{}, err
	}
	resp, err = tag.Transceive(ctx, proofAPDU)
	if err != nil {
		return ExchangeResult{}, fmt.Errorf("PROOF: %w", err)
	}
	_, sw1, sw2, ok = splitResponseSW(resp)
	if !ok || sw1 != 0x90 || sw2 != 0x00 {
		return ExchangeResult{}, fmt.Errorf("PROOF rejected (SW=%02X%02X)", sw1, sw2)
	}
	return ExchangeResult{
		Role:     RoleReader,
		Peer:     cardB,
		Duration: time.Since(start),
	}, nil
}

// HCEExchangeState holds the Card (HCE) side of the mutual authenticated exchange.
type HCEExchangeState struct {
	mu          sync.Mutex
	local       LocalIdentity
	expectedAID []byte
	selected    bool
	startedAt   time.Time
	peerCard    CardPayload
	transcript  [32]byte
	onSelected  func()
	onError     func(error)
}

// NewHCEExchangeState constructs an HCE APDU handler for local.
func NewHCEExchangeState(local LocalIdentity, onSelected func(), onError func(error)) *HCEExchangeState {
	aid, _ := hex.DecodeString(CrychicAID)
	return &HCEExchangeState{
		local:       local,
		expectedAID: aid,
		onSelected:  onSelected,
		onError:     onError,
	}
}

// Reset clears any in-progress HCE exchange state.
func (h *HCEExchangeState) Reset() {
	h.mu.Lock()
	h.selected = false
	h.mu.Unlock()
}

// HandleAPDU processes one incoming ISO 7816-4 command APDU and returns the
// response APDU plus a non-nil ExchangeResult once mutual proof completes.
func (h *HCEExchangeState) HandleAPDU(apdu []byte) ([]byte, *ExchangeResult) {
	cla, ins, data, ok := parseCommandAPDUData(apdu)
	if !ok {
		return swWrongData, nil
	}

	// ISO 7816-4 SELECT by AID: 00 A4 04 00 <Lc> <AID> [Le]
	if cla == 0x00 && ins == 0xA4 {
		if !bytes.Equal(data, h.expectedAID) {
			return swNotFound, nil
		}
		h.mu.Lock()
		h.selected = true
		h.startedAt = time.Now()
		h.mu.Unlock()
		if h.onSelected != nil {
			h.onSelected()
		}
		return []byte{protocolVersion, 0x90, 0x00}, nil
	}

	h.mu.Lock()
	selected := h.selected
	h.mu.Unlock()
	if !selected {
		return swBadState, nil
	}

	switch ins {
	case insHello:
		cardA, consumed, err := decodeCard(data)
		if err != nil || consumed != len(data) {
			return swWrongData, nil
		}
		cardB, err := h.local.buildCard()
		if err != nil {
			if h.onError != nil {
				h.onError(err)
			}
			return swBadState, nil
		}
		cardBBytes, err := encodeCard(cardB)
		if err != nil {
			if h.onError != nil {
				h.onError(err)
			}
			return swBadState, nil
		}
		transcript := transcriptHash(data, cardBBytes)
		sigB, err := h.local.Sign(transcript[:])
		if err != nil || len(sigB) != ed25519.SignatureSize {
			if err == nil {
				err = fmt.Errorf("nfcverify: unexpected local signature size %d", len(sigB))
			}
			if h.onError != nil {
				h.onError(err)
			}
			return swBadState, nil
		}

		h.mu.Lock()
		h.peerCard = cardA
		h.transcript = transcript
		h.mu.Unlock()

		resp := make([]byte, 0, len(cardBBytes)+len(sigB)+2)
		resp = append(resp, cardBBytes...)
		resp = append(resp, sigB...)
		resp = append(resp, swOK...)
		return resp, nil

	case insProof:
		if len(data) != ed25519.SignatureSize {
			return swWrongData, nil
		}
		h.mu.Lock()
		peer := h.peerCard
		transcript := h.transcript
		startedAt := h.startedAt
		h.selected = false
		h.mu.Unlock()

		if !ed25519.Verify(ed25519.PublicKey(peer.DeviceKey[:]), transcript[:], data) {
			err := errors.New("reader Ed25519 proof signature invalid")
			if h.onError != nil {
				h.onError(err)
			}
			return swWrongData, nil
		}
		res := ExchangeResult{
			Role:     RoleHCE,
			Peer:     peer,
			Duration: time.Since(startedAt),
		}
		return swOK, &res

	default:
		return swBadINS, nil
	}
}
