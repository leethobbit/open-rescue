# Open Rescue

Free, self-hostable record keeping for small animal rescues, **built exotics-first**.

Most shelter software is built around cats and dogs. Open Rescue starts from what reptile, amphibian and other
exotic rescues actually track: each species' care needs, morphs and localities, feeding and shedding
logs, and weight trends. A breed is just another kind of variant and a vaccine is just another recurring care
item, so the same model works for cats, dogs and small mammals too.

> **Status: early development (v1 in progress).** Not ready for real rescue records yet.
> See [design/v1-spec.md](design/v1-spec.md) for what v1 will do.

## What it's for

- Rescues with roughly 3 to 15 people keeping records, moving off paper forms and messy spreadsheets
- A **Today** page listing what needs doing: feedings due, medications to give, animals in quarantine, and who's
  on shift
- One-tap care logging on a phone at the enclosure
- A shipped library of species care profiles, plus morphs, localities and breeds you can edit
- Medical records for the vet team, volunteer and foster tracking, a calendar, basic money tracking and
  grant-ready reports

## Running it

**On a Windows PC (no Docker):** download `openrescue-vX.Y.Z-windows-amd64.zip`, unzip it into its own folder,
and double-click `openrescue.exe`. Your browser opens to the setup page; enter the setup code shown in the black
window. `START HERE.txt` in the zip walks through firewall, phones, starting with Windows, backups and updates.
Your data is stored in a `data` folder next to the program.

**With Docker Compose:**

```sh
docker compose up -d --build
docker compose logs openrescue   # shows the one-time setup code
```

Then open http://localhost:8080. Data lives in the `openrescue-data` volume. To use a different host port, set
`OPENRESCUE_PORT` (for example `OPENRESCUE_PORT=8095 docker compose up -d`).

**Behind HTTPS** (Caddy, nginx, Traefik): set `OPENRESCUE_TRUST_PROXY=1` and `OPENRESCUE_SECURE_COOKIES=1`.

| Flag | Env | Default |
|---|---|---|
| `-addr` | `OPENRESCUE_ADDR` | `:8080` |
| `-data` | `OPENRESCUE_DATA` | `data` |
| `-trust-proxy` | `OPENRESCUE_TRUST_PROXY` | off |
| `-secure-cookies` | `OPENRESCUE_SECURE_COOKIES` | off |
| `-backup-dir` | `OPENRESCUE_BACKUP_DIR` | `<data>/backups` (daily, last 14 kept; may be a OneDrive/Google Drive folder) |
| `-open` | `OPENRESCUE_OPEN` | on for Windows, off elsewhere (open the browser at start) |
| `-seed-demo` | | off. Fills an **empty** rescue with two years of made-up animals, money and shifts, for trying things out. Refuses if any animals or money exist |

Never put the `data` folder itself in a synced folder (OneDrive, Google Drive, Dropbox): sync tools copy the
live database mid-write and corrupt it. Only the backup folder belongs there.

## Building from source

Requires Go 1.25+. One binary, one SQLite file, no other services.

```sh
go build ./cmd/openrescue
go test ./...
```

Runtime dependencies are deliberately tiny: the Go standard library, `modernc.org/sqlite` (pure Go) and
a vendored [htmx](https://htmx.org) 2.0.10.

## License

[AGPL-3.0](LICENSE). You may run, modify and host Open Rescue for anyone. If you offer a modified version as a
service, you must publish your changes.
