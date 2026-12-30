// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import (
	"encoding/json/v2"
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"maunium.net/go/mautrix"
	"maunium.net/go/mautrix/event/extev"

	"crychic/internal/mxrich"
)

func TestBiographySharesProfileWithTimeZone(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	svc, st := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		switch r.URL.Path {
		case "/_matrix/client/v3/profile/@alice:example.org":
			_, _ = io.WriteString(w, `{"m.tz":"UTC","gay.fomx.biography":{"m.text":[
				{"mimetype":"text/html","body":"<strong>Hi</strong> &amp; bye"},
				{"mimetype":"text/x-gomuks-input","body":"**Hi** & bye"}]}}`)
		case "/_matrix/client/v3/profile/@bob:example.org":
			// The stable field wins over the unstable one.
			_, _ = io.WriteString(w, `{"m.tz":"Europe/London","m.biography":{"m.text":[
				{"body":"<hello>\nworld"},{"mimetype":"text/x-gomuks-input","body":"private"}]},
				"gay.fomx.biography":{"m.text":[{"body":"stale"}]}}`)
		default:
			t.Errorf("unexpected request: %s", r.URL)
		}
	}, nil)
	ctx := t.Context()
	if tz, err := svc.GetOwnTimeZone(ctx); err != nil || tz != "UTC" {
		t.Fatalf("own time zone: %s, %v", tz, err)
	}
	own, err := svc.GetOwnBio(ctx)
	if err != nil || own.EditSource != "**Hi** & bye" || own.PlainText != "Hi & bye" || !strings.Contains(own.HTML, "<strong>") {
		t.Fatalf("own bio: %+v, %v", own, err)
	}
	other, err := svc.GetUserBio(ctx, "@bob:example.org")
	if err != nil || other.EditSource != "" || other.PlainText != "<hello>\nworld" || strings.Contains(other.HTML, "<hello>") {
		t.Fatalf("plain fallback: %+v, %v", other, err)
	}
	if tz, err := svc.GetUserTimeZone(ctx, "@bob:example.org"); err != nil || tz != "Europe/London" {
		t.Fatalf("cached time zone: %s, %v", tz, err)
	}
	if hits.Load() != 2 || st.Account.Bio != own.EditSource || st.Account.BioHTML != own.HTML {
		t.Fatalf("requests=%d, account bio=%q, HTML=%q", hits.Load(), st.Account.Bio, st.Account.BioHTML)
	}
}

func TestSetAndClearOwnBio(t *testing.T) {
	t.Parallel()
	const prefix = "/_matrix/client/v3/profile/@alice:example.org/"
	var requests []string
	var profile map[string]extev.TextContainer
	svc, st := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		requests = append(requests, r.Method+" "+strings.TrimPrefix(r.URL.Path, prefix))
		if r.URL.Path == prefix+"m.biography" {
			// Only other clients set the stable field.
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"errcode":"M_NOT_FOUND","error":"no such field"}`)
			return
		}
		if r.Method == http.MethodPut {
			if err := json.UnmarshalRead(r.Body, &profile); err != nil {
				t.Error(err)
			}
		}
		_, _ = io.WriteString(w, "{}")
	}, nil)
	changes := 0
	svc.onChange = func() { changes++ }
	ctx := t.Context()
	const source = "**Hello**"
	if err := svc.SetOwnBio(ctx, mxrich.MarkdownDraft(source)); err != nil {
		t.Fatal(err)
	}
	representations := make(map[string]string)
	for _, repr := range profile["gay.fomx.biography"].Text {
		representations[repr.MimeType] = repr.Body
	}
	if representations["text/x-gomuks-input"] != source || !strings.Contains(representations["text/html"], "<strong>") || representations["text/plain"] == "" {
		t.Fatalf("PUT did not send extensible text: %v", representations)
	}
	bio, err := svc.GetOwnBio(ctx)
	if err != nil || bio.EditSource != source || bio.PlainText != "Hello" || st.Account.Bio != source || st.Account.BioHTML != bio.HTML {
		t.Fatalf("updated bio: %+v, %v", bio, err)
	}
	if err = svc.SetOwnBio(ctx, mxrich.MarkdownDraft(" \n ")); err != nil {
		t.Fatal(err)
	}
	bio, err = svc.GetOwnBio(ctx)
	if err != nil || bio != (UserBio{}) || st.Account.Bio != "" || st.Account.BioHTML != "" {
		t.Fatalf("cleared bio: %+v, %v", bio, err)
	}
	want := []string{"PUT gay.fomx.biography", "DELETE m.biography", "DELETE gay.fomx.biography", "DELETE m.biography"}
	if !slices.Equal(requests, want) || changes != 2 {
		t.Fatalf("requests=%q, notifications=%d", requests, changes)
	}
}

func TestBioErrors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		code int
		body string
		want error
	}{
		{http.StatusNotFound, `{"errcode":"M_UNRECOGNIZED"}`, ErrBioUnsupported},
		{http.StatusForbidden, `{"errcode":"M_FORBIDDEN"}`, mautrix.MForbidden},
	} {
		svc, st := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(tc.code)
			_, _ = io.WriteString(w, tc.body)
		}, nil)
		if err := svc.SetOwnBio(t.Context(), mxrich.MarkdownDraft("new")); !errors.Is(err, tc.want) || st.Account.Bio != "" {
			t.Fatalf("SetOwnBio: %v, want %v and unchanged state", err, tc.want)
		}
	}
}

func TestBiographyPreservesMatrixHTMLAttributes(t *testing.T) {
	t.Parallel()
	const rawHTML = `<p>Hi <img data-mx-emoticon height="32" src="mxc://example.org/spin" alt=":spin:" title="spin"/> <span data-mx-spoiler="hint">secret</span></p>`
	svc, _ := tzTestService(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_matrix/client/v3/profile/@nil:example.org" {
			t.Errorf("unexpected request: %s", r.URL)
		}
		_, _ = io.WriteString(w, `{"m.biography":{"m.text":[{"mimetype":"text/html","body":`+mustMarshalJSONString(t, rawHTML)+`}]}}`)
	}, nil)
	bio, err := svc.GetUserBio(t.Context(), "@nil:example.org")
	if err != nil {
		t.Fatalf("GetUserBio: %v", err)
	}
	if !strings.Contains(bio.HTML, "data-mx-emoticon") {
		t.Fatalf("bio.HTML lost data-mx-emoticon: %q", bio.HTML)
	}
	if !strings.Contains(bio.HTML, `data-mx-spoiler="hint"`) {
		t.Fatalf("bio.HTML lost data-mx-spoiler: %q", bio.HTML)
	}
	if strings.Contains(bio.HTML, "hicli-inline-img-fallback") {
		t.Fatalf("bio.HTML contains web fallback anchor: %q", bio.HTML)
	}
}

func mustMarshalJSONString(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
