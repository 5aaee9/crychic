// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package mdmath

import (
	"reflect"
	"strings"
	"testing"

	"github.com/yuin/goldmark"
)

func TestFind(t *testing.T) {
	t.Parallel()
	md := goldmark.New(goldmark.WithExtensions(Extension))
	// want holds the source of each formula, a tab and its TeX.
	for _, tc := range []struct {
		name, source string
		display      bool
		want         []string
	}{
		{"inline", "a $x^2$ b", false, []string{"$x^2$\tx^2"}},
		{"punctuation", "($a$), $b$. $c$!", false, []string{"$a$\ta", "$b$\tb", "$c$\tc"}},
		{"between Han letters", "能量$E=mc^2$守恒", false, []string{"$E=mc^2$\tE=mc^2"}},
		{"Markdown in a formula", "$a_1 * b_1 * c$", false, []string{"$a_1 * b_1 * c$\ta_1 * b_1 * c"}},
		{"escaped sign inside", `$5\$ + x$`, false, []string{`$5\$ + x$` + "\t" + `5\$ + x`}},
		{"two signs within text", "a $$ x $$ b", false, []string{"$$ x $$\tx"}},
		{"amounts at both ends", "$5 is less than 6$", false, []string{"$5 is less than 6$\t5 is less than 6"}},

		{"display on one line", "$$ x $$", true, []string{"$$ x $$\tx"}},
		{"display on several lines", "$$\na\n- b\n$$", true, []string{"$$\na\n- b\n$$\ta\n- b"}},
		{"display with text beside the signs", "$$ a\n+ b $$", true, []string{"$$ a\n+ b $$\ta\n+ b"}},
		{"display after text", "text\n$$x$$\nmore", true, []string{"$$x$$\tx"}},
		{"display in a quote", "> $$\n> a\n> b\n> $$", true, []string{"$$\n> a\n> b\n> $$\ta\nb"}},
		{"display in a list", "- $$x$$\n- y", true, []string{"$$x$$\tx"}},
		{"formula in display text", `$$ x \text{ for $y$} $$`, true, []string{`$$ x \text{ for $y$} $$` + "\t" + `x \text{ for $y$}`}},

		{"amounts", "$5 and $6", false, nil},
		{"amounts with a code before", "US$5 or US$6", false, nil},
		{"variables", "$HOME/$USER and $PATH:$HOME", false, nil},
		{"shell prompts", "$ ls\n$ cd", false, nil},
		{"pattern", "^foo$|^bar$", false, nil},
		{"escaped", `\$x\$`, false, nil},
		{"code", "`$x$` and ```$y$```", false, nil},
		{"code block", "```\n$$\nx\n$$\n```", false, nil},
		{"empty", "$$ $$", false, nil},
		{"empty on several lines", "$$\n$$", false, nil},
		{"never closed", "$$$ big sale\n\n$$ today", false, nil},
		{"blank line inside", "$$ a\n\nb $$", false, nil},
		{"blank quoted line inside", "> $$ a\n>\n> b $$", false, nil},
		{"closed outside its quote", "> $$\n> x\n$$", false, nil},
		{"closed outside its list item", "* $$\n0$$", false, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			var got []string
			for _, f := range Find(md, tc.source) {
				got = append(got, tc.source[f.Start:f.Stop]+"\t"+f.TeX)
				if f.Display != tc.display {
					t.Errorf("%q is on lines of its own = %v, want %v", f.TeX, f.Display, tc.display)
				}
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Find(%q) = %q, want %q", tc.source, got, tc.want)
			}
		})
	}
}

func TestRender(t *testing.T) {
	t.Parallel()
	md := goldmark.New(goldmark.WithExtensions(Extension))
	for _, tc := range []struct{ source, want string }{
		{"a $x<y$ b", `<p>a <span data-mx-maths="x&lt;y"><code>x&lt;y</code></span> b</p>`},
		{"a\n$$\nx\ny\n$$\n**b**", "<p>a</p>\n<div data-mx-maths=\"x\ny\"><code>x<br/>y</code></div>\n<p><strong>b</strong></p>"},
		{"> $$x$$", "<blockquote>\n<div data-mx-maths=\"x\"><code>x</code></div>\n</blockquote>"},
		{"> $$\n> x\n\ny", "<blockquote>\n<p>$$\nx</p>\n</blockquote>\n<p>y</p>"},
		// The quote ends before the formula does.
		{"> $$\n> **x**\n$$", "<blockquote>\n<p>$$\n<strong>x</strong></p>\n</blockquote>\n<p>$$</p>"},
	} {
		var out strings.Builder
		if err := md.Convert([]byte(tc.source), &out); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(out.String()); got != tc.want {
			t.Errorf("Convert(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
}

func FuzzFind(f *testing.F) {
	for _, seed := range []string{"$x$", "$$\nx\n$$", "> $$ a\n> b $$", "- $$x$$", "\t$$x$$", "|$a$|\n|-|\n|$b$|", "$$\\", "a$$$$"} {
		f.Add(seed)
	}
	md := goldmark.New(goldmark.WithExtensions(Extension))
	f.Fuzz(func(t *testing.T, source string) {
		last := 0
		for _, formula := range Find(md, source) {
			if formula.Start < last || formula.Stop <= formula.Start || formula.Stop > len(source) {
				t.Fatalf("formula %+v out of order or bounds in %q", formula, source)
			}
			if s := source[formula.Start:formula.Stop]; s[0] != '$' || strings.TrimSpace(formula.TeX) == "" {
				t.Fatalf("formula %+v is %q in %q", formula, s, source)
			}
			last = formula.Stop
		}
	})
}
