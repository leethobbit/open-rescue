# Open Rescue

Free, self-hostable record keeping for small animal rescues, **built exotics-first**.

![Open Rescue in use: a volunteer's phone lists the animals that need feeding, one tap on "Fed" logs the meal, then an animal's page, a printable care sheet for adopters, and a donations chart](.github/images/hero.gif)

Most shelter software is built around cats and dogs. Open Rescue starts from what reptile, amphibian and other
exotic rescues actually track: each species' care needs, morphs and localities, feeding and shedding
logs, and weight trends. A breed is just another kind of variant and a vaccine is just another recurring care
item, so the same model works for cats, dogs and small mammals too.

> **Status: v1.0.** Everything in [design/v1-spec.md](design/v1-spec.md) is built. It has not yet been used by a
> rescue for a full season, so keep the daily backups and download your data regularly.

## What it does

- **Today**: feedings due and overdue, medication doses to give, weight-loss and refused-meal alerts, quarantine,
  and who's on shift
- **Animals**: one-tap care logging on a phone at the enclosure; intake, placement, fostering and outcomes; morphs,
  localities and breeds; photos; a full timeline
- **Species library**: 97 species care profiles (diet, feeding interval, temperatures, humidity, UVB, enclosure,
  lifespan, skill level) that you can edit
- **Medical**: exams, treatment courses that schedule each dose, recurring care such as deworming and vaccines
- **People**: volunteers, fosters, adopters and donors as one record with tags, onboarding checklists with signed
  waivers attached, and a do-not-adopt list
- **Calendar**: repeating shifts, sign-ups by staff, attendance that becomes volunteer hours
- **Money**: donations, grants, fees and expenses; in-kind gifts; printable thank-you letters
- **Reports**: intakes and outcomes, length of stay, adoptions, donations (including lapsed donors), spending and
  volunteer hours, each with a chart, a table and a CSV download
- **Printing**: care sheets for adopters, enclosure cards (one, or a whole room at once), adoption records with
  your own agreement wording, and thank-you letters
- **Your data is yours**: daily backups, plus a one-click zip with a spreadsheet of every table, all photos, and the
  database

Three roles: volunteers log care and see the calendar; staff also handle intake, medical, people and money; admins
also see reports and settings. The in-app **Help** page (the question mark) is the user guide, trimmed to each
person's role.

## Screenshots

| Today: what needs doing now | An animal's page and care log |
|---|---|
| ![The Today page: animals that need attention, medications due, and a feeding list with overdue animals first](.github/images/today.png) | ![A corn snake's page, with its photo, morph genes, and buttons to log feedings, sheds and weights, and its history](.github/images/animal.png) |
| **Care sheet to print for adopters** | **Reports: donations by month** |
| ![A printable care sheet with the animal's diet, recent meals and home setup](.github/images/care-sheet.png) | ![A bar chart of donations by month, compared with the year before](.github/images/donations.png) |

These pictures show the built-in demo (next section), so every animal, person and amount is made up. Photo credits
and licenses: [internal/demo/photos/CREDITS.txt](internal/demo/photos/CREDITS.txt).

## Try the demo

```sh
openrescue -demo
```

Starts a demo rescue with two years of made-up animals, people, shifts and money in a throwaway folder that is
deleted when it stops. The sign-in page has a button for each role instead of passwords. File uploads, invites,
account changes and backups are switched off, so a public demo can't be misused. Demo animals show a
freely licensed photo of their species from Wikimedia Commons; credits are in
[internal/demo/photos/CREDITS.txt](internal/demo/photos/CREDITS.txt) and at `/demo/photo-credits`. In the Windows zip, double-click
`Try the demo.cmd`. With Docker: `docker run --rm -p 8080:8080 openrescue:local -demo`.

## Running it

**On a Windows PC (no Docker):** download the Windows zip from the
[latest release](https://github.com/leethobbit/open-rescue/releases/latest), unzip it into its own folder, and double-click `openrescue.exe`. Your browser opens to the setup page; enter the setup code shown in the black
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
One process serves one rescue; host several rescues as several containers behind the proxy.

| Flag | Env | Default |
|---|---|---|
| `-addr` | `OPENRESCUE_ADDR` | `:8080` |
| `-data` | `OPENRESCUE_DATA` | `data` |
| `-trust-proxy` | `OPENRESCUE_TRUST_PROXY` | off |
| `-secure-cookies` | `OPENRESCUE_SECURE_COOKIES` | off |
| `-backup-dir` | `OPENRESCUE_BACKUP_DIR` | `<data>/backups` (daily, last 14 kept; may be a OneDrive/Google Drive folder) |
| `-open` | `OPENRESCUE_OPEN` | on for Windows, off elsewhere (open the browser at start) |
| `-demo` | `OPENRESCUE_DEMO` | off. Runs the demo described above; can't be combined with `-data` or `-backup-dir` |

## Backups and restoring

Open Rescue writes a consistent copy of its database once a day and keeps the last 14 (Settings → Backups). Admins
can also download any backup, or **Download all your data** as a zip. The zip contains:

- `spreadsheets/`: every table as a CSV (UTF-8, opens in Excel). Rows link by id. Money is in cents, weights in
  grams, temperatures in °C and times in UTC. Password hashes and sign-in tokens are left out.
- `openrescue.db`: the full SQLite database
- `files/`: photos and documents

To restore: stop Open Rescue, delete `openrescue.db-wal` and `openrescue.db-shm` from the data folder if they exist,
put the backup in place as `data/openrescue.db` (plus the `files` folder from a zip), and start it again.

Never put the `data` folder itself in a synced folder (OneDrive, Google Drive, Dropbox): sync tools copy the
live database mid-write and corrupt it. Only the backup folder belongs there.

## Building from source

Requires Go 1.25+. One binary, one SQLite file, no other services.

```sh
go build ./cmd/openrescue
go test ./...
pwsh scripts/release.ps1   # Windows zip and Linux binary into dist/
```

Runtime dependencies are deliberately tiny: the Go standard library, `modernc.org/sqlite` (pure Go) and
a vendored [htmx](https://htmx.org) 2.0.10.

## License

[AGPL-3.0](LICENSE). You may run, modify and host Open Rescue for anyone. If you offer a modified version as a
service, you must publish your changes.
