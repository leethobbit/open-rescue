-- M7: calendar items (shifts, events, vet appointments, meetings), weekly series,
-- and assignments of people to items with attendance (which feeds volunteer hours).

CREATE TABLE calendar_series (
    id         INTEGER PRIMARY KEY,
    weekdays   INTEGER NOT NULL CHECK (weekdays BETWEEN 1 AND 127), -- bit 0 = Sunday ... bit 6 = Saturday
    until_date TEXT    NOT NULL,                                     -- YYYY-MM-DD, inclusive
    created_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at TEXT    NOT NULL
);

CREATE TABLE calendar_items (
    id         INTEGER PRIMARY KEY,
    kind       TEXT    NOT NULL CHECK (kind IN ('shift', 'event', 'vet', 'meeting')),
    title      TEXT    NOT NULL,
    starts_at  TEXT    NOT NULL,              -- UTC
    ends_at    TEXT    NOT NULL,              -- UTC, after starts_at
    place      TEXT    NOT NULL DEFAULT '',
    notes      TEXT    NOT NULL DEFAULT '',
    needed     INTEGER NOT NULL DEFAULT 0 CHECK (needed BETWEEN 0 AND 99), -- people needed (shifts)
    animal_id  INTEGER REFERENCES animals (id) ON DELETE SET NULL,          -- vet appointments
    series_id  INTEGER REFERENCES calendar_series (id) ON DELETE SET NULL,
    created_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL,
    CHECK (ends_at > starts_at)
);
CREATE INDEX calendar_items_start ON calendar_items (starts_at);
CREATE INDEX calendar_items_series ON calendar_items (series_id, starts_at);
CREATE INDEX calendar_items_animal ON calendar_items (animal_id, starts_at);

CREATE TABLE assignments (
    item_id   INTEGER NOT NULL REFERENCES calendar_items (id) ON DELETE CASCADE,
    person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    attended  INTEGER CHECK (attended IN (0, 1)),          -- NULL until someone marks it
    minutes   INTEGER CHECK (minutes BETWEEN 0 AND 1440),  -- hours credited, set when marked attended
    marked_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    marked_at TEXT,
    PRIMARY KEY (item_id, person_id)
);
CREATE INDEX assignments_person ON assignments (person_id);
