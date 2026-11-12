-- migrate: foreign_keys=off
-- M6: people (volunteers, fosters, adopters, donors, partners...), their tags and onboarding
-- checklists, foster placements, and links from animals and users to people.
-- Runs with foreign keys off because `files` is rebuilt (animals.primary_photo_id references it).

CREATE TABLE people (
    id            INTEGER PRIMARY KEY,
    first_name    TEXT    NOT NULL DEFAULT '',
    last_name     TEXT    NOT NULL DEFAULT '',
    organization  TEXT    NOT NULL DEFAULT '',   -- for partner rescues, shelters, vet clinics
    email         TEXT    NOT NULL DEFAULT '',
    phone         TEXT    NOT NULL DEFAULT '',
    address       TEXT    NOT NULL DEFAULT '',
    city          TEXT    NOT NULL DEFAULT '',
    region        TEXT    NOT NULL DEFAULT '',
    postal_code   TEXT    NOT NULL DEFAULT '',
    notes         TEXT    NOT NULL DEFAULT '',
    skill         INTEGER CHECK (skill BETWEEN 1 AND 3),
    species_kept  TEXT    NOT NULL DEFAULT '',
    do_not_adopt  INTEGER NOT NULL DEFAULT 0 CHECK (do_not_adopt IN (0, 1)),
    dna_reason    TEXT    NOT NULL DEFAULT '',
    active        INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1)),
    created_at    TEXT    NOT NULL,
    updated_at    TEXT    NOT NULL
);
CREATE INDEX people_name ON people (last_name, first_name);
CREATE INDEX people_email ON people (email);

CREATE TABLE person_tags (
    person_id INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    tag       TEXT    NOT NULL CHECK (tag IN ('volunteer', 'foster', 'adopter', 'donor', 'surrenderer', 'vet', 'staff', 'board', 'partner')),
    status    TEXT    NOT NULL DEFAULT 'active' CHECK (status IN ('applicant', 'active', 'inactive')),
    since     TEXT    NOT NULL,
    PRIMARY KEY (person_id, tag)
);
CREATE INDEX person_tags_tag ON person_tags (tag, status);

CREATE TABLE checklist_templates (
    id         INTEGER PRIMARY KEY,
    tag        TEXT    NOT NULL,
    position   INTEGER NOT NULL DEFAULT 0,
    label      TEXT    NOT NULL,
    needs_file INTEGER NOT NULL DEFAULT 0 CHECK (needs_file IN (0, 1)),
    active     INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
);
INSERT INTO checklist_templates (tag, position, label, needs_file) VALUES
    ('volunteer', 1, 'Application received', 0),
    ('volunteer', 2, 'Signed waiver', 1),
    ('volunteer', 3, 'Orientation completed', 0),
    ('volunteer', 4, 'Animal handling training', 0),
    ('foster', 1, 'Foster application received', 0),
    ('foster', 2, 'Home check done', 0),
    ('foster', 3, 'Enclosure or setup approved', 0),
    ('foster', 4, 'Foster agreement signed', 1),
    ('adopter', 1, 'Adoption application received', 0),
    ('adopter', 2, 'References checked', 0),
    ('adopter', 3, 'Adoption contract signed', 1);

-- Rebuild files to allow person-owned files (signed waivers, agreements).
CREATE TABLE files_new (
    id          INTEGER PRIMARY KEY,
    owner_type  TEXT    NOT NULL CHECK (owner_type IN ('animal', 'person')),
    owner_id    INTEGER NOT NULL,
    kind        TEXT    NOT NULL CHECK (kind IN ('photo', 'document')),
    filename    TEXT    NOT NULL DEFAULT '',
    mime        TEXT    NOT NULL,
    bytes       INTEGER NOT NULL,
    path        TEXT    NOT NULL,
    thumb_path  TEXT    NOT NULL DEFAULT '',
    width       INTEGER NOT NULL DEFAULT 0,
    height      INTEGER NOT NULL DEFAULT 0,
    uploaded_by INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at  TEXT    NOT NULL
);
INSERT INTO files_new SELECT id, owner_type, owner_id, kind, filename, mime, bytes, path, thumb_path, width, height,
    uploaded_by, created_at FROM files;
DROP TABLE files;
ALTER TABLE files_new RENAME TO files;
CREATE INDEX files_owner ON files (owner_type, owner_id, created_at);

CREATE TABLE checklist_items (
    person_id   INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    template_id INTEGER NOT NULL REFERENCES checklist_templates (id) ON DELETE CASCADE,
    done_at     TEXT    NOT NULL,
    done_by     INTEGER REFERENCES users (id) ON DELETE SET NULL,
    file_id     INTEGER REFERENCES files (id) ON DELETE SET NULL,
    PRIMARY KEY (person_id, template_id)
);

CREATE TABLE foster_placements (
    id         INTEGER PRIMARY KEY,
    animal_id  INTEGER NOT NULL REFERENCES animals (id) ON DELETE CASCADE,
    person_id  INTEGER NOT NULL REFERENCES people (id) ON DELETE CASCADE,
    started_on TEXT    NOT NULL,
    ended_on   TEXT,
    notes      TEXT    NOT NULL DEFAULT ''
);
CREATE INDEX foster_placements_person ON foster_placements (person_id, ended_on);
CREATE INDEX foster_placements_animal ON foster_placements (animal_id, ended_on);

ALTER TABLE animals ADD COLUMN intake_person_id INTEGER REFERENCES people (id) ON DELETE SET NULL;
ALTER TABLE animals ADD COLUMN foster_person_id INTEGER REFERENCES people (id) ON DELETE SET NULL;
ALTER TABLE animals ADD COLUMN outcome_person_id INTEGER REFERENCES people (id) ON DELETE SET NULL;
ALTER TABLE animals ADD COLUMN outcome_fee_cents INTEGER CHECK (outcome_fee_cents >= 0);
ALTER TABLE users ADD COLUMN person_id INTEGER REFERENCES people (id) ON DELETE SET NULL;

-- Everyone with a login becomes a person (so shifts and onboarding can refer to them).
INSERT INTO people (first_name, last_name, email, created_at, updated_at)
SELECT CASE WHEN instr(trim(display_name), ' ') > 0 THEN substr(trim(display_name), 1, instr(trim(display_name), ' ') - 1) ELSE trim(display_name) END,
       CASE WHEN instr(trim(display_name), ' ') > 0 THEN trim(substr(trim(display_name), instr(trim(display_name), ' ') + 1)) ELSE '' END,
       email, created_at, created_at
  FROM users;
UPDATE users SET person_id = (SELECT p.id FROM people p WHERE p.email = users.email COLLATE NOCASE ORDER BY p.id LIMIT 1);
INSERT INTO person_tags (person_id, tag, status, since)
SELECT person_id, CASE role WHEN 'volunteer' THEN 'volunteer' ELSE 'staff' END, 'active', substr(created_at, 1, 10)
  FROM users WHERE person_id IS NOT NULL;
