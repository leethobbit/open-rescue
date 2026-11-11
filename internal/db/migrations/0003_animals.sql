-- M3: animals, their morph/locality/breed traits, the care log, an animal event history
-- (intake, status changes, moves, brumation) and uploaded files (photos).

CREATE TABLE files (
    id          INTEGER PRIMARY KEY,
    owner_type  TEXT    NOT NULL CHECK (owner_type IN ('animal')),
    owner_id    INTEGER NOT NULL,
    kind        TEXT    NOT NULL CHECK (kind IN ('photo', 'document')),
    filename    TEXT    NOT NULL DEFAULT '',   -- original name, for display only
    mime        TEXT    NOT NULL,
    bytes       INTEGER NOT NULL,
    path        TEXT    NOT NULL,              -- relative to <data>/files
    thumb_path  TEXT    NOT NULL DEFAULT '',
    width       INTEGER NOT NULL DEFAULT 0,
    height      INTEGER NOT NULL DEFAULT 0,
    uploaded_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at  TEXT    NOT NULL
);
CREATE INDEX files_owner ON files (owner_type, owner_id, created_at);

CREATE TABLE animals (
    id                          INTEGER PRIMARY KEY,           -- tag is printf('A-%05d', id)
    name                        TEXT    NOT NULL DEFAULT '',
    species_id                  INTEGER NOT NULL REFERENCES species (id) ON DELETE RESTRICT,
    sex                         TEXT    NOT NULL DEFAULT 'unknown' CHECK (sex IN ('male', 'female', 'unknown')),
    life_stage                  TEXT    NOT NULL DEFAULT 'adult' CHECK (life_stage IN ('juvenile', 'adult')),
    birth_date                  TEXT,                          -- YYYY-MM-DD
    birth_date_estimated        INTEGER NOT NULL DEFAULT 0 CHECK (birth_date_estimated IN (0, 1)),
    intake_date                 TEXT    NOT NULL,              -- YYYY-MM-DD, can be backdated
    intake_type                 TEXT    NOT NULL DEFAULT 'owner_surrender' CHECK (intake_type IN
        ('owner_surrender', 'stray', 'transfer_in', 'seized', 'born_in_care', 'returned', 'other')),
    intake_condition            TEXT    NOT NULL DEFAULT 'unknown' CHECK (intake_condition IN
        ('healthy', 'sick', 'injured', 'underweight', 'unknown')),
    intake_from                 TEXT    NOT NULL DEFAULT '',   -- who it came from; staff-only until People (M6)
    intake_notes                TEXT    NOT NULL DEFAULT '',
    status                      TEXT    NOT NULL DEFAULT 'quarantine' CHECK (status IN
        ('quarantine', 'medical_hold', 'available', 'adoption_pending', 'not_available', 'ambassador',
         'adopted', 'transferred_out', 'returned_to_owner', 'released', 'died', 'euthanized')),
    location_id                 INTEGER REFERENCES locations (id) ON DELETE SET NULL,
    brumating                   INTEGER NOT NULL DEFAULT 0 CHECK (brumating IN (0, 1)),
    alerts                      TEXT    NOT NULL DEFAULT '',   -- one per line, shown in red
    special_diet                TEXT    NOT NULL DEFAULT '',
    adoption_notes              TEXT    NOT NULL DEFAULT '',
    description                 TEXT    NOT NULL DEFAULT '',
    skill_override              INTEGER CHECK (skill_override BETWEEN 1 AND 3),
    feed_interval_override_days INTEGER CHECK (feed_interval_override_days BETWEEN 1 AND 365),
    fee_cents                   INTEGER CHECK (fee_cents >= 0),  -- NULL = use the suggested fee
    microchip                   TEXT    NOT NULL DEFAULT '',
    alt_id                      TEXT    NOT NULL DEFAULT '',   -- the rescue's own/paper ID
    primary_photo_id            INTEGER REFERENCES files (id) ON DELETE SET NULL,
    outcome_date                TEXT,
    outcome_notes               TEXT    NOT NULL DEFAULT '',
    created_by                  INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at                  TEXT    NOT NULL,
    updated_at                  TEXT    NOT NULL
);
CREATE INDEX animals_status ON animals (status, intake_date);
CREATE INDEX animals_species ON animals (species_id);
CREATE INDEX animals_location ON animals (location_id);

CREATE TABLE animal_traits (
    animal_id    INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    trait_id     INTEGER NOT NULL REFERENCES traits (id) ON DELETE CASCADE,
    zygosity     TEXT    NOT NULL DEFAULT 'visual' CHECK (zygosity IN ('visual', 'het', 'possible_het', 'super')),
    possible_pct INTEGER CHECK (possible_pct BETWEEN 1 AND 99),
    PRIMARY KEY (animal_id, trait_id)
);

CREATE TABLE care_logs (
    id           INTEGER PRIMARY KEY,
    animal_id    INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    kind         TEXT    NOT NULL CHECK (kind IN ('fed', 'refused', 'regurgitated', 'shed', 'weight', 'cleaned', 'note')),
    occurred_at  TEXT    NOT NULL,
    user_id      INTEGER REFERENCES users (id) ON DELETE SET NULL,
    food_item    TEXT    NOT NULL DEFAULT '',
    quantity     INTEGER CHECK (quantity BETWEEN 1 AND 1000),
    weight_g     INTEGER CHECK (weight_g BETWEEN 1 AND 500000),
    shed_quality TEXT    CHECK (shed_quality IN ('complete', 'stuck', 'partial')),
    note         TEXT    NOT NULL DEFAULT '',
    created_at   TEXT    NOT NULL
);
CREATE INDEX care_logs_animal ON care_logs (animal_id, occurred_at);
CREATE INDEX care_logs_kind ON care_logs (kind, animal_id, occurred_at);

CREATE TABLE animal_events (
    id        INTEGER PRIMARY KEY,
    animal_id INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    kind      TEXT    NOT NULL CHECK (kind IN ('intake', 'status', 'moved', 'brumation', 'edited', 'photo')),
    at        TEXT    NOT NULL,
    user_id   INTEGER REFERENCES users (id) ON DELETE SET NULL,
    summary   TEXT    NOT NULL
);
CREATE INDEX animal_events_animal ON animal_events (animal_id, at);
