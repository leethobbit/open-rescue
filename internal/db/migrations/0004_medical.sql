-- M5: exams, treatments with scheduled doses, recurring care (vaccines, fecal tests...),
-- and a 'medical' kind for the animal timeline.

CREATE TABLE exams (
    id              INTEGER PRIMARY KEY,
    animal_id       INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    exam_date       TEXT    NOT NULL,              -- YYYY-MM-DD
    examiner        TEXT    NOT NULL DEFAULT '',   -- free text until People (M6)
    weight_g        INTEGER CHECK (weight_g BETWEEN 1 AND 500000),
    findings        TEXT    NOT NULL DEFAULT '',
    assessment      TEXT    NOT NULL DEFAULT '',
    plan            TEXT    NOT NULL DEFAULT '',
    vet_cleared     INTEGER NOT NULL DEFAULT 0 CHECK (vet_cleared IN (0, 1)),
    next_check_date TEXT,
    created_by      INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at      TEXT    NOT NULL
);
CREATE INDEX exams_animal ON exams (animal_id, exam_date);
CREATE INDEX exams_next ON exams (next_check_date);

CREATE TABLE treatments (
    id            INTEGER PRIMARY KEY,
    animal_id     INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    drug          TEXT    NOT NULL,
    dose          TEXT    NOT NULL DEFAULT '',     -- as written by the vet, e.g. "0.1 ml"
    route         TEXT    NOT NULL DEFAULT 'oral' CHECK (route IN
        ('oral', 'injection', 'topical', 'eye', 'ear', 'soak', 'nebulized', 'other')),
    every_hours   INTEGER NOT NULL CHECK (every_hours BETWEEN 1 AND 2160),
    doses_total   INTEGER NOT NULL CHECK (doses_total BETWEEN 1 AND 200),
    start_at      TEXT    NOT NULL,
    prescribed_by TEXT    NOT NULL DEFAULT '',
    notes         TEXT    NOT NULL DEFAULT '',
    stopped_at    TEXT,
    created_by    INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at    TEXT    NOT NULL
);
CREATE INDEX treatments_animal ON treatments (animal_id, start_at);

CREATE TABLE treatment_doses (
    id           INTEGER PRIMARY KEY,
    treatment_id INTEGER NOT NULL REFERENCES treatments (id) ON DELETE CASCADE,
    due_at       TEXT    NOT NULL,
    given_at     TEXT,
    given_by     INTEGER REFERENCES users (id) ON DELETE SET NULL,
    skipped      INTEGER NOT NULL DEFAULT 0 CHECK (skipped IN (0, 1)),
    note         TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX treatment_doses_due ON treatment_doses (due_at, given_at, skipped);
CREATE INDEX treatment_doses_treatment ON treatment_doses (treatment_id, due_at);

CREATE TABLE recurring_care (
    id            INTEGER PRIMARY KEY,
    animal_id     INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    name          TEXT    NOT NULL,
    interval_days INTEGER NOT NULL CHECK (interval_days BETWEEN 1 AND 3650),
    next_due      TEXT    NOT NULL,                -- YYYY-MM-DD
    last_done     TEXT,
    active        INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at    TEXT    NOT NULL
);
CREATE INDEX recurring_care_due ON recurring_care (active, next_due);
CREATE INDEX recurring_care_animal ON recurring_care (animal_id);

CREATE TABLE recurring_care_log (
    id                INTEGER PRIMARY KEY,
    recurring_care_id INTEGER NOT NULL REFERENCES recurring_care (id) ON DELETE CASCADE,
    done_on           TEXT    NOT NULL,
    by_user           INTEGER REFERENCES users (id) ON DELETE SET NULL,
    note              TEXT    NOT NULL DEFAULT '',
    created_at        TEXT    NOT NULL
);

-- Existing animals get their species' default recurring care, due from their intake date
-- (vaccines and intake fecal tests are normally done on arrival).
INSERT INTO recurring_care (animal_id, name, interval_days, next_due, created_at)
SELECT a.id, r.name, r.interval_days, a.intake_date, strftime('%Y-%m-%dT%H:%M:%fZ', 'now')
  FROM animals a JOIN species_recurring r ON r.species_id = a.species_id
 WHERE a.status IN ('quarantine', 'medical_hold', 'available', 'adoption_pending', 'not_available', 'ambassador');

-- SQLite can't alter a CHECK constraint: rebuild animal_events with the new 'medical' kind.
CREATE TABLE animal_events_new (
    id        INTEGER PRIMARY KEY,
    animal_id INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    kind      TEXT    NOT NULL CHECK (kind IN ('intake', 'status', 'moved', 'brumation', 'edited', 'photo', 'medical')),
    at        TEXT    NOT NULL,
    user_id   INTEGER REFERENCES users (id) ON DELETE SET NULL,
    summary   TEXT    NOT NULL
);
INSERT INTO animal_events_new (id, animal_id, kind, at, user_id, summary)
SELECT id, animal_id, kind, at, user_id, summary FROM animal_events;
DROP TABLE animal_events;
ALTER TABLE animal_events_new RENAME TO animal_events;
CREATE INDEX animal_events_animal ON animal_events (animal_id, at);
