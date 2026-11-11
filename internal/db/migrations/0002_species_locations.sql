-- M2: species library (synced from internal/library), traits (morph genes / localities / breeds),
-- default recurring care per species, and locations (rooms, enclosures, offsite).

CREATE TABLE species (
    id                       INTEGER PRIMARY KEY,
    library_key              TEXT UNIQUE,              -- NULL = custom species made by this rescue
    customized               INTEGER NOT NULL DEFAULT 0 CHECK (customized IN (0, 1)),
    common_name              TEXT    NOT NULL,
    scientific_name          TEXT    NOT NULL DEFAULT '',
    grp                      TEXT    NOT NULL CHECK (grp IN ('reptile', 'amphibian', 'mammal', 'bird', 'fish', 'invertebrate')),
    variant_kind             TEXT    NOT NULL DEFAULT 'none' CHECK (variant_kind IN ('morph', 'locality', 'breed', 'none')),
    diet                     TEXT    NOT NULL DEFAULT '' CHECK (diet IN ('', 'insectivore', 'carnivore', 'herbivore', 'omnivore', 'frugivore', 'piscivore')),
    food_items               TEXT    NOT NULL DEFAULT '',  -- one per line, in quick-log order
    feed_interval_juv_days   INTEGER NOT NULL DEFAULT 0 CHECK (feed_interval_juv_days BETWEEN 0 AND 365),
    feed_interval_adult_days INTEGER NOT NULL DEFAULT 0 CHECK (feed_interval_adult_days BETWEEN 0 AND 365),
    temp_hot_c               REAL,                     -- NULL = not applicable
    temp_cool_c              REAL,
    humidity_min             INTEGER CHECK (humidity_min BETWEEN 0 AND 100),
    humidity_max             INTEGER CHECK (humidity_max BETWEEN 0 AND 100),
    uvb                      TEXT    NOT NULL DEFAULT 'none' CHECK (uvb IN ('none', 'low', 'medium', 'high')),
    min_enclosure            TEXT    NOT NULL DEFAULT '',
    adult_size               TEXT    NOT NULL DEFAULT '',
    lifespan                 TEXT    NOT NULL DEFAULT '',
    skill                    INTEGER NOT NULL DEFAULT 1 CHECK (skill BETWEEN 1 AND 3),
    venomous                 INTEGER NOT NULL DEFAULT 0 CHECK (venomous IN (0, 1)),
    permit_note              TEXT    NOT NULL DEFAULT '',
    brumates                 INTEGER NOT NULL DEFAULT 0 CHECK (brumates IN (0, 1)),
    care_notes               TEXT    NOT NULL DEFAULT '',
    base_fee_cents           INTEGER CHECK (base_fee_cents >= 0),
    common_in_rescue         INTEGER NOT NULL DEFAULT 0 CHECK (common_in_rescue IN (0, 1)),
    reviewed                 INTEGER NOT NULL DEFAULT 0 CHECK (reviewed IN (0, 1)),
    active                   INTEGER NOT NULL DEFAULT 0 CHECK (active IN (0, 1)),  -- 1 = this rescue uses it
    created_at               TEXT    NOT NULL,
    updated_at               TEXT    NOT NULL
);
CREATE INDEX species_active ON species (active, grp, common_name);

CREATE TABLE traits (
    id              INTEGER PRIMARY KEY,
    species_id      INTEGER NOT NULL REFERENCES species (id) ON DELETE CASCADE,
    library_key     TEXT,                              -- NULL = added by this rescue
    customized      INTEGER NOT NULL DEFAULT 0 CHECK (customized IN (0, 1)),
    kind            TEXT    NOT NULL CHECK (kind IN ('gene', 'locality', 'breed')),
    name            TEXT    NOT NULL,
    inheritance     TEXT    CHECK (inheritance IN ('recessive', 'codominant', 'dominant', 'polygenic')),
    aliases         TEXT    NOT NULL DEFAULT '',
    fee_addon_cents INTEGER CHECK (fee_addon_cents >= 0),
    active          INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at      TEXT    NOT NULL,
    updated_at      TEXT    NOT NULL,
    UNIQUE (species_id, library_key)
);
CREATE INDEX traits_species ON traits (species_id, active, name);

CREATE TABLE species_recurring (
    id            INTEGER PRIMARY KEY,
    species_id    INTEGER NOT NULL REFERENCES species (id) ON DELETE CASCADE,
    position      INTEGER NOT NULL DEFAULT 0,
    name          TEXT    NOT NULL,
    interval_days INTEGER NOT NULL CHECK (interval_days > 0)
);
CREATE INDEX species_recurring_species ON species_recurring (species_id, position);

CREATE TABLE locations (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL,
    kind       TEXT    NOT NULL DEFAULT 'room' CHECK (kind IN ('room', 'enclosure', 'offsite')),
    parent_id  INTEGER REFERENCES locations (id) ON DELETE SET NULL,
    capacity   INTEGER CHECK (capacity >= 0),
    notes      TEXT    NOT NULL DEFAULT '',
    active     INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at TEXT    NOT NULL,
    updated_at TEXT    NOT NULL
);
CREATE INDEX locations_parent ON locations (parent_id, active, name);
