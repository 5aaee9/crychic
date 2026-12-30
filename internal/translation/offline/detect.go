// Copyright (C) 2026 Crychic Contributors
// SPDX-License-Identifier: AGPL-3.0-or-later

package offline

import (
	"errors"
	"strings"
	"unicode"

	"github.com/abadojack/whatlanggo"
	"golang.org/x/text/unicode/norm"
)

var (
	ErrUndetectedLanguage = errors.New("offline: could not detect source language")
	ErrAmbiguousChinese   = errors.New("offline: could not distinguish Simplified and Traditional Chinese")
)

const minDetectionConfidence = 0.25

// whatlangToMozilla maps whatlanggo language enums to Mozilla translations-models-v2
// codes for all non-CJK languages supported by both.
var whatlangToMozilla = map[whatlanggo.Lang]string{
	whatlanggo.Afr: "af",
	whatlanggo.Arb: "ar",
	whatlanggo.Azj: "az",
	whatlanggo.Bel: "be",
	whatlanggo.Ben: "bn",
	whatlanggo.Bul: "bg",
	whatlanggo.Ces: "cs",
	whatlanggo.Dan: "da",
	whatlanggo.Deu: "de",
	whatlanggo.Ell: "el",
	whatlanggo.Eng: "en",
	whatlanggo.Est: "et",
	whatlanggo.Fin: "fi",
	whatlanggo.Fra: "fr",
	whatlanggo.Guj: "gu",
	whatlanggo.Heb: "he",
	whatlanggo.Hin: "hi",
	whatlanggo.Hrv: "hr",
	whatlanggo.Hun: "hu",
	whatlanggo.Ind: "id",
	whatlanggo.Ita: "it",
	whatlanggo.Kan: "kn",
	whatlanggo.Lav: "lv",
	whatlanggo.Lit: "lt",
	whatlanggo.Mal: "ml",
	whatlanggo.Mar: "mr",
	whatlanggo.Nld: "nl",
	whatlanggo.Nno: "nn",
	whatlanggo.Nob: "nb",
	whatlanggo.Pes: "fa",
	whatlanggo.Pol: "pl",
	whatlanggo.Por: "pt",
	whatlanggo.Ron: "ro",
	whatlanggo.Rus: "ru",
	whatlanggo.Slv: "sl",
	whatlanggo.Spa: "es",
	whatlanggo.Srp: "sr",
	whatlanggo.Swe: "sv",
	whatlanggo.Tam: "ta",
	whatlanggo.Tel: "te",
	whatlanggo.Tgl: "tl",
	whatlanggo.Tha: "th",
	whatlanggo.Tur: "tr",
	whatlanggo.Uig: "ug",
	whatlanggo.Ukr: "uk",
	whatlanggo.Urd: "ur",
	whatlanggo.Vie: "vi",
}

var mozillaToWhatlang = func() map[string]whatlanggo.Lang {
	rev := make(map[string]whatlanggo.Lang, len(whatlangToMozilla))
	for wl, code := range whatlangToMozilla {
		rev[code] = wl
	}
	return rev
}()

// defaultDetectLangs limits whatlanggo's Latin-script competition to major
// languages unless the caller supplies additional installed languages. This
// prevents rare UDHR profiles (e.g. Latin Uyghur or Afrikaans) from diluting
// confidence on ordinary German or English chat messages.
var defaultDetectLangs = []whatlanggo.Lang{
	// Built-in Crychic UI non-CJK languages.
	whatlanggo.Eng, whatlanggo.Fra, whatlanggo.Deu, whatlanggo.Spa,
	whatlanggo.Por, whatlanggo.Rus, whatlanggo.Ita, whatlanggo.Arb,
	whatlanggo.Hin, whatlanggo.Tha, whatlanggo.Vie, whatlanggo.Ind,
	whatlanggo.Nld, whatlanggo.Pol, whatlanggo.Tur, whatlanggo.Ukr,
	// Non-Latin languages whose scripts do not collide with Latin profiles.
	whatlanggo.Pes, whatlanggo.Heb, whatlanggo.Ell, whatlanggo.Ben,
	whatlanggo.Guj, whatlanggo.Kan, whatlanggo.Mal, whatlanggo.Mar,
	whatlanggo.Tam, whatlanggo.Tel, whatlanggo.Urd, whatlanggo.Bul,
	whatlanggo.Bel, whatlanggo.Srp, whatlanggo.Uig,
}

var defaultDetectWhitelist = func() map[whatlanggo.Lang]bool {
	wl := make(map[whatlanggo.Lang]bool, len(defaultDetectLangs))
	for _, lang := range defaultDetectLangs {
		wl[lang] = true
	}
	return wl
}()

// shortLatinWords maps unambiguous common chat words/greetings to their
// language when a short Latin message has too few trigrams for whatlanggo.
var shortLatinWords = map[string]string{
	"hello": "en", "thanks": "en", "thank": "en", "please": "en", "morning": "en",
	"evening": "en", "goodbye": "en", "sorry": "en", "welcome": "en", "world": "en",
	"guten": "de", "danke": "de", "bitte": "de", "tschüss": "de", "hallo": "de",
	"bonjour": "fr", "bonsoir": "fr", "merci": "fr", "salut": "fr", "voilà": "fr",
	"hola": "es", "gracias": "es", "buenos": "es", "buenas": "es", "adiós": "es",
	"obrigado": "pt", "obrigada": "pt", "olá": "pt", "tudo": "pt",
	"ciao": "it", "grazie": "it", "buongiorno": "it", "prego": "it",
	"bedankt": "nl", "goedemorgen": "nl", "alsjeblieft": "nl",
	"cześć": "pl", "dziękuję": "pl", "proszę": "pl", "dzień": "pl",
	"merhaba": "tr", "teşekkür": "tr", "teşekkürler": "tr", "günaydın": "tr",
	"terima": "id", "kasih": "id", "selamat": "id",
	"chào": "vi", "cảm": "vi", "không": "vi",
}

// Simplified-only characters that do not appear in standard Traditional Chinese.
const hansOnlyChars = "" +
	"们这个为说来时会对话过还国学经现进动开点问题实长样无给关体电机车见听买卖读写语谢请让认识记试该译" +
	"爱欢乐难离虽双网络线级组织继续统维练红绿蓝约纯纸终绍细绝编缩总联声职脑脸脚胜万与专业东两严临义" +
	"书乱争亲亿仅从价众优传伤备储儿党兴养军农凭击则刚创删剧劝办务劳势区医华协单卫厂历压厌厕厨县参变" +
	"号吗员响团园围图圆圣场坏块坚墙处头奖妇妈娱婴孙宝审宪宽宾将寻导层属岁岛币师带帮广庆应废异弃张归" +
	"当录彻忆忧怀态恋恶恼惊惯愿懒戏战执扩扫扬扰抢护报担拥择挂挡挤挥损换据摆摄敌数断旧显暂术杀杂权条" +
	"极构标树档桥检楼欧残毕气汇汉汤沟湿湾满滤灵灾炉烂烦烧热爷牵犹状独狮狱猎献环画畅疗疯盐监盖盘尽确" +
	"码砖硕础碍礼种积称穷竞笔筑简签筹篮类粮紧纳纵纷纺继续绪综缓缘缝缴罚罢聪肃肠肤肾肿胀胆胶舰舱节苹" +
	"荣获营虑补装裤观规视觉览触计订讨议讯讲许论设访证评诉词诗诚询详误诸诺课谁调谅谈谋谨谱贝负贡财责" +
	"贤败账货质贪贫购贯贱贴贵贷贸费贺贼资赏赔赖赛赞赠赢赶趋跃轨转轮软轻载较辅辆辈辉辑输辞辩边达迁迈" +
	"运远违连迟适选递逻遗遥邮邻酿释针钉钙钞钢钥钩钱钻铁铃铅铜铝铭银铸铺链销锁锅锋错锦键镜门闪闭闯闲" +
	"间闷闹闻阁阅队阳阴阵阶际陆险随隐雾韩韵页顶项顺须顽顾顿颁预领颇频颗额颜风飘飞饥饭饮饰饱饼馆马驱" +
	"驳驻驾验骑骗骤鱼鲜鸟鸡鸣鸭麦齐齿龄龙龟么"

// Traditional-only characters that do not appear in standard Simplified Chinese.
// Includes Traditional forms whose Simplified counterparts are shared (e.g. 後/臺/麵).
const hantOnlyChars = "" +
	"們這個為說來時會對話過還國學經現進動開點問題實長樣無給關體電機車見聽買賣讀寫語謝請讓認識記試該譯" +
	"愛歡樂難離雖雙網絡線級組織繼續統維練紅綠藍約純紙終紹細絕編縮總聯聲職腦臉腳勝萬與專業東兩嚴臨義" +
	"書亂爭親億僅從價眾優傳傷備儲兒黨興養軍農憑擊則剛創刪劇勸辦務勞勢區醫華協單衛廠歷曆壓厭廁廚縣參變" +
	"號嗎員響團園圍圖圓聖場壞塊堅牆處頭獎婦媽娛嬰孫寶審憲寬賓將尋導層屬歲島幣師帶幫廣慶應廢異棄張歸" +
	"當錄徹憶憂懷態戀惡惱驚慣願懶戲戰執擴掃揚擾搶護報擔擁擇掛擋擠揮損換據擺攝敵數斷舊顯暫術殺雜權條" +
	"極構標樹檔橋檢樓歐殘畢氣匯漢湯溝濕灣滿濾靈災爐爛煩燒熱爺牽猶狀獨獅獄獵獻環畫暢療瘋鹽監蓋盤盡確" +
	"碼磚碩礎礙禮種積稱窮競筆築簡簽籌籃類糧緊納縱紛紡繼續緒綜緩緣縫繳罰罷聰肅腸膚腎腫脹膽膠艦艙節蘋" +
	"榮獲營慮補裝褲觀規視覺覽觸計訂討議訊講許論設訪證評訴詞詩誠詢詳誤諸諾課誰調諒談謀謹譜貝負貢財責" +
	"賢敗賬貨質貪貧購貫賤貼貴貸貿費賀賊資賞賠賴賽讚贈贏趕趨躍軌轉輪軟輕載較輔輛輩輝輯輸辭辯邊達遷邁" +
	"運遠違連遲適選遞邏遺遙郵鄰釀釋針釘鈣鈔鋼鑰鉤錢鑽鐵鈴鉛銅鋁銘銀鑄鋪鏈銷鎖鍋鋒錯錦鍵鏡門閃閉闖閒" +
	"間悶鬧聞閣閱隊陽陰陣階際陸險隨隱霧韓韻頁頂項順須頑顧頓頒預領頗頻顆額顏風飄飛飢飯飲飾飽餅館馬驅" +
	"駁駐駕驗騎騙驟魚鮮鳥雞鳴鴨麥齊齒齡龍龜麼" +
	"發後臺麵雲髮鍾繫準複隻裡穀製劃豐醜葉範蘇採捨餘幾強藝藥羅習脈騰穩靜黃決淨凍減曬"

var (
	hansOnlySet = makeRuneSet(hansOnlyChars)
	hantOnlySet = makeRuneSet(hantOnlyChars)
)

func makeRuneSet(s string) map[rune]struct{} {
	set := make(map[rune]struct{}, len(s)/3)
	for _, r := range s {
		set[r] = struct{}{}
	}
	return set
}

// DetectLanguage identifies the source language of text as a Mozilla/BCP 47 code.
// Extra installed language codes may be passed so rarer Latin languages installed
// by the user participate in detection. CJK languages are separated strictly
// without mapping Traditional Chinese onto Simplified Chinese.
func DetectLanguage(text string, extraLangs ...string) (string, error) {
	cleaned := stripNonProseTokens(text)
	if cleaned == "" {
		return "", ErrUndetectedLanguage
	}

	var kana, hangul, han, otherLetters int
	var hansHits, hantHits int
	for _, r := range cleaned {
		switch {
		case isKana(r):
			kana++
		case unicode.Is(unicode.Hangul, r):
			hangul++
		case unicode.Is(unicode.Han, r):
			han++
			if _, ok := hansOnlySet[r]; ok {
				hansHits++
			}
			if _, ok := hantOnlySet[r]; ok {
				hantHits++
			}
		case unicode.IsLetter(r):
			otherLetters++
		}
	}

	if kana > 0 {
		return "ja", nil
	}
	if hangul > 0 && hangul >= han {
		return "ko", nil
	}
	if han > 0 && han*2 >= otherLetters {
		return classifyChineseScript(hansHits, hantHits)
	}
	if otherLetters == 0 {
		return "", ErrUndetectedLanguage
	}

	opts := buildDetectOptions(extraLangs)
	info := whatlanggo.DetectWithOptions(cleaned, opts)
	if info.Script == unicode.Latin && otherLetters < 20 {
		if lang, ok := detectShortLatin(cleaned); ok {
			return lang, nil
		}
	}
	code, ok := whatlangToMozilla[info.Lang]
	if !ok {
		return "", ErrUndetectedLanguage
	}
	if info.Script == unicode.Latin && !info.IsReliable() && !hasNonASCIILatin(cleaned) {
		if fallback, ok := detectInstalledLatin(cleaned, code, extraLangs); ok {
			return fallback, nil
		}
	}
	if info.Confidence < minDetectionConfidence {
		if info.Script == unicode.Latin {
			if lang, ok := detectShortLatin(cleaned); ok {
				return lang, nil
			}
		}
		return "", ErrUndetectedLanguage
	}
	return code, nil
}

// HasNoProse reports whether text contains no translatable prose after
// stripping URLs, Matrix identifiers, and slash-command tokens.
func HasNoProse(text string) bool {
	cleaned := stripNonProseTokens(text)
	if cleaned == "" {
		return true
	}
	return strings.IndexFunc(cleaned, unicode.IsLetter) < 0
}

func hasNonASCIILatin(s string) bool {
	for _, r := range s {
		if r > unicode.MaxASCII && unicode.Is(unicode.Latin, r) {
			return true
		}
	}
	return false
}

// detectInstalledLatin resolves unreliable pure-ASCII Latin detections (such as
// short English commands/bot help text misclassified as French due to shared
// loanwords) by restricting competition to built-in English plus any installed
// Latin languages.
func detectInstalledLatin(cleaned, detected string, extraLangs []string) (string, bool) {
	if detected == PivotLanguage {
		return PivotLanguage, true
	}
	wl := map[whatlanggo.Lang]bool{whatlanggo.Eng: true}
	for _, code := range extraLangs {
		norm, err := NormalizeLanguage(code)
		if err != nil {
			continue
		}
		if norm == detected {
			return "", false
		}
		if lang, ok := mozillaToWhatlang[norm]; ok {
			wl[lang] = true
		}
	}
	if len(wl) == 1 {
		return PivotLanguage, true
	}
	info := whatlanggo.DetectWithOptions(cleaned, whatlanggo.Options{Whitelist: wl})
	if code, ok := whatlangToMozilla[info.Lang]; ok && info.Confidence >= minDetectionConfidence {
		return code, true
	}
	return PivotLanguage, true
}

func buildDetectOptions(extraLangs []string) whatlanggo.Options {
	if len(extraLangs) == 0 {
		return whatlanggo.Options{Whitelist: defaultDetectWhitelist}
	}
	wl := make(map[whatlanggo.Lang]bool, len(defaultDetectWhitelist)+len(extraLangs))
	for k, v := range defaultDetectWhitelist {
		wl[k] = v
	}
	for _, code := range extraLangs {
		norm, err := NormalizeLanguage(code)
		if err != nil {
			continue
		}
		if lang, ok := mozillaToWhatlang[norm]; ok {
			wl[lang] = true
		}
	}
	return whatlanggo.Options{Whitelist: wl}
}

func detectShortLatin(text string) (string, bool) {
	var matched string
	for _, raw := range strings.Fields(text) {
		word := strings.TrimFunc(strings.ToLower(raw), func(r rune) bool {
			return !unicode.IsLetter(r)
		})
		if word == "" {
			continue
		}
		lang, ok := shortLatinWords[word]
		if !ok {
			continue
		}
		if matched != "" && matched != lang {
			return "", false
		}
		matched = lang
	}
	return matched, matched != ""
}

func classifyChineseScript(hansHits, hantHits int) (string, error) {
	switch {
	case hansHits > 0 && hantHits == 0:
		return "zh-Hans", nil
	case hantHits > 0 && hansHits == 0:
		return "zh-Hant", nil
	case hansHits > 0 && hansHits >= 3*hantHits:
		return "zh-Hans", nil
	case hantHits > 0 && hantHits >= 3*hansHits:
		return "zh-Hant", nil
	default:
		return "", ErrAmbiguousChinese
	}
}

func isKana(r rune) bool {
	return unicode.Is(unicode.Hiragana, r) ||
		unicode.Is(unicode.Katakana, r) ||
		(r >= 0xFF66 && r <= 0xFF9F)
}

// stripNonProseTokens removes URLs, Matrix identifiers, and slash commands so
// embedded ASCII tokens do not skew short-message language detection.
func stripNonProseTokens(text string) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	kept := make([]string, 0, len(fields))
	for _, f := range fields {
		lower := strings.ToLower(f)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") {
			continue
		}
		if (strings.HasPrefix(f, "@") || strings.HasPrefix(f, "#") || strings.HasPrefix(f, "!")) && strings.Contains(f, ":") {
			continue
		}
		if strings.HasPrefix(f, "/") && len(f) > 1 && (f[1] >= 'a' && f[1] <= 'z' || f[1] >= 'A' && f[1] <= 'Z') {
			continue
		}
		kept = append(kept, f)
	}
	return strings.Join(kept, " ")
}

// NormalizeInput converts halfwidth katakana spans (U+FF61..U+FF9F) via NFKC
// before sending text to bergamot-go, whose SentencePiece tokenizer skips
// precompiled_charsmap normalization. Other characters are left untouched.
func NormalizeInput(text string) string {
	hasHalfwidth := false
	for _, r := range text {
		if r >= 0xFF61 && r <= 0xFF9F {
			hasHalfwidth = true
			break
		}
	}
	if !hasHalfwidth {
		return text
	}

	var out strings.Builder
	out.Grow(len(text))
	var run strings.Builder
	flush := func() {
		if run.Len() > 0 {
			out.WriteString(norm.NFKC.String(run.String()))
			run.Reset()
		}
	}
	for _, r := range text {
		if r >= 0xFF61 && r <= 0xFF9F {
			run.WriteRune(r)
		} else {
			flush()
			out.WriteRune(r)
		}
	}
	flush()
	return out.String()
}
