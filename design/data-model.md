# Open Rescue: Data Model (v1 plan)

The authoritative schema is the migration SQL in `internal/db/migrations/`. This file is the **planned**
v1 shape, so milestones agree on names. Update it whenever a migration diverges.

## Conventions

- Integer primary keys `id`. Timestamps are UTC RFC 3339 text (`created_at`, `updated_at`).
  Calendar dates that have no time of day are `YYYY-MM-DD` text.
- Canonical units: weight `grams` (integer), length `cm` (real), temperature `°C` (real), money `cents`
  (integer). Conversion happens only in the view layer.
- Enums are `TEXT` with a `CHECK (... IN (...))`. Labels live in Go, not the database.
- Soft delete only where history matters (`active` = 0 for species, locations, people, users). Care logs
  are hard-deleted (by their author within 24 h, or by an admin), and every deletion is audit-logged.
- Every write path calls `audit.Record(ctx, tx, ...)` in the same transaction.

## Org and access (M1)

| Table | Key columns |
|---|---|
| `settings` | `key` PK, `value`: org name, time zone, unit system, currency, setup state |
| `users` | email (unique, lower-cased), display_name, role (`admin`/`staff`/`volunteer`), password_hash, person_id → people (nullable until M6), active, last_login_at |
| `sessions` | token_hash PK (SHA-256 of the cookie token), user_id, created_at, expires_at, last_seen_at |
| `invites` | token_hash, email, role, kind (`invite`/`reset`), created_by, expires_at, used_at |
| `audit_log` | at, user_id, action (`create`/`update`/`delete`/`login`/...), entity, entity_id, summary |

## Species library (M2) ✅ (`0002_species_locations.sql`)

Since M2, `species` also has `food_items` (one per line; these become the quick "Fed" buttons) and
`common_in_rescue` (preselected in the setup wizard). Locations are two levels at most: an enclosure sits inside a
room or offsite place, and a place that has children can't itself be nested.

| Table | Key columns |
|---|---|
| `species` | library_key (nullable, unique; null = custom), customized (0/1), common_name, scientific_name, grp (`reptile`/`amphibian`/`mammal`/`bird`/`fish`/`invertebrate`), variant_kind (`morph`/`locality`/`breed`/`none`), diet (`insectivore`/`carnivore`/`herbivore`/`omnivore`/`frugivore`/`piscivore`), feed_interval_juv_days, feed_interval_adult_days, temp_hot_c, temp_cool_c, humidity_min, humidity_max, uvb (`none`/`low`/`medium`/`high`), min_enclosure, adult_size, lifespan, skill (1–3), venomous, permit_note, brumates, care_notes, base_fee_cents, reviewed, active |
| `traits` | species_id, kind (`gene`/`locality`/`breed`), name, inheritance (`recessive`/`codominant`/`dominant`/`polygenic`, null for non-genes), aliases, fee_addon_cents, library_key, customized, active |
| `species_recurring` | species_id, name, interval_days (default recurring care, e.g. FVRCP every 365 days) |
| `locations` | name, kind (`room`/`enclosure`/`offsite`), parent_id, capacity, notes, active |

## Animals (M3) ✅ (`0003_animals.sql`)

As built: the tag is computed (`printf('A-%05d', id)`), not stored. `placements` became `animal_events` (intake,
status, moved, brumation, edited, photo), which also feeds the timeline. Added `life_stage` (juvenile/adult, picks
the feeding interval), `intake_from` (free text until People in M6), `microchip`, `alt_id`, `outcome_notes`. Until
M6, a "left the rescue" status is set with just a date and notes.


| Table | Key columns |
|---|---|
| `animals` | tag (unique, `A-00042`), name, species_id, sex (`male`/`female`/`unknown`), birth_date, birth_date_estimated, intake_date, intake_type, intake_condition, intake_person_id, status, location_id, foster_person_id, brumating, alerts (text, one per line), special_diet, adoption_notes, skill_override, feed_interval_override_days, fee_cents (null = suggested), description, primary_photo_id, outcome_date, outcome_person_id, outcome_notes |
| `animal_traits` | animal_id, trait_id, zygosity (`visual`/`het`/`possible_het`/`super`), possible_pct |
| `care_logs` | animal_id, kind (`fed`/`refused`/`regurgitated`/`shed`/`weight`/`cleaned`/`note`), occurred_at, user_id, food_item, quantity, weight_g, shed_quality (`complete`/`stuck`/`partial`), note |
| `placements` | animal_id, kind (`location`/`foster`), location_id, person_id, started_at, ended_at (history; animals.* holds the current one) |
| `files` | owner_type, owner_id, kind (`photo`/`document`), filename, mime, bytes, path (relative to data/files), uploaded_by |

## Medical (M5) ✅ (`0004_medical.sql`)

As built: treatments store `every_hours` (presets: 6/8/12/24/48/72/168 h, or a single dose) and pre-generate
`treatment_doses` (cap 200). Stopping a course deletes pending doses and keeps given and skipped ones. Skipped doses
keep `given_at` NULL with `skipped = 1`. Examiner and prescriber are free text until People (M6). Recurring care
is copied from `species_recurring` at intake, due on the intake date; the migration backfilled existing animals
the same way. Exam weights are also written as `weight` care logs so the alerts see them. `animal_events` was
rebuilt to add kind `medical`.


| Table | Key columns |
|---|---|
| `exams` | animal_id, exam_date, examiner_person_id, weight_g, findings, assessment, plan, vet_cleared, next_check_date |
| `treatments` | animal_id, drug, dose, route, every_n, every_unit (`hours`/`days`), start_at, doses_total, prescribed_by, notes, stopped_at |
| `treatment_doses` | treatment_id, due_at, given_at, given_by, skipped_reason |
| `recurring_care` | animal_id, name, interval_days, next_due, last_done |
| `recurring_care_log` | recurring_care_id, done_on, by_user_id, note |

## People (M6) ✅ (`0005_people.sql`, runs with foreign keys off)

As built: `people.organization` (for partner rescues), tag `partner`, and `foster_placements` (history of who
fostered what, when). `animals` gained `intake_person_id`, `foster_person_id`, `outcome_person_id` and
`outcome_fee_cents` (M8 turns the fee into a ledger entry). `users.person_id` links a login to its person: the
migration created people for existing users, and invites create one when accepted. `files` was rebuilt to allow
`owner_type = 'person'` (signed waivers). Person-owned files are served to staff only.


| Table | Key columns |
|---|---|
| `people` | first_name, last_name, email, phone, address, city, region, postal_code, notes, skill (1–3), species_kept, do_not_adopt, dna_reason, active |
| `person_tags` | person_id, tag (`volunteer`/`foster`/`adopter`/`donor`/`surrenderer`/`vet`/`staff`/`board`), status (`applicant`/`active`/`inactive`), since |
| `checklist_templates` | tag, position, label, needs_file |
| `checklist_items` | person_id, template_id, done_at, done_by, file_id |

## Calendar (M7) ✅ (`0006_calendar.sql`)

As built: times are stored in UTC; a weekly repeat is expanded into one row per date from local dates
(`internal/calendar`), so a 10:00 shift stays at 10:00 across daylight-saving changes. `calendar_series` keeps
`weekdays` (bit 0 = Sunday) and `until_date` for display; editing or deleting "this and later" works on items
with the same `series_id` starting at or after the chosen one. `assignments.minutes` is set when someone is
marked "came" (the item's length, editable) and is what volunteer hours sum; unassigning never deletes a row
marked as attended.

| Table | Key columns |
|---|---|
| `calendar_items` | kind (`shift`/`event`/`vet`/`meeting`), title, starts_at, ends_at, place, notes, needed, animal_id, series_id |
| `calendar_series` | weekdays (bitmask), until_date, created_by |
| `assignments` | item_id, person_id, attended (null/0/1) |

## Money (M8) ✅ (`0007_money.sql`)

As built: categories are for expenses only (income is classified by `kind`), so there is no `direction` column.
`ledger` gained `payee` (free text: who an expense was paid to, so stores and clinics don't become people),
`reference` (check/receipt number), and `method = 'other'`. In-kind gifts store an estimated value in
`amount_cents` and a description; the thank-you letter describes the items and never states a value. The
outcome flow writes an `adoption_fee` entry in the same transaction; the migration backfilled entries for fees
recorded before M8. Letter settings (tax ID, address, signer, wording with `{tokens}`) are rows in `settings`.

| Table | Key columns |
|---|---|
| `categories` | name, direction (`in`/`out`), active |
| `ledger` | entry_date, kind (`donation`/`adoption_fee`/`grant`/`other_income`/`expense`), amount_cents, category_id, method (`cash`/`check`/`card`/`online`/`in_kind`), person_id, animal_id, in_kind_description, note, acknowledged_at |

## Derived values (computed in queries, never stored)

- Current weight: the latest `care_logs.weight_g`, or the latest `exams.weight_g` if that is newer.
- Feeding due: the last `fed` log + (animal override, else the species interval for juvenile/adult by age).
  Animals that are brumating, or that have left the rescue, are excluded.
- Refusal streak: the count of `refused` logs since the last `fed` log.
- Weight-loss alert: the latest weight is ≥10% below the highest weight in the previous 30 days.
- Length of stay: `outcome_date` (or today) − `intake_date`.
- Morph display name: visual genes in the order they were entered, then "het X", then "66% het Y".
