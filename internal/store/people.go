package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Person tags and their statuses.
var (
	PersonTags   = []string{"volunteer", "foster", "adopter", "donor", "surrenderer", "vet", "staff", "board", "partner"}
	TagStatuses  = []string{"applicant", "active", "inactive"}
	ChecklistTag = map[string]bool{"volunteer": true, "foster": true, "adopter": true}
)

// Person is anyone the rescue deals with: volunteers, fosters, adopters,
// donors, surrenderers, vets, partner organizations.
type Person struct {
	ID           int64
	FirstName    string
	LastName     string
	Organization string
	Email        string
	Phone        string
	Address      string
	City         string
	Region       string
	PostalCode   string
	Notes        string
	Skill        *int
	SpeciesKept  string
	DoNotAdopt   bool
	DNAReason    string
	Active       bool
	CreatedAt    string
	Tags         []PersonTag // filled by PersonByID and ListPeople
	UserID       int64       // linked login, if any
}

type PersonTag struct {
	Tag    string
	Status string
	Since  string
}

// Name is "First Last", the organization, or both.
func (p Person) Name() string {
	n := strings.TrimSpace(p.FirstName + " " + p.LastName)
	switch {
	case n == "" && p.Organization != "":
		return p.Organization
	case n == "":
		return fmt.Sprintf("Person #%d", p.ID)
	case p.Organization != "":
		return n + " (" + p.Organization + ")"
	}
	return n
}

// HasTag reports whether the person carries tag (any status).
func (p Person) HasTag(tag string) bool {
	for _, t := range p.Tags {
		if t.Tag == tag {
			return true
		}
	}
	return false
}

const personCols = `p.id, p.first_name, p.last_name, p.organization, p.email, p.phone, p.address, p.city, p.region,
	p.postal_code, p.notes, p.skill, p.species_kept, p.do_not_adopt, p.dna_reason, p.active, p.created_at,
	COALESCE((SELECT u.id FROM users u WHERE u.person_id = p.id LIMIT 1), 0)`

func scanPerson(row interface{ Scan(...any) error }) (Person, error) {
	var p Person
	var skill sql.NullInt64
	var dna, active int
	err := row.Scan(&p.ID, &p.FirstName, &p.LastName, &p.Organization, &p.Email, &p.Phone, &p.Address, &p.City,
		&p.Region, &p.PostalCode, &p.Notes, &skill, &p.SpeciesKept, &dna, &p.DNAReason, &active, &p.CreatedAt, &p.UserID)
	p.Skill, p.DoNotAdopt, p.Active = intPtr(skill), dna == 1, active == 1
	return p, err
}

// PersonFilter narrows ListPeople.
type PersonFilter struct {
	Tag             string
	Query           string
	IncludeInactive bool
	Limit           int
}

func (s *Store) ListPeople(ctx context.Context, f PersonFilter) ([]Person, error) {
	var where []string
	var args []any
	if !f.IncludeInactive {
		where = append(where, "p.active = 1")
	}
	if f.Tag != "" {
		where, args = append(where, "EXISTS (SELECT 1 FROM person_tags t WHERE t.person_id = p.id AND t.tag = ?)"), append(args, f.Tag)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + escapeLike(q) + "%"
		where = append(where, `((p.first_name || ' ' || p.last_name) LIKE ? ESCAPE '\' OR p.organization LIKE ? ESCAPE '\'
			OR p.email LIKE ? ESCAPE '\' OR p.phone LIKE ? ESCAPE '\')`)
		args = append(args, like, like, like, like)
	}
	q := `SELECT ` + personCols + ` FROM people p`
	if len(where) > 0 {
		q += ` WHERE ` + strings.Join(where, " AND ")
	}
	limit := f.Limit
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	q += ` ORDER BY p.active DESC, CASE WHEN p.last_name = '' THEN p.organization ELSE p.last_name END COLLATE NOCASE,
		p.first_name COLLATE NOCASE LIMIT ?`
	rows, err := s.DB.QueryContext(ctx, q, append(args, limit)...)
	if err != nil {
		return nil, fmt.Errorf("listing people: %w", err)
	}
	defer rows.Close()
	var out []Person
	for rows.Next() {
		p, err := scanPerson(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, s.attachTags(ctx, out)
}

func (s *Store) attachTags(ctx context.Context, people []Person) error {
	if len(people) == 0 {
		return nil
	}
	idx := map[int64]int{}
	ids := make([]string, len(people))
	for i, p := range people {
		idx[p.ID] = i
		ids[i] = strconv.FormatInt(p.ID, 10)
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT person_id, tag, status, since FROM person_tags
		WHERE person_id IN (`+strings.Join(ids, ",")+`) ORDER BY tag`)
	if err != nil {
		return fmt.Errorf("loading tags: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var t PersonTag
		if err := rows.Scan(&id, &t.Tag, &t.Status, &t.Since); err != nil {
			return err
		}
		p := &people[idx[id]]
		p.Tags = append(p.Tags, t)
	}
	return rows.Err()
}

func (s *Store) PersonByID(ctx context.Context, id int64) (Person, error) {
	p, err := scanPerson(s.DB.QueryRowContext(ctx, `SELECT `+personCols+` FROM people p WHERE p.id = ?`, id))
	if err != nil {
		return Person{}, fmt.Errorf("person %d: %w", id, notFound(err))
	}
	list := []Person{p}
	if err := s.attachTags(ctx, list); err != nil {
		return Person{}, err
	}
	return list[0], nil
}

func personValues(p Person) []any {
	t := strings.TrimSpace
	return []any{t(p.FirstName), t(p.LastName), t(p.Organization), t(p.Email), t(p.Phone), t(p.Address), t(p.City),
		t(p.Region), t(p.PostalCode), t(p.Notes), nullInt(p.Skill), t(p.SpeciesKept), boolInt(p.DoNotAdopt), t(p.DNAReason)}
}

const personEditCols = `first_name, last_name, organization, email, phone, address, city, region, postal_code, notes,
	skill, species_kept, do_not_adopt, dna_reason`

func (s *Store) CreatePerson(ctx context.Context, q Querier, p Person, now time.Time) (int64, error) {
	ts := FormatTime(now)
	res, err := q.ExecContext(ctx, `INSERT INTO people (`+personEditCols+`, active, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, ?, ?)`, append(personValues(p), ts, ts)...)
	if err != nil {
		return 0, fmt.Errorf("creating person: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) UpdatePerson(ctx context.Context, q Querier, p Person, now time.Time) error {
	cols := strings.Split(personEditCols, ",")
	for i := range cols {
		cols[i] = strings.TrimSpace(cols[i]) + " = ?"
	}
	args := append(personValues(p), boolInt(p.Active), FormatTime(now), p.ID)
	_, err := q.ExecContext(ctx, `UPDATE people SET `+strings.Join(cols, ", ")+`, active = ?, updated_at = ? WHERE id = ?`, args...)
	if err != nil {
		return fmt.Errorf("updating person %d: %w", p.ID, err)
	}
	return nil
}

// SetTag adds or updates a tag; status "" removes it.
func (s *Store) SetTag(ctx context.Context, q Querier, personID int64, tag, status, since string) error {
	if status == "" {
		_, err := q.ExecContext(ctx, `DELETE FROM person_tags WHERE person_id = ? AND tag = ?`, personID, tag)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO person_tags (person_id, tag, status, since) VALUES (?, ?, ?, ?)
		ON CONFLICT (person_id, tag) DO UPDATE SET status = excluded.status`, personID, tag, status, since)
	return err
}

// EnsureTag adds a tag as active only if the person doesn't have it yet.
func (s *Store) EnsureTag(ctx context.Context, q Querier, personID int64, tag, since string) error {
	_, err := q.ExecContext(ctx, `INSERT INTO person_tags (person_id, tag, status, since) VALUES (?, ?, 'active', ?)
		ON CONFLICT (person_id, tag) DO NOTHING`, personID, tag, since)
	return err
}

func (s *Store) LinkUserPerson(ctx context.Context, q Querier, userID, personID int64) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET person_id = ? WHERE id = ?`, nullInt64(personID), userID)
	return err
}

// --- onboarding checklists ---

type ChecklistTemplate struct {
	ID        int64
	Tag       string
	Position  int
	Label     string
	NeedsFile bool
	Active    bool
}

type ChecklistEntry struct {
	ChecklistTemplate
	DoneAt   string
	DoneBy   string
	FileID   int64
	FileName string
}

func (s *Store) ChecklistTemplates(ctx context.Context, includeInactive bool) ([]ChecklistTemplate, error) {
	q := `SELECT id, tag, position, label, needs_file, active FROM checklist_templates`
	if !includeInactive {
		q += ` WHERE active = 1`
	}
	rows, err := s.DB.QueryContext(ctx, q+` ORDER BY tag, position, id`)
	if err != nil {
		return nil, fmt.Errorf("listing checklist templates: %w", err)
	}
	defer rows.Close()
	var out []ChecklistTemplate
	for rows.Next() {
		var t ChecklistTemplate
		var nf, active int
		if err := rows.Scan(&t.ID, &t.Tag, &t.Position, &t.Label, &nf, &active); err != nil {
			return nil, err
		}
		t.NeedsFile, t.Active = nf == 1, active == 1
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) ChecklistTemplateByID(ctx context.Context, id int64) (ChecklistTemplate, error) {
	var t ChecklistTemplate
	var nf, active int
	err := s.DB.QueryRowContext(ctx, `SELECT id, tag, position, label, needs_file, active FROM checklist_templates WHERE id = ?`, id).
		Scan(&t.ID, &t.Tag, &t.Position, &t.Label, &nf, &active)
	if err != nil {
		return t, fmt.Errorf("checklist item %d: %w", id, notFound(err))
	}
	t.NeedsFile, t.Active = nf == 1, active == 1
	return t, nil
}

func (s *Store) CreateChecklistTemplate(ctx context.Context, q Querier, t ChecklistTemplate) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO checklist_templates (tag, position, label, needs_file)
		VALUES (?, COALESCE((SELECT max(position) + 1 FROM checklist_templates WHERE tag = ?), 1), ?, ?)`,
		t.Tag, t.Tag, strings.TrimSpace(t.Label), boolInt(t.NeedsFile))
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func (s *Store) UpdateChecklistTemplate(ctx context.Context, q Querier, t ChecklistTemplate) error {
	_, err := q.ExecContext(ctx, `UPDATE checklist_templates SET label = ?, needs_file = ?, active = ? WHERE id = ?`,
		strings.TrimSpace(t.Label), boolInt(t.NeedsFile), boolInt(t.Active), t.ID)
	return err
}

// Checklist returns the active checklist for one tag with this person's progress.
func (s *Store) Checklist(ctx context.Context, personID int64, tag string) ([]ChecklistEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT t.id, t.tag, t.position, t.label, t.needs_file, t.active,
		COALESCE(i.done_at, ''), COALESCE(u.display_name, ''), COALESCE(i.file_id, 0), COALESCE(f.filename, '')
		FROM checklist_templates t
		LEFT JOIN checklist_items i ON i.template_id = t.id AND i.person_id = ?
		LEFT JOIN users u ON u.id = i.done_by
		LEFT JOIN files f ON f.id = i.file_id
		WHERE t.tag = ? AND (t.active = 1 OR i.done_at IS NOT NULL) ORDER BY t.position, t.id`, personID, tag)
	if err != nil {
		return nil, fmt.Errorf("loading checklist: %w", err)
	}
	defer rows.Close()
	var out []ChecklistEntry
	for rows.Next() {
		var e ChecklistEntry
		var nf, active int
		if err := rows.Scan(&e.ID, &e.Tag, &e.Position, &e.Label, &nf, &active, &e.DoneAt, &e.DoneBy, &e.FileID, &e.FileName); err != nil {
			return nil, err
		}
		e.NeedsFile, e.Active = nf == 1, active == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

func (s *Store) MarkChecklist(ctx context.Context, q Querier, personID, templateID int64, done bool, fileID, userID int64, now time.Time) error {
	if !done {
		_, err := q.ExecContext(ctx, `DELETE FROM checklist_items WHERE person_id = ? AND template_id = ?`, personID, templateID)
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO checklist_items (person_id, template_id, done_at, done_by, file_id) VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (person_id, template_id) DO UPDATE SET file_id = COALESCE(excluded.file_id, checklist_items.file_id)`,
		personID, templateID, FormatTime(now), nullInt64(userID), nullInt64(fileID))
	return err
}

// --- fosters and links to animals ---

func (s *Store) StartFoster(ctx context.Context, q Querier, animalID, personID int64, date string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE foster_placements SET ended_on = ? WHERE animal_id = ? AND ended_on IS NULL`, date, animalID); err != nil {
		return err
	}
	if _, err := q.ExecContext(ctx, `INSERT INTO foster_placements (animal_id, person_id, started_on) VALUES (?, ?, ?)`,
		animalID, personID, date); err != nil {
		return fmt.Errorf("starting foster: %w", err)
	}
	_, err := q.ExecContext(ctx, `UPDATE animals SET foster_person_id = ?, location_id = NULL, updated_at = ? WHERE id = ?`,
		personID, FormatTime(now), animalID)
	return err
}

func (s *Store) EndFoster(ctx context.Context, q Querier, animalID int64, date string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE foster_placements SET ended_on = ? WHERE animal_id = ? AND ended_on IS NULL`, date, animalID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE animals SET foster_person_id = NULL, updated_at = ? WHERE id = ?`, FormatTime(now), animalID)
	return err
}

// LinkedAnimal is an animal related to a person, and how.
type LinkedAnimal struct {
	AnimalRef
	Relation string // fostering, fostered, adopted, surrendered, returned, transferred
	On       string
	Until    string
}

// PersonAnimals lists every animal tied to a person, newest first.
func (s *Store) PersonAnimals(ctx context.Context, personID int64) ([]LinkedAnimal, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT `+refCols+`, CASE WHEN fp.ended_on IS NULL THEN 'fostering' ELSE 'fostered' END, fp.started_on, COALESCE(fp.ended_on, '')
		  FROM foster_placements fp`+fmt.Sprintf(refJoin, "fp.animal_id")+` WHERE fp.person_id = ?
		UNION ALL
		SELECT `+refCols+`, CASE a.status WHEN 'adopted' THEN 'adopted' WHEN 'returned_to_owner' THEN 'returned'
		       WHEN 'transferred_out' THEN 'transferred' ELSE 'outcome' END, COALESCE(a.outcome_date, ''), ''
		  FROM animals a JOIN species s ON s.id = a.species_id LEFT JOIN locations l ON l.id = a.location_id
		  LEFT JOIN locations lp ON lp.id = l.parent_id WHERE a.outcome_person_id = ?
		UNION ALL
		SELECT `+refCols+`, 'surrendered', a.intake_date, ''
		  FROM animals a JOIN species s ON s.id = a.species_id LEFT JOIN locations l ON l.id = a.location_id
		  LEFT JOIN locations lp ON lp.id = l.parent_id WHERE a.intake_person_id = ?
		ORDER BY 9 DESC`, personID, personID, personID)
	if err != nil {
		return nil, fmt.Errorf("person's animals: %w", err)
	}
	defer rows.Close()
	var out []LinkedAnimal
	for rows.Next() {
		var l LinkedAnimal
		if err := rows.Scan(append(refPtrs(&l.AnimalRef), &l.Relation, &l.On, &l.Until)...); err != nil {
			return nil, err
		}
		out = append(out, l)
	}
	return out, rows.Err()
}

// SetIntakePerson links who an animal came from.
func (s *Store) SetIntakePerson(ctx context.Context, q Querier, animalID, personID int64) error {
	_, err := q.ExecContext(ctx, `UPDATE animals SET intake_person_id = ? WHERE id = ?`, nullInt64(personID), animalID)
	return err
}

// RecordOutcome sets a "left the rescue" status with its date, person, fee and notes,
// and ends any foster placement. Animals leaving also leave their location.
func (s *Store) RecordOutcome(ctx context.Context, q Querier, animalID int64, status, date string, personID int64,
	feeCents *int64, notes string, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE foster_placements SET ended_on = ? WHERE animal_id = ? AND ended_on IS NULL`, date, animalID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `UPDATE animals SET status = ?, outcome_date = ?, outcome_person_id = ?, outcome_fee_cents = ?,
		outcome_notes = ?, foster_person_id = NULL, location_id = NULL, updated_at = ? WHERE id = ?`,
		status, date, nullInt64(personID), nullInt64Ptr(feeCents), strings.TrimSpace(notes), FormatTime(now), animalID)
	if err != nil {
		return fmt.Errorf("recording outcome: %w", err)
	}
	return nil
}

// PersonName reads a person's display name; q may be a transaction that just created them.
func (s *Store) PersonName(ctx context.Context, q Querier, id int64) (string, error) {
	var p Person
	err := q.QueryRowContext(ctx, `SELECT id, first_name, last_name, organization FROM people WHERE id = ?`, id).
		Scan(&p.ID, &p.FirstName, &p.LastName, &p.Organization)
	if err != nil {
		return "", fmt.Errorf("person %d: %w", id, notFound(err))
	}
	return p.Name(), nil
}
