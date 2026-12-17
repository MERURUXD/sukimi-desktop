# Contributing to Sukimi Desktop

## Run the tests

Install Git and the Go version specified in [go.mod](go.mod). From the repository root:

- Fast feedback: `go run ./internal/tools/testall -quick`
- Full suite before opening a PR: `go run ./internal/tools/testall`
- One test: `go run ./internal/tools/testall -run '^TestConnectAndSignInByLocale$'`
- Race detection: `go run ./internal/tools/testall -race` (requires cgo and a C compiler).

The runner also checks Go formatting, Go and MyGo vet results, and the generated
message catalog. With `-run`, only matching top-level tests in `internal/app` run;
the static checks still run. `-quick` and `-race` skip tests marked with `heavyTest(t)`.
Add `-race-heavy` to `-race` to include them, or use `-n 2` to limit app test workers.

The app tests use MyGo's offscreen Tester, temporary directories and fake
Suwayomi or Shiki services. You do not need a Chinese desktop, a real server,
a manga collection, or an account. Keep UI tests serial within each process
because MyGo shares state. The runner shards them across processes. Offscreen
tests do not replace testing native dialogs, WidgetKit or the Touch Bar on
supported hardware.

## Work with localized tests

- In a functional test, locate controls by a stable identifier, a semantic query,
  or the message catalog for the test's chosen locale. The standard fixture
  begins in the source locale (Simplified Chinese); `zh.NavLibrary()` is a selector,
  not a requirement on the contributor's system language.
- When testing another locale, set both the Tester locale and the app's locale
  callback if background work formats messages; see
  [the connection and sign-in test](internal/app/language_test.go).
- Assert translated copy independently when copy or formatting is what the test
  checks. Keep deliberately Chinese titles, chapter names and server messages
  as fixture data; they prove the app does not translate someone else's content.
- Write test failure messages, skip reasons, and wait descriptions in concise
  English. Include useful context, especially what was expected and what actually
  happened. Keep the original text of fixture values and localized copy quoted in
  diagnostics. Translate legacy comments when touching relevant code, not in bulk.

For app copy, update `locales/zh-Hans.json` and `locales/en.json` together. Run
`go tool mygo generate` and `go tool mygo i18n check -generated`. Never edit the
generated Go file by hand.

See [AGENTS.md](AGENTS.md) for repository rules and PR conventions (including
the current convention of Chinese PR titles and descriptions). Keep real
credentials, server URLs and library data out of public changes and reports.
