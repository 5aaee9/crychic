// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package tinyasr

import (
	"bytes"
	"strings"
	"unsafe"
)

var (
	fnTinyasrVersion           func() uint32
	fnTinyasrLoadFile          func(asrPath, vadPath *byte, errBuf *byte, errLen uintptr) uintptr
	fnTinyasrSetParaFile       func(m uintptr, paraPath *byte, errBuf *byte, errLen uintptr) int32
	fnTinyasrFree              func(m uintptr)
	fnTinyasrSetThreads        func(m uintptr, threads uint32)
	fnTinyasrChunkMS           func(m uintptr) uint32
	fnTinyasrLangCount         func(m uintptr) uint32
	fnTinyasrLang              func(m uintptr, i uint32) *byte
	fnTinyasrSessionNew        func(m uintptr, lang *byte, clock uintptr, beam uint32, lowCPU int32, errBuf *byte, errLen uintptr) uintptr
	fnTinyasrSessionPush       func(s uintptr, pcm *float32, n uintptr) *byte
	fnTinyasrSessionFinish     func(s uintptr) *byte
	fnTinyasrSessionLang       func(s uintptr) *byte
	fnTinyasrSessionSetContext func(s uintptr, title, description, caption *byte, score float32)
	fnTinyasrSessionFree       func(s uintptr)
	fnTinyasrFileNew           func(m uintptr, lang *byte, beam uint32, errBuf *byte, errLen uintptr) uintptr
	fnTinyasrFileSetContext    func(f uintptr, title, description, caption *byte, score float32)
	fnTinyasrFilePush          func(f uintptr, pcm *float32, n uintptr)
	fnTinyasrFileFinish        func(f uintptr)
	fnTinyasrFileLang          func(f uintptr) *byte
	fnTinyasrFileNext          func(f uintptr) *byte
	fnTinyasrFileProgress      func(f uintptr) float32
	fnTinyasrFilePosition      func(f uintptr) float32
	fnTinyasrFileFree          func(f uintptr)

	fnTinylidLoad         func(model *byte, length uintptr) uintptr
	fnTinylidFree         func(m uintptr)
	fnTinylidNumLanguages func(m uintptr) uint32
	fnTinylidLanguage     func(m uintptr, i uint32) *byte
	fnTinylidSetThreads   func(m uintptr, threads uint32)
	fnTinylidSetVAD       func(m uintptr, vad *byte, length uintptr) int32
	fnTinylidDetect       func(m uintptr, audio *float32, n uintptr, candidates *byte, langOut *byte, langLen uintptr, pOut *float32) int32
)

var symbols = []symSpec{
	{"tinyasr_version", &fnTinyasrVersion},
	{"tinyasr_load_file", &fnTinyasrLoadFile},
	{"tinyasr_set_para_file", &fnTinyasrSetParaFile},
	{"tinyasr_free", &fnTinyasrFree},
	{"tinyasr_set_threads", &fnTinyasrSetThreads},
	{"tinyasr_chunk_ms", &fnTinyasrChunkMS},
	{"tinyasr_lang_count", &fnTinyasrLangCount},
	{"tinyasr_lang", &fnTinyasrLang},
	{"tinyasr_session_new", &fnTinyasrSessionNew},
	{"tinyasr_session_push", &fnTinyasrSessionPush},
	{"tinyasr_session_finish", &fnTinyasrSessionFinish},
	{"tinyasr_session_lang", &fnTinyasrSessionLang},
	{"tinyasr_session_set_context", &fnTinyasrSessionSetContext},
	{"tinyasr_session_free", &fnTinyasrSessionFree},
	{"tinyasr_file_new", &fnTinyasrFileNew},
	{"tinyasr_file_set_context", &fnTinyasrFileSetContext},
	{"tinyasr_file_push", &fnTinyasrFilePush},
	{"tinyasr_file_finish", &fnTinyasrFileFinish},
	{"tinyasr_file_lang", &fnTinyasrFileLang},
	{"tinyasr_file_next", &fnTinyasrFileNext},
	{"tinyasr_file_progress", &fnTinyasrFileProgress},
	{"tinyasr_file_position", &fnTinyasrFilePosition},
	{"tinyasr_file_free", &fnTinyasrFileFree},

	{"tinylid_load", &fnTinylidLoad},
	{"tinylid_free", &fnTinylidFree},
	{"tinylid_num_languages", &fnTinylidNumLanguages},
	{"tinylid_language", &fnTinylidLanguage},
	{"tinylid_set_threads", &fnTinylidSetThreads},
	{"tinylid_set_vad", &fnTinylidSetVAD},
	{"tinylid_detect", &fnTinylidDetect},
}

const errBufSize = 512

func cStringBytes(s string) ([]byte, *byte) {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b, &b[0]
}

func optionalCStringBytes(s string) ([]byte, *byte) {
	if s == "" {
		return nil, nil
	}
	return cStringBytes(s)
}

func copyCString(p *byte) string {
	if p == nil {
		return ""
	}
	const maxCStringLen = 16 << 20
	var length int
	for length < maxCStringLen {
		if *(*byte)(unsafe.Add(unsafe.Pointer(p), length)) == 0 {
			break
		}
		length++
	}
	if length == 0 {
		return ""
	}
	return string(unsafe.Slice(p, length))
}

func errBufString(buf []byte) string {
	if i := bytes.IndexByte(buf, 0); i >= 0 {
		buf = buf[:i]
	}
	return strings.TrimSpace(string(buf))
}
