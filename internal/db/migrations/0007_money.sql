-- M8: money. One ledger for income and expenses, expense categories, and the
-- acknowledgment (thank-you letter) state for donations.

CREATE TABLE categories (
    id       INTEGER PRIMARY KEY,
    name     TEXT    NOT NULL UNIQUE COLLATE NOCASE,
    position INTEGER NOT NULL DEFAULT 0,
    active   INTEGER NOT NULL DEFAULT 1 CHECK (active IN (0, 1))
);
INSERT INTO categories (name, position) VALUES
    ('Vet care', 1), ('Food & feeders', 2), ('Supplies', 3), ('Rent & utilities', 4), ('Equipment', 5), ('Other', 6);

CREATE TABLE ledger (
    id                  INTEGER PRIMARY KEY,
    entry_date          TEXT    NOT NULL,                              -- YYYY-MM-DD
    kind                TEXT    NOT NULL CHECK (kind IN ('donation', 'adoption_fee', 'grant', 'other_income', 'expense')),
    amount_cents        INTEGER NOT NULL CHECK (amount_cents >= 0),    -- in-kind: estimated value
    category_id         INTEGER REFERENCES categories (id) ON DELETE SET NULL, -- expenses
    method              TEXT    NOT NULL CHECK (method IN ('cash', 'check', 'card', 'online', 'in_kind', 'other')),
    person_id           INTEGER REFERENCES people (id) ON DELETE SET NULL,     -- donor, adopter, grantor
    payee               TEXT    NOT NULL DEFAULT '',                   -- who an expense was paid to
    animal_id           INTEGER REFERENCES animals (id) ON DELETE SET NULL,
    in_kind_description TEXT    NOT NULL DEFAULT '',
    reference           TEXT    NOT NULL DEFAULT '',                   -- check number, receipt number
    note                TEXT    NOT NULL DEFAULT '',
    acknowledged_at     TEXT,                                          -- thank-you letter sent
    created_by          INTEGER REFERENCES users (id) ON DELETE SET NULL,
    created_at          TEXT    NOT NULL,
    updated_at          TEXT    NOT NULL
);
CREATE INDEX ledger_date ON ledger (entry_date);
CREATE INDEX ledger_person ON ledger (person_id, entry_date);
CREATE INDEX ledger_animal ON ledger (animal_id);

-- Adoption fees recorded by the M6 outcome flow become ledger entries.
INSERT INTO ledger (entry_date, kind, amount_cents, method, person_id, animal_id, note, created_at, updated_at)
SELECT outcome_date, 'adoption_fee', outcome_fee_cents, 'other', outcome_person_id, id, 'Recorded with the adoption',
       updated_at, updated_at
  FROM animals
 WHERE status = 'adopted' AND outcome_fee_cents > 0 AND outcome_date IS NOT NULL AND outcome_date <> '';
