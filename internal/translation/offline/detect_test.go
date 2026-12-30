// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"errors"
	"testing"
)

func TestChineseRuneSetsDisjoint(t *testing.T) {
	for r := range hansOnlySet {
		if _, dup := hantOnlySet[r]; dup {
			t.Errorf("rune %q (U+%04X) appears in both hansOnlySet and hantOnlySet", r, r)
		}
	}
}

func TestDetectLanguageCJK(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"我们明天早上可以在车站见面吗？", "zh-Hans"},
		{"请把文件发到 https://example.org/test-english-slug ，谢谢！", "zh-Hans"},
		{"这个 PR 已经准备好合并了", "zh-Hans"},
		{"我們明天早上可以在車站見面嗎？", "zh-Hant"},
		{"這個軟體會自動下載翻譯模型，非常方便。", "zh-Hant"},
		{"請問這臺電腦的後臺程式怎麼關閉？", "zh-Hant"},
		{"明日の朝、駅で会えますか？", "ja"},
		{"ﾊﾛｰﾜｰﾙﾄﾞ、東京駅で会いましょう", "ja"},
		{"내일 아침 역에서 만날 수 있을까요?", "ko"},
	}
	for _, tc := range tests {
		got, err := DetectLanguage(tc.text)
		if err != nil {
			t.Errorf("DetectLanguage(%q) error: %v", tc.text, err)
			continue
		}
		if got != tc.want {
			t.Errorf("DetectLanguage(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestDetectLanguageAmbiguousChineseReturnsError(t *testing.T) {
	// Every character here is identical between Simplified and Traditional Chinese.
	ambiguous := []string{
		"明天早上去工作",
		"你好",
		"今天下雨了",
	}
	for _, text := range ambiguous {
		got, err := DetectLanguage(text)
		if !errors.Is(err, ErrAmbiguousChinese) {
			t.Errorf("DetectLanguage(%q) = (%q, %v), want ErrAmbiguousChinese", text, got, err)
		}
	}
}

func TestDetectLanguageNonCJK(t *testing.T) {
	tests := []struct {
		text string
		want string
	}{
		{"Hello", "en"},
		{"Hello world", "en"},
		{"Good morning", "en"},
		{"Guten Tag", "de"},
		{"Can we meet at the station tomorrow morning?", "en"},
		{"Guten Morgen, können wir uns morgen am Bahnhof treffen?", "de"},
		{"Bonjour, pouvons-nous nous retrouver demain matin à la gare ?", "fr"},
		{"Hola, ¿podemos encontrarnos mañana por la mañana en la estación?", "es"},
		{"Привет, мы можем встретиться завтра утром на вокзале?", "ru"},
		{"Привіт, чи можемо ми зустрітися завтра вранці на вокзалі?", "uk"},
		{"مرحبا، هل يمكننا الالتقاء غدا صباحا في المحطة؟", "ar"},
		{"سلام، آیا می‌توانیم فردا صبح در ایستگاه همدیگر را ببینیم؟", "fa"},
		{"สวัสดีครับ พรุ่งนี้เช้าเจอกันที่สถานีได้ไหมครับ", "th"},
		{"Xin chào, sáng mai chúng ta có thể gặp nhau ở nhà ga không?", "vi"},
	}
	for _, tc := range tests {
		got, err := DetectLanguage(tc.text)
		if err != nil {
			t.Errorf("DetectLanguage(%q) error: %v", tc.text, err)
			continue
		}
		if got != tc.want {
			t.Errorf("DetectLanguage(%q) = %q, want %q", tc.text, got, tc.want)
		}
	}
}

func TestDetectLanguageEmptyAndNonProse(t *testing.T) {
	for _, text := range []string{"", "   ", "12345 !!!", "https://example.org/foo", "@alice:example.org", "/issue", "/join #room:example.org"} {
		if got, err := DetectLanguage(text); !errors.Is(err, ErrUndetectedLanguage) {
			t.Errorf("DetectLanguage(%q) = (%q, %v), want ErrUndetectedLanguage", text, got, err)
		}
		if !HasNoProse(text) {
			t.Errorf("HasNoProse(%q) = false, want true", text)
		}
	}
}

func TestDetectLanguageSlashCommandAndBotHelpASCIIEnglish(t *testing.T) {
	const botHelp = "Usage:\n/issue A short title\n/issue A short title (newline) description\n/issue \"A title\" \"A description\""
	got, err := DetectLanguage(botHelp, "zh-Hans")
	if err != nil {
		t.Fatalf("DetectLanguage(botHelp) error: %v", err)
	}
	if got != "en" {
		t.Fatalf("DetectLanguage(botHelp) = %q, want en", got)
	}
	// Genuine reliable French must still detect as French even when French is not installed.
	fr, err := DetectLanguage("Bonjour, pouvons-nous nous retrouver demain matin à la gare ?", "zh-Hans")
	if err != nil || fr != "fr" {
		t.Fatalf("DetectLanguage(fr) = (%q, %v), want fr", fr, err)
	}
}

func TestNormalizeInput(t *testing.T) {
	if got := NormalizeInput("ﾊﾛｰﾜｰﾙﾄﾞ、東京駅で9:30！"); got != "ハローワールド、東京駅で9:30！" {
		t.Fatalf("NormalizeInput halfwidth katakana = %q", got)
	}
	if got := NormalizeInput("ﾊﾟｿｺﾝ"); got != "パソコン" {
		t.Fatalf("NormalizeInput halfwidth dakuten = %q, want パソコン", got)
	}
	// Non-halfwidth text (including superscripts and URLs) must remain unchanged.
	unchanged := "2² = 4 https://example.org/a/b"
	if got := NormalizeInput(unchanged); got != unchanged {
		t.Fatalf("NormalizeInput altered non-katakana text: got %q, want %q", got, unchanged)
	}
}

func TestDetectLanguageWithExtraInstalledLang(t *testing.T) {
	got, err := DetectLanguage("Må vi mødes på stationen i morgen tidlig?", "da")
	if err != nil {
		t.Fatalf("DetectLanguage(da) err = %v", err)
	}
	if got != "da" {
		t.Fatalf("DetectLanguage(da) = %q, want da", got)
	}
}
