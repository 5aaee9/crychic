---
name: crychic-i18n
description: Add or change Crychic's localized strings, or add a new language, including languages nobody on the team reads. Covers catalog mechanics in internal/locales and a research, translate, and review workflow that makes LLM translations idiomatic and consistent.
---

# Crychic i18n

Copy style for the English source (tone, no em dashes, no jargon) lives in the crychic-ui skill.

## Catalog mechanics
- Catalogs: `internal/locales/<lang>.yaml`, one per BCP 47 tag (`ja`, `zh-Hant`, `pt-BR`). `en` is the source (`cmd/crychic/nsgo.yaml`).
- `catalog_gen.go` is generated; never edit it. Regenerate after any catalog edit: `(cd cmd/crychic && go tool nsgo i18n)`. It validates ICU syntax and placeholders and warns about plural cases the language never uses or lacks.
- A new language is one new YAML file. Language lists (including macOS `CFBundleLocalizations`) derive from file names.
- `en.yaml` entries are `key: text`, or `message` + `description` when the text is ambiguous out of context. Translations are always plain `key: text`.
- Keys: lowerCamelCase with an area prefix already in use (`settings`, `room`, `call`, `msg`, ...).
- Every key exists in every catalog. Add, rename, or remove a key in all catalogs in the same commit.
- Go: `locales.X(cx, args...)`; `msgs := locales.For(cx)` for several; labels that follow live language changes are `func() string`; `locales.In(lang)` for a specific language.
- One message per sentence, with placeholders. Never concatenate messages or splice fragments in Go; word order differs across languages.
- Plurals use the target language's CLDR categories (for example `ja`, `zh`: `other` only; `ru`: `one few many other`; `ar`: six). Dates, numbers, lists, and units use ICU arguments or `nsgo/i18n` helpers.

## Translating into a language nobody here reads
### 1. Language profile (once per language)
Create `languages/<lang>.md` in this skill's directory with only rules: Register, Typography, Glossary (English, term, rejected terms). No sources, counts, or rationale. Derive it from:
- **Style guide**: the [Microsoft localization style guide](https://learn.microsoft.com/globalization/reference/microsoft-style-guides) for the language, plus a national one when it exists (for example the JTF 日本語標準スタイルガイド for `ja`). Extract only UI-relevant rules: register (polite or plain, formal or informal address), button and title form, punctuation, spacing between scripts, long vowel marks, capitalization, quotation marks, ellipsis.
- **Platform terms**: Microsoft Terminology, Apple and GNOME/KDE glossaries for that language.
- **Toolkit terms**: `refs/nsgo/*/locales/<lang>.yaml`; Crychic matches them.
- **Matrix terms**: established Matrix clients' translations for the language: Element Web, Element X, FluffyChat, Fractal (GitHub sources or translate.element.io), and `refs/matrix-spec/data-definitions/sas-emoji-v1-i18n/<lang>.json`. Record the majority choice for room, space, homeserver, session, device, verification, cross-signing, recovery key, DM, mention, reaction, thread, encryption.
Translations follow the glossary and never re-decide a term.

### 2. Translate
- Work in batches by key prefix (one feature area), so related strings stay consistent.
- For each key, give the model: the English text, its `description`, and the role in the UI found by reading the call site (button, title, toast, row subtitle, tooltip, menu item).
- Include the language profile and 10 to 20 already approved strings from the same catalog as style examples.
- Translate the meaning and intent the user should get. Do not copy English structure, punctuation, or capitalization.
- Keep placeholders verbatim; move them wherever the grammar needs them.

### 3. Review (fresh context)
Run review in a separate subagent that did not translate. It gets the English, the translation, the UI role, and the profile, and reports errors in MQM categories:
- **Accuracy**: mistranslation, omission, addition.
- **Terminology**: differs from the glossary or from NSGo's catalog.
- **Fluency**: grammar, unnatural phrasing, literal calques.
- **Style**: wrong register, inconsistent forms between similar keys.
- **Locale conventions**: punctuation, spacing, numbers, plural categories.
Back-translation is only one input to the review.
Fix reported errors, then rerun the review on changed keys until it reports none of severity major or higher.

### 4. Check in context
- Pseudo-locale for clipped text: `--nsgo-lang=en-XA`.
- Run the app in the new language through the crychic-vm skill and inspect screenshots of the main views and dialogs for truncation, wrapping, and wrong line breaks.

## Verify
- `(cd cmd/crychic && go tool nsgo i18n)` passes with no plural or placeholder warnings for the touched languages.
- `nix build --no-link .#checks.x86_64-linux.go-test-core` (`internal/locales` tests, including the em dash check).
- Key parity for each catalog against `en` prints nothing:
  `diff <(grep -o '^[A-Za-z0-9]*:' internal/locales/en.yaml | sort) <(grep -o '^[A-Za-z0-9]*:' internal/locales/<lang>.yaml | sort)`
