# Open Rescue v1: Product Spec

Status: approved for build 2026-11-11. Codename "Open Rescue" until a final name is picked.

## 1. What it is, and for whom

A self-hostable web app that replaces the paper forms and messy spreadsheets of **small animal rescues
(roughly 3 to 15 people who keep records)**. It is built **exotics-first**: species care profiles, morphs and
localities, and feeding, shedding and weight logs. The same model covers cats, dogs and small mammals,
because a breed is just another kind of variant and a vaccine is just another recurring care item.

**Design promise:** a volunteer who has never used rescue software can log a feeding on their phone within
60 seconds of first login, and a director can answer "how many adoptions did we do this year, and how much
came in from donations?" in one click.

**Not for:** large shelters, municipal animal control, organizations that need volunteers to self-register,
or a public adoption front door. Those are well served by existing SaaS.

## 2. UX principles (these override feature requests)

1. **Today first.** The home page is a to-do list ("what needs doing now"), not a dashboard of charts.
2. **Navigation depends on role.** Volunteers see 3 nav items. Admins see 7. Nobody sees a menu they can't use.
3. **Rescue words, not software words.** Intake, Adoption, Foster, Fed, Shed. Never "entity", "record type"
   or "transaction".
4. **Quick entry happens on the animal.** Logging care is one tap on a big button on the animal's page, with
   sensible defaults (the last prey item used is preselected).
5. **Mobile first for care, desktop friendly for admin.** Care screens are designed for a phone held in one
   hand. Reports and settings are designed for a desktop.
6. **Empty states teach.** Every empty list explains what goes there and has a button to add the first one.
7. **Nothing is required except what is truly required.** An intake needs a name/ID and a species. Everything
   else can be filled in later.
8. **Undo over confirm.** Logs can be deleted by the person who made them, for 24 hours, without an "are you
   sure" dialog. Destructive admin actions do confirm.
9. **Printing is a feature.** Care sheets, enclosure cards, adoption paperwork and donation letters print
   cleanly from the browser.

## 3. Roles

| Role | Can do | Nav they see |
|---|---|---|
| **Volunteer** | View animals (no adopter or surrenderer contact info), log care (fed, shed, weight, note, cleaned), give scheduled medication doses, see the calendar and their own shifts, edit their own profile | Today · Animals · Calendar |
| **Staff** | Everything a volunteer can do, plus intake and outcomes, medical records, people, calendar management and recording money | Today · Animals · Medical · People · Calendar · Money |
| **Admin** | Everything, plus reports, settings, the species library, users and invites, backups | All, plus Reports and Settings |

The vet team are Staff whose person record is tagged `vet`. There is no fourth role. Admin invites people:
the invite produces a **link the admin can copy and text** (v1 needs no email server). Password resets work
the same way: admin generates a reset link.

## 4. Feature scope

### 4.1 Animals
- **Intake** (one short form): name (optional; an auto tag `A-00042` is always assigned), species, sex,
  approximate age or hatch date, intake date (can be backdated), intake type (owner surrender, stray/found,
  transfer in, confiscation/seizure, born in care, returned adoption), intake condition, who it came from
  (a person, optional), location, photo.
- **Profile**: photo gallery, status, morph/locality/breed, current weight (from the latest weight log),
  feeding schedule (species default or animal override), **alert flags** (e.g. "bites", "spine injury",
  "venomous", "escape artist", always shown in red), special diet, adoption notes ("needs experienced owner"),
  required skill level (species default, can be raised), adoption fee, and a timeline of everything that
  happened.
- **Statuses.** In care: Quarantine, Medical hold, Available, Adoption pending, Not available, Ambassador
  (permanent resident). Left the rescue: Adopted, Transferred out, Returned to owner, Released, Died,
  Euthanized. "Left the rescue" statuses are set only by the **Outcome** flow, which records the date, the
  person and the fee.
- **Placement**: in house (location/enclosure) or in foster (foster person). Changes are kept as history.
- **Brumation toggle**: suppresses feeding-due and refusal alerts while it is on.
- **Care log** (one tap each): Fed (food item + qty), Refused, Regurgitated, Shed (complete / stuck / partial),
  Weight, Cleaned, Note. Each entry records time and person; it can be backdated for paper catch-up.
- **Search**: one box that matches tag, name, species, morph and person.

### 4.2 Species, morphs, localities, breeds
- Ships with a **species library** (target 80+ species at v1.0) with care profiles: diet, feeding interval
  (juvenile/adult), temperatures, humidity, UVB, minimum enclosure, adult size, lifespan, skill level,
  venomous/permit flags, brumation, and care notes.
- Each species has a **variant kind**: `morph` (genes with inheritance), `locality`, `breed`, or `none`.
- **Morph genes** carry an inheritance type (recessive, incomplete dominant/co-dominant, dominant, line-bred/
  polygenic). Animals carry genes as `visual`, `het`, `possible het (%)`, or `super`. The display name
  ("Anery Motley het Amel") is generated from the genes.
- Admins can add, edit and hide species, genes, localities and breeds. Library entries can be **customized**
  without losing the link to the library. Hidden species stay on existing animals.
- **Fee tiers**: an optional suggested adoption fee per species, plus per-gene/locality add-ons. Staff can
  always override the fee on the animal.
- Library entries carry `reviewed: false` until a keeper reviews them. The UI shows a "community care data,
  verify with your vet" note.

### 4.3 Medical (vet team)
- **Exams/checkups**: date, examiner, weight, findings, assessment, plan, "vet cleared" checkbox, and next
  check date.
- **Treatments** (medication courses): drug, dose, route, frequency (every N hours or N days), start date and
  duration. This generates **scheduled doses** that appear on Today. Giving or skipping a dose records who
  and when.
- **Recurring care** (vaccines, deworming, fecal tests, nail trims): name, interval, and next due date.
  Logging it as done advances it. Species can carry default recurring items (e.g. cat: FVRCP, rabies).
- **Medical view**: animals in quarantine or on medical hold, doses due, recurring care due in the next 7
  days, and next checks due.

### 4.4 People: volunteers, fosters, adopters, donors
- One **Person** record, with tags: volunteer, foster, adopter, donor, surrenderer, vet, staff, board.
- **Do-not-adopt flag** with a reason, shown wherever the person is selected.
- **Experience**: skill level and species kept (checked against the animal's required skill when adopting
  or fostering; a mismatch warns, it doesn't block).
- **Onboarding checklists** per tag (e.g. Volunteer: application received, waiver signed, orientation,
  handling training; Foster: home check, enclosure approved, agreement signed). Admins edit the checklist
  templates. Items can carry an **attached file** (a photo or PDF of the signed paper waiver).
- Person status within a tag: applicant → active → inactive.
- Person page: animals fostered, adopted and surrendered; donations; shifts and hours.

### 4.5 Calendar: shifts and events
- **Calendar items**: shift, event, vet appointment, meeting. Title, start/end, place, notes, number of
  volunteers needed, and an optional linked animal (for vet appointments).
- **Weekly repeat**: "repeat every Mon/Wed/Fri until <date>" creates individual items that share a series,
  so the rest of a series can be edited or deleted together.
- **Assignment**: staff assign people to shifts. Volunteers see "My shifts" on Today. Shifts can be marked
  **attended**, which feeds **volunteer hours** (grant applications ask for these).
- Views: week list (default, works on phones) and month grid (desktop).

### 4.6 Money
- One ledger: donation, adoption fee, grant, other income, expense. Each entry has a date, amount, category,
  method (cash, check, card, online, in-kind), and an optional person (donor/payee) and animal.
- **In-kind donations**: a description and an estimated value.
- The adoption Outcome flow records the fee automatically.
- **Donation acknowledgment letter** (printable, editable template). U.S. donors need a written
  acknowledgment for gifts of $250 or more.
- Categories are seeded (Vet care, Food & feeders, Supplies, Rent & utilities, Equipment, Other) and
  editable.
- Not in v1: bank sync, payment processing, budgets, accounting exports. This is a record, not accounting
  software.

### 4.7 Reports (admin)
Every report has a date range, a chart (SVG drawn on the server) and a **Download CSV** button.
- Intakes and outcomes by month (stacked by species group)
- Animals in care over time; average length of stay by species
- Adoptions by month, compared with the same period last year
- Donations by month, year to date compared with last year; top donors; **lapsed donors** (gave before, not
  in the last 12 months)
- Expenses by category; vet spending per animal
- Volunteer hours by month and by person

### 4.8 Onboarding and guidance
- **First-run setup wizard**:
  1. Create the admin account. Protected by a one-time setup code printed in the server log, so an
     internet-exposed fresh install can't be hijacked.
  2. Rescue details: name, time zone, units (lb/oz/in/°F or g/kg/cm/°C), currency.
  3. "What do you care for?": pick groups, then species from the library. The most common rescue species are
     preselected.
  4. Locations: quick-add rooms and enclosures (skippable).
  5. Invite your team (skippable).
- **Getting-started checklist** on Today until it is finished: add an animal, log a feeding, invite a
  volunteer, add a shift, record a donation.
- **Empty states and short tips** on every list.
- **Demo mode**: `openrescue -demo` starts against a throwaway database filled with sample data. A public
  demo instance runs the same way. Sample data never mixes with real records.

### 4.9 Printables (browser print with print CSS, no PDF library)
- Animal care sheet for adopters (species profile + this animal's specifics)
- Enclosure card (name, tag, species, feeding schedule, alerts)
- Adoption record/contract (the rescue edits the template text)
- Donation acknowledgment letter

### 4.10 Data safety
- Every change is written to an **audit log** (who, when, what). It is shown on records as "Last changed by
  ... ".
- **Nightly backup** of the database (SQLite `VACUUM INTO`), keeping the last 14. The admin can **download a
  backup** anytime.
- **Download all data**: a zip of CSVs plus photos. The rescue owns its data and can always leave.

## 5. Out of scope for v1 (decided)

| Item | When | Why not now |
|---|---|---|
| CSV/Excel import (animals, people) | v1.1 | Biggest onboarding saver at scale; the first rescues get hands-on help |
| QR codes on enclosures | v1.1 | No stdlib QR encoder; needs a hand-rolled encoder or a gated dependency |
| Email (invites, reminders) | v1.1 | Copyable links cover v1; email needs SMTP setup |
| Public adoptable list / applications | v1.1+ | Security surface; internal-only first |
| Petfinder / Adopt-a-Pet CSV export | v2 | Cat/dog-driven; FTP + CSV feeds |
| Volunteer self-registration and shift self-signup | v2 | Decided: staff plus core volunteers only |
| Offline logging | v2 | Needs a sync design; check wifi at real rescues first |
| Several rescues in one process | never | Hosting runs one process per rescue behind a reverse proxy |
| Inventory, POS, payments, bank sync | never in core | Salesforce-creep |

## 6. Architecture summary

- One Go binary (stdlib `net/http`, `html/template`), SQLite through `modernc.org/sqlite` (pure Go), htmx
  2.0.10 vendored. No other runtime dependencies.
- **One rescue = one process = one data directory** (`data/openrescue.db`, `data/files/`, `data/backups/`).
  Hosting several rescues means several containers behind Caddy.
- Runs three ways from the same build: double-clicked on a Windows PC, Docker Compose, or hosted.
- Stored units are canonical: grams, centimeters, °C, integer cents, and UTC timestamps. Org settings convert
  for display and input.
- Auth: PBKDF2-SHA256 (stdlib) password hashes, server-side sessions in SQLite, and Go 1.25
  `http.CrossOriginProtection` for CSRF.
- Species library: JSON files embedded with `go:embed` and synced into the database on startup (by
  `library_key`). Customized rows are never overwritten.

Data model detail: `design/data-model.md`.

## 7. Milestones

Each milestone ends with tests green, the app running, and a short demo note. **M4 is the first usable
slice.** Put it in front of a real rescue before building M5–M9.

| # | Milestone | Exit check |
|---|---|---|
| M1 ✅ | Foundation: server, migrations, auth/sessions/roles, invite + reset links, layout + nav, setup wizard steps 1–2, audit log, Docker | Fresh install → setup code → admin → invite volunteer → empty Today |
| M2 ✅ | Species library + species/gene/locality/breed admin + locations | Library loads; admin customizes a species; wizard step 3–4 |
| M3 ✅ | Animals: intake, profile, photos, status, traits/morph names, care log, timeline, search | Intake a ball python with morph genes, log 3 feedings and a shed from a phone |
| M4 ✅ | Today page: feeding due/overdue, alerts (weight loss, refusals), quarantine list, getting-started card | **Pilot gate**: a rescue tries it |
| Pilot prep ✅ | Pulled forward from M10: nightly backups + Backups page + "download everything" zip, `-backup-dir`; Windows release zip with `START HERE.txt`, browser auto-open, LAN address banner | v0.4.1 |
| M5 ✅ | Medical: exams, treatments + doses, recurring care, medical view | A 10-day Baytril course shows doses on Today |
| M6 ✅ | People: tags, do-not-adopt, onboarding checklists + attachments, fosters, Outcome/adoption flow | Volunteer onboarded with a waiver photo; an animal adopted with its fee recorded |
| M7 ✅ | Calendar: items, weekly series, assignments, attended → hours | A recurring Saturday shift with 3 volunteers; hours appear |
| M8 ✅ | Money: ledger, categories, in-kind, acknowledgment letter | Donation recorded and a letter printed |
| M9 ✅ | Reports + CSV | All §4.7 reports render against demo data |
| M10 ✅ | Onboarding polish (setup step 5: invite team), demo mode (`-demo`), printables (care sheet, enclosure cards, adoption record + Paperwork settings), data export with a CSV per table, README + in-app role-aware Help | v1.0.0 tag |
