# Contributing to Sukimi Desktop

Sukimi Desktop is a native manga client for Windows and macOS, built with Go
and MyGo. The repository rules are in [AGENTS.md](AGENTS.md) (Chinese).
For UI work, start with the [English design overview](design/overview.en.md).

## Get the source and run the demo

Install Git and the Go version specified in [go.mod](go.mod). MyGo and
genqlient are pinned Go tools in the module; there is no separate CLI to install.

```sh
git clone https://github.com/MERURUXD/sukimi-desktop.git
cd sukimi-desktop
git status --short
git switch -c fix/short-description
go version
```

If you do not have write access to the repository, fork it first and substitute
your fork URL in the clone command.

To run the app against fictional data:

- macOS (shell): `SUKIMI_DEMO=1 go run .`
- Windows (PowerShell): set `$env:SUKIMI_DEMO = '1'`, then run `go run .`.
  After quitting, clear the variable with `Remove-Item Env:SUKIMI_DEMO`.

Demo mode starts a local fake server and uses a temporary profile instead of
your real configuration and credentials. Set `SUKIMI_DEMO_DATA` to use local
demo artwork; do not commit the artwork.

| If you are changing… | Start here |
| --- | --- |
| UI or user-facing behavior | [App code and tests](internal/app/) and [platform differences](internal/app/platform.go). [main.go](main.go) only starts the app. |
| Server integration | [Backend interfaces](internal/backend/), [connection setup](internal/connect/), and the [Suwayomi](internal/suwayomi/) and [Shiki](internal/shiki/) implementations. Expose features only when the backend supports them. |
| Localized copy | [Simplified Chinese](locales/zh-Hans.json) and [English](locales/en.json) message catalogs. |

## Keep test and user data separate

- Use fictional data with the [Suwayomi test server](internal/suwayomi/apitest/)
  or an in-process Shiki server. Do not write to a real server or trigger source
  fetches against real sites while testing.
- Do not ask for, enter, or save a user's password. Keep tokens and cookies
  out of logs, snapshots, and commits. Request logs record the operation,
  elapsed time, and outcome. Do not publish real server URLs, personal paths,
  or library contents.
- Preserve platform-encrypted refresh-token storage and atomic file replacement
  for configuration, tokens, offline copies, and progress. A failed read must
  not destroy the original. Keep data, caches, and late results from one
  session out of the next.
- Never force-add ignored local configs, audit notes, or measurements. Keep
  public docs, issues, and PRs understandable without private files.

## Run the tests

From the repository root:

| To… | Run |
| --- | --- |
| Get fast feedback, or check a review fix before pushing | `go run ./internal/tools/testall -quick` |
| Run the full suite before opening a PR | `go run ./internal/tools/testall` |
| Run one app test during development | `go run ./internal/tools/testall -run '^TestConnectAndSignInByLocale$'` |
| Check for races in shared logic, state, concurrency, persistence, or dependency changes, in addition to the full suite | `go run ./internal/tools/testall -race` (requires cgo and a C compiler) |

Rerun the full suite after review fixes involving animation, glass, Home
editing, the weekly view, or cover transitions. The runner also checks
formatting, Go and MyGo vet results, and the generated message catalog.
With `-run`, only matching top-level tests in `internal/app` run; the static
checks still run. Both `-quick` and `-race` skip tests marked with `heavyTest(t)`.
Use `-race -race-heavy` to include them, or `-n 2` to limit app test workers.

Fix the underlying issue and add a test that fails before the fix. Keep
observable behavior unchanged in a refactor. Use `ui.NewTester` for offscreen
UI tests and keep tests serial within each process because MyGo shares state.
The runner shards tests across processes. Clean up goroutines, timers, and
temporary directories. You do not need a Chinese desktop, a real server, a
manga collection, or an account. Offscreen tests do not replace native checks
for features such as system dialogs, WidgetKit, and the Touch Bar.

## Work with localized tests

- In a functional test, locate controls by a stable identifier, a semantic query,
  or the message catalog for the test's chosen locale. The standard fixture
  begins in Simplified Chinese; `zh.NavLibrary()` is a selector, not a requirement
  on your system language.
- When testing another locale, set both the Tester locale and the app's locale
  callback if background work formats messages. See the
  [connection and sign-in test](internal/app/language_test.go).
- If the test checks wording or formatting, assert independent expected text.
  Keep deliberately Chinese titles, chapter names, and server messages as
  fixture data; they show that the app leaves someone else's content intact.
- Write failure messages, skip reasons, and wait descriptions in concise
  English. Say what was expected and what happened. Quote fixture and
  localized values as they are. For comments, follow the surrounding style
  and explain non-obvious constraints; do not translate unrelated comments.

Do not edit generated files by hand. Keep text files in LF format.

| Change | Run |
| --- | --- |
| UI copy (update both message catalogs) | `go tool mygo generate`, then `go tool mygo i18n check -generated` |
| GraphQL operations | `go generate ./internal/suwayomi`; use [fetchschema](internal/tools/fetchschema/) only when updating the schema |
| Dependencies | `go run ./internal/tools/licenses` |

## Issues and pull requests

Search open issues first. Add evidence to a matching issue rather than opening
another one for the same cause. Keep existing requirements, evidence, and
checklist progress; do not change labels or close issues without agreement.
Do not assign a new priority; put an existing priority at the top.

Use the issue sections in [AGENTS.md](AGENTS.md#issue): background
(`背景`), optional initial findings (`初步定位`), scope (`范围与要求`),
acceptance checklist (`验收标准`), and optional links and constraints
(`关联与约束`). For a defect, include the conditions, actual behavior, and
expected behavior; distinguish code inspection, offscreen checks, and native
verification.

- Keep each commit and PR focused. Use a Conventional Commit prefix with a
  Chinese summary for commit, PR, and issue titles, for example
  `fix(reader): 修复双页裁边后高度不一致`. Mark breaking changes with `!`.
  Write PR descriptions in Chinese.
- Open a PR from your branch into `main`; do not push to `main` directly.
  Open it Ready for Review after verification, or as a draft if unfinished.
  Maintainers squash merge using the PR title.
- In `## Summary`, start with a `diff` code block listing changed files and
  what changed, then explain why. In `## Evidence`, include commands, results,
  and what you could not verify and why. In `## Merge Danger`, state the
  **Door** (two-way or one-way) and the **Blast Radius**.
- PRs that change layout, visuals, interaction, or shared controls must include
  **Before / After** screenshots in `## Evidence`. For copy-only changes, list
  the old and new text, and add screenshots if it could wrap, truncate, or
  shift the layout. Follow the [design review guide](design/overview.en.md).
  Keep the PR in draft until reviewers can see the required comparison.
- Treat configuration and data format changes, writes and migrations, moves or
  cleanup of offline copies, authentication and session changes, dependency
  upgrades of at least a minor version, and packaging changes as high risk.
  Test them and explain the risk.
- Review the actual PR diff. For each actionable issue, point to the code,
  explain what triggers it and what users experience, and check existing
  guards and fallbacks. Group findings by root cause. For performance
  findings, use realistic workloads. See the
  [review rules](AGENTS.md#code-review-rules) for follow-up guidance.

## Build a package locally

Build on the target platform with the same entry point as the
[Dev Build workflow](.github/workflows/dev-build.yml):

```sh
# On Windows
go run ./internal/tools/release -platform windows/amd64

# On Apple Silicon macOS
go run ./internal/tools/release -platform darwin/arm64
```

Find the packages under `build/`. The macOS build needs full Xcode, not just
Command Line Tools, to build the WidgetKit extension and extract its App
Intents metadata. If the build uses ad-hoc signing, macOS will not list
its widgets. Use a properly signed build to validate WidgetKit integration.

Leave the version and tags unchanged in ordinary PRs. For a release,
maintainers keep `mygo.json` and `appVersion` in
[settings.go](internal/app/settings.go) in sync. The workflow owns the rolling
prerelease and the `dev` tag; do not update them manually.
