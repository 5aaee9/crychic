// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package matrix

import "testing"

func TestCautions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		html string
		want Caution
	}{
		{"plain", `<b>hi</b> <a href="https://example.org/a">see this</a>`, 0},
		{"same address", `<a href="https://example.org/a">https://example.org/a</a>`, 0},
		{"no scheme", `<a href="http://www.example.org/docs">www.example.org/docs</a>`, 0},
		{"case and slash", `<a href="https://EXAMPLE.org/">https://example.ORG</a>`, 0},
		{"encoding", `<a href="https://example.org/caf%C3%A9?q=a%20b">example.org/café?q=a b</a>`, 0},
		{"other path", `<a href="https://example.org/evil">https://example.org/safe</a>`, CautionDisguisedLink},
		{"other query", `<a href="https://example.org/a?to=evil">https://example.org/a?to=home</a>`, CautionDisguisedLink},
		{"www added", `<a href="https://www.example.org/x">example.org</a>`, CautionDisguisedLink},
		{"subdomain", `<a href="https://docs.example.co.uk/x">https://example.co.uk</a>`, CautionDisguisedLink},
		{"other scheme", `<a href="http://example.org/">https://example.org/</a>`, CautionDisguisedLink},
		{"autolink", `<a href="https://example.org/a?b=1">https://example.org/a?b=1</a>`, 0},
		{"file name", `<a href="https://files.example.org/1">report.pdf</a>`, 0},
		{"other site", `<a href="https://evil.example">https://bank.com</a>`, CautionDisguisedLink},
		{"bare other site", `<a href="https://evil.example/login">bank.com/login</a>`, CautionDisguisedLink},
		{"web text to magnet", `<a href="magnet:?xt=urn:btih:abc">https://example.org</a>`, CautionDisguisedLink},
		{"email elsewhere", `<a href="mailto:thief@evil.example">help@bank.com</a>`, CautionDisguisedLink},
		{"email same", `<a href="mailto:Help@bank.com">help@bank.com</a>`, 0},
		{"mixed script", `<a href="https://xn--pypal-4ve.com/">PayPal</a>`, CautionDisguisedLink},
		{"idn", `<a href="https://xn--bcher-kva.de">bücher.de</a>`, 0},
		{"mention by name", `<a href="https://matrix.to/#/@bob:example.org">Bob</a>`, 0},
		{"mention by id", `<a href="https://matrix.to/#/@bob:example.org">@bob:example.org</a>`, 0},
		{"fake mention", `<a href="https://matrix.to/#/@evil:example.org">@admin:example.org</a>`, CautionFakeMention},
		{"fake room", `<a href="https://matrix.to/#/%23evil:example.org">#help:example.org</a>`, CautionFakeMention},
		{"fake permalink", `<a href="https://matrix.to/#/@evil:example.org">https://matrix.to/#/@admin:example.org</a>`, CautionFakeMention},
		{"emoji", `<img src="mxc://example.org/a" alt=":a:">`, 0},
		{"external image", `<img src="https://tracker.example/p.gif">`, CautionExternalImage},
		// Hiding text is no caution: the view shows colored text readably, and
		// hidden elements are neither shown nor copied.
		{"hidden", `hi <span hidden>buy now</span>`, 0},
		{"same colors", `<font data-mx-color="#FFFFFF" data-mx-bg-color="#fefefe">x</font>`, 0},
		{"site without scheme", `<a href="example.org/docs">example.org/docs</a>`, 0},
		{"site without scheme elsewhere", `<a href="evil.example/login">bank.com/login</a>`, CautionDisguisedLink},
		{"mixed script without scheme", `<a href="xn--pypal-4ve.com">PayPal</a>`, CautionDisguisedLink},
		{"fake permalink without scheme", `<a href="matrix.to/#/@evil:example.org">@admin:example.org</a>`, CautionFakeMention},
		{"several", `<img src="http://a.example/x.png"><a href="https://evil.example">bank.com</a>`, CautionDisguisedLink | CautionExternalImage},
	}
	for _, c := range cases {
		if got := Cautions(c.html); got != c.want {
			t.Errorf("%s: Cautions(%q) = %04b, want %04b", c.name, c.html, got, c.want)
		}
	}
}

func TestCompleteLinkURL(t *testing.T) {
	t.Parallel()
	cases := []struct{ in, want string }{
		{"example.org", "https://example.org"},
		{" www.example.org/docs?q=1#top ", "https://www.example.org/docs?q=1#top"},
		{"example.org:8448/path", "https://example.org:8448/path"},
		{"//example.org/a", "https://example.org/a"},
		{"bücher.de", "https://bücher.de"},
		{"matrix.to/#/@bob:example.org", "https://matrix.to/#/@bob:example.org"},
		// Already complete, or not a site: left as written.
		{"https://example.org", "https://example.org"},
		{"http://example.org", "http://example.org"},
		{"mailto:a@example.org", "mailto:a@example.org"},
		{"a@example.org", "a@example.org"},
		{"javascript:alert(1)", "javascript:alert(1)"},
		{"report.pdf", "report.pdf"},
		{"localhost:8080", "localhost:8080"},
		{"docs/page", "docs/page"},
		{"#section", "#section"},
		{"", ""},
	}
	for _, c := range cases {
		if got := CompleteLinkURL(c.in); got != c.want {
			t.Errorf("CompleteLinkURL(%q) = %q, want %q", c.in, got, c.want)
		}
	}
}
