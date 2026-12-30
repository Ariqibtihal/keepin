package i18n

import (
	"net/url"
	"slices"
	"strings"
	"sync"
)

// Lang is an interface language, by its BCP 47 code: the value of
// settings.json's language.
type Lang string

const (
	ID  Lang = "id"
	EN  Lang = "en"
	ES  Lang = "es"
	RU  Lang = "ru"
	HI  Lang = "hi"
	PT  Lang = "pt-BR"
	ZH  Lang = "zh-CN"
	MS  Lang = "ms"
	VI  Lang = "vi"
	TH  Lang = "th"
	FIL Lang = "fil"
	JA  Lang = "ja"
	KO  Lang = "ko"
	DE  Lang = "de"
	FR  Lang = "fr"
	IT  Lang = "it"
	TR  Lang = "tr"
)

// Language is a language the interface can show.
type Language struct {
	Lang Lang
	// Name is its name in itself, as the language choice lists it.
	Name string
	// comma tells that decimals are written 3,2 rather than 3.2.
	comma bool
	// draft tells that no native speaker has read its texts yet: Settings
	// then asks for corrections. It goes once one has read them all.
	draft bool
	// texts makes its texts by catalog key (lang_<code>.go), at the first
	// use and once: only the language shown takes up memory. Indonesian and
	// English have none here: catalog holds both.
	texts func() map[string]string
}

// languages is the one place a language is registered, in the order the
// language choice shows. The first is the default.
var languages = []Language{
	{ID, "Bahasa Indonesia", true, false, nil},
	{EN, "English", false, false, nil},
	{ES, "Español", true, true, sync.OnceValue(spanish)},
	{RU, "Русский", true, true, sync.OnceValue(russian)},
	{HI, "हिन्दी", false, true, sync.OnceValue(hindi)},
	{PT, "Português (Brasil)", true, true, sync.OnceValue(portuguese)},
	{ZH, "简体中文", false, true, sync.OnceValue(chinese)},
	{MS, "Bahasa Melayu", false, true, sync.OnceValue(malay)},
	{VI, "Tiếng Việt", true, true, sync.OnceValue(vietnamese)},
	{TH, "ไทย", false, true, sync.OnceValue(thai)},
	{FIL, "Filipino", false, true, sync.OnceValue(filipino)},
	{JA, "日本語", false, true, sync.OnceValue(japanese)},
	{KO, "한국어", false, true, sync.OnceValue(korean)},
	{DE, "Deutsch", true, true, sync.OnceValue(german)},
	{FR, "Français", true, true, sync.OnceValue(french)},
	{IT, "Italiano", true, true, sync.OnceValue(italian)},
	{TR, "Türkçe", true, true, sync.OnceValue(turkish)},
}

// TranslationsComplete makes the tests of both apps fail for every text a
// language lacks. While it is false they only count them, and the app
// shows the English text.
const TranslationsComplete = true

// Languages returns the languages of the interface, in the order to show.
func Languages() []Language { return append([]Language(nil), languages...) }

// Parse returns the language of a setting, Indonesian by default.
func Parse(s string) Lang {
	for _, l := range languages {
		if strings.EqualFold(s, string(l.Lang)) {
			return l.Lang
		}
	}
	return languages[0].Lang
}

// Best returns the language for someone who reads those of tags, BCP 47 tags
// of the system's with the preferred one first: English when Keepin speaks
// none of them, and Indonesian, its own, when there are no tags.
func Best(tags []string) Lang {
	for _, tag := range tags {
		parts := strings.Split(strings.ToLower(strings.ReplaceAll(tag, "_", "-")), "-")
		switch parts[0] {
		case "in": // what Java calls Indonesian
			return ID
		case "tl":
			parts[0] = "fil"
		case "zh":
			// Written in the traditional characters, which are not these.
			if slices.ContainsFunc(parts, func(p string) bool { return p == "hant" || p == "tw" || p == "hk" || p == "mo" }) {
				continue
			}
		}
		for _, l := range languages {
			if base, _, _ := strings.Cut(string(l.Lang), "-"); base == parts[0] {
				return l.Lang
			}
		}
	}
	if len(tags) == 0 {
		return languages[0].Lang
	}
	return EN
}

// of returns lang's entry, Indonesian's for a language there is none of.
func of(lang Lang) *Language {
	for i := range languages {
		if languages[i].Lang == lang {
			return &languages[i]
		}
	}
	return &languages[0]
}

// Draft reports a language whose texts wait for a native speaker's eye, and
// Corrections is where to send what reads wrong in it.
func Draft(lang Lang) bool { return of(lang).draft }

func Corrections(lang Lang) string {
	return "https://github.com/fraxzu/keepin/issues/new?template=translation.yml&language=" + url.QueryEscape(Name(lang))
}

// text is l's own text of key, "" where it has none.
func (l *Language) text(key string) string {
	if l.texts == nil {
		return ""
	}
	return l.texts()[key]
}

// Name returns the name of lang in itself.
func Name(lang Lang) string { return of(lang).Name }
