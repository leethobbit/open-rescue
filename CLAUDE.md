# Open Rescue

## What this project is

A self-hostable, exotics-first rescue management web app (AGPL-3.0, public). Go stdlib + `html/template` +
htmx 2.0.10, SQLite through `modernc.org/sqlite`. **One rescue = one process = one data dir.** Each instance has
multiple users (admin / staff / volunteer). Deploy: a double-clicked Windows exe, or Docker Compose.
Product spec: `design/v1-spec.md`. Planned schema: `design/data-model.md`.

## Stack reference

House Go conventions (maintainer-local, not in the repo): `~/.claude/docs/go-stack.md`. **Dependency gate:**
no new Go module or vendored JS/CSS without proposing it (version, maintainer, last release, transitive deps,
justification) and getting explicit approval in the current session. Approved so far: `modernc.org/sqlite`
v1.59.0 and htmx 2.0.10.

## Commands

| Command | Purpose |
|---|---|
| `go build ./...` | Compile |
| `go test ./...` | All tests (handler tests drive real HTTP through `httptest`) |
| `go vet ./...` / `gofmt -l .` | Static checks; gofmt must print nothing |
| `go run ./cmd/openrescue -addr 127.0.0.1:8099 -data ./data` | Local run; prints the setup code on a fresh data dir |
| `docker compose up -d --build` | Container run; `docker compose logs openrescue` shows the setup code |
| `powershell -File scripts/release.ps1` | Release builds into `dist/`: Windows zip (exe + `START HERE.txt`) and Linux binary |

Set `GOTOOLCHAIN=local` in the shell. See gotcha 1.

## Architecture rules

- **SQL lives only in `internal/store/`.** One function per query, hand-written SQL. Handlers never call
  `ExecContext` directly. If a handler needs a query, add a store method.
- **Every write is audited in the same transaction**: `store.InTx(ctx, func(tx) { ...; store.Audit(ctx, tx, ...) })`.
- **Timestamps:** store UTC with `store.FormatTime` (fixed width). Never use `time.RFC3339Nano` for stored values;
  it trims zeros and breaks text ordering. Dates without a time of day are `YYYY-MM-DD`.
- **Canonical units in the DB:** grams, cm, °C, integer cents. Convert only in the view layer from org settings.
- **Roles:** guard routes with `a.require(store.RoleX, handler)` in `internal/app/app.go`. Never check roles inside
  templates for security; templates only hide UI.
- **Nav shows only shipped sections**: add a row to `navEntries` in `internal/app/render.go` when a section ships.
- **Pages:** every page template must be registered in `pageLayouts` (`render.go`) under the `app` or `bare`
  layout. Pages define `content`; shared bits are `{{define}}` partials in `web/templates/partials/`.
- **No inline JS or CSS.** The CSP is `script-src 'self'; style-src 'self'`. Put behavior in `web/static/js/app.js`,
  hooked by `data-*` attributes.
- **No multi-tenancy in code.** Hosting several rescues means several processes behind a reverse proxy.
- **Errors shown to users are plain sentences** in rescue language ("Please enter your name."), never codes.

## Key files

| Path | Purpose |
|---|---|
| `cmd/openrescue/main.go` | Flags/env, opens DB, migrates, setup-code banner, server lifecycle |
| `internal/app/app.go` | Routes and middleware chain |
| `internal/app/render.go` | Page registry, nav, template funcs, render/error helpers |
| `internal/store/` | All SQL, plus the Querier interface and the InTx helper |
| `internal/db/migrations/` | Numbered `NNNN_name.sql` migrations, embedded |
| `internal/auth/auth.go` | PBKDF2 hashing, tokens, setup code, login rate limiter |
| `internal/library/data/*.json` | Shipped species library; format in `design/species-library.md`; synced on startup |
| `internal/store/library_sync.go` | Library sync rules: insert hidden, refresh un-customized, never overwrite edits |
| `internal/version/version.go` | `Number` constant (bump per release) + commit from Go build info |
| `web/static/css/app.css` | Hand-written CSS with design tokens; light and dark |
| `design/v1-spec.md` | Scope, roles, milestones M1 to M10. Check the milestone before building |

## Common operations

| Task | Pattern |
|---|---|
| New page | Template in `web/templates/pages/`, register in `pageLayouts`, handler method on `*App`, route in `Handler()` |
| New query | Method on `*store.Store`; write methods take a `Querier` so they can join a transaction |
| New table or column | Next migration file. Never edit an applied migration |
| Form validation | Re-render the same page with `Errors`/`Form` maps and status 422; redirect with `a.flash` on success |
| Small interactivity | A `data-*` hook in `app.js`; htmx `hx-*` for partial swaps; no inline handlers |
| A new icon | A branch in `web/templates/partials/icons.html` (24×24 stroke) |
| Test a flow | Extend `internal/app/*_test.go` using the `harness` (real server, cookie jar, no auto-redirect, real library synced) |
| Species/morph data fix | Edit `internal/library/data/*.json`; `go test ./internal/library` validates it. Never rename a `key` |
| Temperatures / money | Store °C and cents; parse and format only with `internal/units` |
| Change a CHECK constraint | SQLite can't ALTER it: create `x_new`, copy rows, drop, rename, recreate indexes (see `0004_medical.sql`). If other tables reference it, start the migration with `-- migrate: foreign_keys=off` (see `0005_people.sql`) |
| Pick or add a person in a form | `{{template "personpicker" (picker "field" ...)}}` + `readPersonChoice` then `resolvePerson` inside the tx |
| "This one or this and later" (calendar) | `laterInSeries()` returns the item plus later items in its series; apply the change to each inside one tx |
| Show part of a form for one choice | CSS `:has()` on the form (see `.money-form` in `app.css`); the server still ignores fields that don't apply |
| Calendar dates and times | `internal/calendar` (local dates walked in UTC, `At(date, "HH:MM", loc)`); store UTC via `store.FormatTime` |
| A chart | `internal/chart` (`Bars`, `Line`, `HBars`); colour by entity via a fixed slot map, never by rank; pair every chart with a `report.Table` |
| Report numbers | Flat rows from `store/reports.go`, aggregated by pure functions in `internal/report` (tested there) |
| Try the app with data | `go run ./cmd/openrescue -demo -addr 127.0.0.1:8092`: throwaway folder, sign in by role. Tests: `demo.Start` via `newHarnessWith` |
| A demo species photo | `internal/demo/photos/<library key>.jpg` (≤800 px, freely licensed) plus its entry in `CREDITS.txt`; `TestDemoPhotosAreCredited` enforces it |
| A printable page | Template under the `print` layout (`pageLayouts`) with a `no-print letter-tools` bar and `data-print`; paper colors are fixed, not tokens (see `.sheet`) |
| Editable printed wording | A settings key + `Default…Template` const in `store/settings.go`, `{token}` filled by `fillLetter` |
| A new table | Nothing extra for export: `store.ExportTables` dumps every table; add secret columns to `exportSkipColumns` |
| Forms that act from several pages | Hidden `return` field (`today`, `medical`) mapped by `returnTo()`; never redirect to a raw form value |

## Releasing a version (in order)

1. Make sure the milestone's exit check in `design/v1-spec.md` passes and is marked ✅.
2. Bump `Number` in `internal/version/version.go` (0.N.0 per milestone; 1.0.0 at M10).
3. Run `gofmt -l .`, `go vet ./...` and `go test ./...`.
4. Commit, then tag: `git tag v0.N.0`.
5. Rebuild: `docker compose up -d --build`. The UI footer and `/about` must show `v0.N.0 (<commit>)` with no "modified".

## Adding a feature slice (in order)

1. Read the milestone row and section in `design/v1-spec.md`. Build nothing outside it.
2. Add a migration `internal/db/migrations/NNNN_<name>.sql`, then update `design/data-model.md` if it differs.
3. Add store methods (with audit calls in the write paths).
4. Add the handlers and routes, guarded with `a.require`.
5. Add the templates, register them in `pageLayouts`, and add a nav row if this is a new section.
6. Write handler tests for the happy path plus one permission denial.
7. Run `gofmt -l .`, `go vet ./...` and `go test ./...`, all clean.
8. Run the binary and check the page at 390px and 1280px wide.

## Gotchas

1. **`go get` silently upgraded the Go version.** `modernc.org/sqlite` v1.60+ requires Go 1.26, so the go
   directive auto-bumped and a toolchain was downloaded. Use `GOTOOLCHAIN=local` and stay on sqlite ≤ v1.59.0
   until the project moves to Go 1.26 on purpose.
2. **htmx 2 won't swap 4xx/5xx responses by default.** Forms that re-render with 422 would look dead. The
   `responseHandling` config in `partials/head.html` swaps everything except 204. Keep it.
3. **A bind-mounted `./data` is unwritable in the container**, because distroless runs as uid 65532 and the bind
   mount is root-owned. Compose uses the named volume `openrescue-data`, which is initialized from the image's
   owned `/data`.
4. **The setup code only appears in stdout.** It's regenerated on every start until setup finishes. In Docker,
   read it with `docker compose logs`.
5. **Docker builds always reported "modified"** when `.dockerignore` excluded tracked files (`design/`). Only
   exclude git-ignored paths there; the build stage installs git so `go build` embeds the commit.
6. **A species' variant kind changed with hidden traits still on file**, leaving mismatched traits. The lock
   uses `TraitTotal` (all traits), not `TraitCount` (visible only).
7. **Uploaded photos lost their rotation.** Re-encoding drops EXIF, and phones store photos sideways plus an
   orientation flag. `internal/photo` reads the flag and rotates before encoding; keep the test with the EXIF fixture.
8. **htmx care-log swaps showed no confirmation** because the flash rendered in the layout, outside `#care`. Pages
   whose forms swap a panel set `FlashInline` and render `.Flash` inside that panel. Everything else relies on the
   layout flash, which is sticky so redirects to `#anchor` still show it. (Today once rendered it twice.)
9. **Restoring a backup next to a stale `openrescue.db-wal` can corrupt it**: SQLite replays the old journal.
   Restore instructions (Backups page, export README) say to delete `-wal`/`-shm` first. Keep that wording.
10. **`http.NewResponseController(w).SetWriteDeadline` silently did nothing** through the logging middleware's
    wrapper. `statusRecorder` must keep its `Unwrap()` method, or big downloads die at the 60 s write timeout.
11. **Rebuilding a referenced table with foreign keys on wipes the references**: DROP TABLE fires ON DELETE SET
    NULL on children (rebuilding `files` would clear every animal's main photo). Use the `foreign_keys=off`
    directive. `TestPeopleMigrationKeepsPhotosAndLinksUsers` guards it.
12. **Calendar items with no animal showed "A-00000"**: in a LEFT JOIN miss, `printf('A-%05d', NULL)` gives zeros,
    not NULL, so `COALESCE` never fired. Test `a.id IS NULL` first (see `itemCols` in `store/calendar.go`).
13. **Reads inside a write transaction saw nothing**: store read helpers use `s.DB`, a different connection, so
    rows the transaction just wrote are invisible (`internal/demo` linked no vet bills to animals). Inside `InTx`,
    keep IDs you created, or query through `tx`.
14. **One SVG can't fit phone and desktop**: scaled to 360 px, a 720-unit chart's text is ~6 px. `internal/chart`
    renders a wide and a narrow canvas and CSS shows one; ranked bars are HTML rows. Don't add a `min-width` scroll.
15. **"illegal byte order mark" compiling Go**: an editor wrote a `﻿` escape as the literal character. Write
    the BOM as `"\xef\xbb\xbf"` in Go source.
16. **Today tests failed only before local noon**: Today lists doses due until local midnight, so a dose 12 h out is
    still listed in the morning. Assert on the specific item's ID, not on a name that later items share.
17. **Animal list showed other animals' photos**: `/files/{id}` was cached `immutable`, but IDs get reused (each
    demo start, a deleted last row, a restored backup). Files are served `no-cache` + ETag; never cache them by URL.
18. **Animals due tomorrow showed as "Due today"**, so a daily-fed animal stayed on the list after "Fed": counting days
    with `int((hours + 12) / 24)` rounds toward zero and turns -1 into 0. Use `math.Round` for day differences.
19. **Demo data is reseeded from the clock at every start**, so one good-looking run proves nothing. Rules for it go in
    `internal/demo/care_test.go`, which checks several seeds and start times. Animals of a species share one photo, so
    only add variants to `looks` that match it.
