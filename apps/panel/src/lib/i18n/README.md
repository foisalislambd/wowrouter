# Panel i18n

Lightweight, dependency-free i18n for the panel. No new packages.

## How it works

- `en.ts` is the source of truth: 69 keys (sidebar nav + sections, common
  actions, language/sidebar settings, observability labels). It is bundled
  with the main chunk and is the per-key fallback for every other locale.
- `locales/<code>.ts` bundles are lazy-loaded via dynamic `import()`, one
  small chunk per language, only when that language is selected/detected.
- `index.tsx` exports `I18nProvider`, `useI18n()` (`{ locale, setLocale, t }`),
  the `LOCALES` registry, and `translate()`/`detectLocale()` helpers.
- `t(key, vars)` interpolates `{name}` placeholders, e.g.
  `t("settings.requestLogs", { count: 12 })`.
- Choice persists in `localStorage` under **`wowrouter-locale`**. First visit
  detects from `navigator.languages` (primary subtag, so `bn-BD` → `bn`,
  `zh-Hans` → `zh`), else English.
- `<html lang>` and `<html dir>` follow the locale; `ar` (and `fa`/`he`/`ur`
  if added later) get `dir="rtl"`. Note: the panel layout itself is not yet
  fully RTL-mirrored — the attribute is set honestly, layout mirroring is
  follow-up work.
- Language picker lives in Settings (`SettingsPage`).

## Coverage (of the 69 extracted keys)

| Locale | Coverage | Notes |
| --- | --- | --- |
| en | 69/69 (100%) | source |
| bn (বাংলা) | 69/69 (100%) | complete |
| es, fr, de, pt, ru, ja, ko, zh, hi, ar, id, tr | 39/69 (57%) each | nav, sections, core actions, language label; settings hints + observability strings fall back to English |

This is deliberately partial: only strings actually wired through `t()` are
extracted (sidebar, header aria-labels, Settings language/sidebar section,
Health observability section, auth loading). The rest of the panel is still
hard-coded English; extract page by page by adding keys to `en.ts` first,
then translating. Missing keys never blank the UI — they show English.

## Adding a language

1. Add the code to `LocaleCode`, `LOCALES`, and `loaders` in `index.tsx`.
2. Create `locales/<code>.ts` default-exporting a `Messages` object
   (any subset of keys; copy `locales/es.ts` as the shape).
3. If it is RTL, add the code to `rtlCodes` (ar/fa/he/ur already there).
