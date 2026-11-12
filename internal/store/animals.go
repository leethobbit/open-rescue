package store

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Status groups. "In care" statuses can be set directly; the rest are set by
// the outcome flow (M6), and in M3 only by staff choosing them explicitly.
var (
	InCareStatuses = []string{"quarantine", "medical_hold", "available", "adoption_pending", "not_available", "ambassador"}
	LeftStatuses   = []string{"adopted", "transferred_out", "returned_to_owner", "released", "died", "euthanized"}
	MedicalHolds   = []string{"quarantine", "medical_hold"}
)

// Animal is one animal record plus a few joined/derived values for display.
type Animal struct {
	ID              int64
	Name            string
	SpeciesID       int64
	SpeciesName     string
	SpeciesSci      string
	SpeciesGroup    string
	VariantKind     string
	SpeciesSkill    int
	Sex             string
	LifeStage       string
	BirthDate       string
	BirthEstimated  bool
	IntakeDate      string
	IntakeType      string
	IntakeCondition string
	IntakeFrom      string
	IntakeNotes     string
	Status          string
	LocationID      int64
	LocationName    string
	LocationParent  string // the room an enclosure sits in
	Brumating       bool
	Alerts          string
	SpecialDiet     string
	AdoptionNotes   string
	Description     string
	SkillOverride   *int
	FeedOverride    *int
	FeeCents        *int64
	Microchip       string
	AltID           string
	PrimaryPhotoID  int64
	OutcomeDate     string
	OutcomeNotes    string
	CreatedAt       string
	UpdatedAt       string

	IntakePersonID    int64
	IntakePersonName  string
	FosterPersonID    int64
	FosterName        string
	OutcomePersonID   int64
	OutcomePersonName string
	OutcomeFeeCents   *int64

	// Derived in queries.
	LastFedAt    string
	LastWeightG  *int
	LastWeightAt string
}

// Tag is the permanent, human-friendly ID.
func (a Animal) Tag() string { return fmt.Sprintf("A-%05d", a.ID) }

// DisplayName is the name, or the tag for unnamed animals.
func (a Animal) DisplayName() string {
	if strings.TrimSpace(a.Name) != "" {
		return a.Name
	}
	return a.Tag()
}

// Place is "In foster with X", "Room › Enclosure", "Room", or "" when no location is set.
func (a Animal) Place() string {
	if a.FosterPersonID != 0 {
		return "In foster with " + a.FosterName
	}
	if a.LocationParent != "" {
		return a.LocationParent + " › " + a.LocationName
	}
	return a.LocationName
}

// Area is the top-level place (the room), used to group the Today feeding list.
func (a Animal) Area() string {
	if a.FosterPersonID != 0 {
		return "In foster"
	}
	if a.LocationParent != "" {
		return a.LocationParent
	}
	return a.LocationName
}

// AlertList splits the alerts text into lines.
func (a Animal) AlertList() []string { return splitLines(a.Alerts) }

// InCare reports whether the animal is still at the rescue (or in foster).
func (a Animal) InCare() bool {
	for _, s := range InCareStatuses {
		if a.Status == s {
			return true
		}
	}
	return false
}

// Skill is the experience level needed: the animal's override or the species'.
func (a Animal) Skill() int {
	if a.SkillOverride != nil {
		return *a.SkillOverride
	}
	return a.SpeciesSkill
}

const animalCols = `a.id, a.name, a.species_id, s.common_name, s.scientific_name, s.grp, s.variant_kind, s.skill,
	a.sex, a.life_stage, COALESCE(a.birth_date, ''), a.birth_date_estimated, a.intake_date, a.intake_type,
	a.intake_condition, a.intake_from, a.intake_notes, a.status, COALESCE(a.location_id, 0), COALESCE(l.name, ''), COALESCE(lp.name, ''),
	a.brumating, a.alerts, a.special_diet, a.adoption_notes, a.description, a.skill_override,
	a.feed_interval_override_days, a.fee_cents, a.microchip, a.alt_id, COALESCE(a.primary_photo_id, 0),
	COALESCE(a.outcome_date, ''), a.outcome_notes, a.created_at, a.updated_at,
	COALESCE((SELECT max(c.occurred_at) FROM care_logs c WHERE c.animal_id = a.id AND c.kind = 'fed'), ''),
	(SELECT c.weight_g FROM care_logs c WHERE c.animal_id = a.id AND c.kind = 'weight' ORDER BY c.occurred_at DESC LIMIT 1),
	COALESCE((SELECT max(c.occurred_at) FROM care_logs c WHERE c.animal_id = a.id AND c.kind = 'weight'), ''),
	COALESCE(a.intake_person_id, 0), COALESCE((SELECT ` + personNameSQL + ` FROM people p WHERE p.id = a.intake_person_id), ''),
	COALESCE(a.foster_person_id, 0), COALESCE((SELECT ` + personNameSQL + ` FROM people p WHERE p.id = a.foster_person_id), ''),
	COALESCE(a.outcome_person_id, 0), COALESCE((SELECT ` + personNameSQL + ` FROM people p WHERE p.id = a.outcome_person_id), ''),
	a.outcome_fee_cents`

// personNameSQL mirrors Person.Name for use in queries (p = people).
const personNameSQL = `CASE WHEN trim(p.first_name || ' ' || p.last_name) = '' THEN p.organization
	ELSE trim(p.first_name || ' ' || p.last_name) END`

const animalFrom = ` FROM animals a JOIN species s ON s.id = a.species_id LEFT JOIN locations l ON l.id = a.location_id
	LEFT JOIN locations lp ON lp.id = l.parent_id`

func scanAnimal(row interface{ Scan(...any) error }) (Animal, error) {
	var a Animal
	var est, brum int
	var skill, feed, wt sql.NullInt64
	var fee, outFee sql.NullInt64
	err := row.Scan(&a.ID, &a.Name, &a.SpeciesID, &a.SpeciesName, &a.SpeciesSci, &a.SpeciesGroup, &a.VariantKind,
		&a.SpeciesSkill, &a.Sex, &a.LifeStage, &a.BirthDate, &est, &a.IntakeDate, &a.IntakeType,
		&a.IntakeCondition, &a.IntakeFrom, &a.IntakeNotes, &a.Status, &a.LocationID, &a.LocationName, &a.LocationParent,
		&brum, &a.Alerts, &a.SpecialDiet, &a.AdoptionNotes, &a.Description, &skill,
		&feed, &fee, &a.Microchip, &a.AltID, &a.PrimaryPhotoID,
		&a.OutcomeDate, &a.OutcomeNotes, &a.CreatedAt, &a.UpdatedAt,
		&a.LastFedAt, &wt, &a.LastWeightAt,
		&a.IntakePersonID, &a.IntakePersonName, &a.FosterPersonID, &a.FosterName,
		&a.OutcomePersonID, &a.OutcomePersonName, &outFee)
	if err != nil {
		return a, err
	}
	a.BirthEstimated, a.Brumating = est == 1, brum == 1
	a.SkillOverride, a.FeedOverride, a.LastWeightG = intPtr(skill), intPtr(feed), intPtr(wt)
	if fee.Valid {
		v := fee.Int64
		a.FeeCents = &v
	}
	if outFee.Valid {
		v := outFee.Int64
		a.OutcomeFeeCents = &v
	}
	return a, nil
}

// AnimalFilter narrows ListAnimals.
type AnimalFilter struct {
	Group      string // in_care (default), available, medical, left, all
	SpeciesID  int64
	LocationID int64
	Query      string
	Limit      int
	Offset     int
}

func statusIn(list []string) (string, []any) {
	ph := strings.TrimSuffix(strings.Repeat("?, ", len(list)), ", ")
	args := make([]any, len(list))
	for i, s := range list {
		args[i] = s
	}
	return "a.status IN (" + ph + ")", args
}

// ListAnimals returns one page of animals and the total matching count.
func (s *Store) ListAnimals(ctx context.Context, f AnimalFilter) ([]Animal, int, error) {
	var where []string
	var args []any
	switch f.Group {
	case "all":
	case "available":
		where = append(where, "a.status = 'available'")
	case "medical":
		w, a := statusIn(MedicalHolds)
		where, args = append(where, w), append(args, a...)
	case "left":
		w, a := statusIn(LeftStatuses)
		where, args = append(where, w), append(args, a...)
	default:
		w, a := statusIn(InCareStatuses)
		where, args = append(where, w), append(args, a...)
	}
	if f.SpeciesID > 0 {
		where, args = append(where, "a.species_id = ?"), append(args, f.SpeciesID)
	}
	if f.LocationID > 0 {
		where = append(where, "(a.location_id = ? OR l.parent_id = ?)")
		args = append(args, f.LocationID, f.LocationID)
	}
	if q := strings.TrimSpace(f.Query); q != "" {
		like := "%" + escapeLike(q) + "%"
		cond := `(a.name LIKE ? ESCAPE '\' OR printf('A-%05d', a.id) LIKE ? ESCAPE '\' OR s.common_name LIKE ? ESCAPE '\'
			OR a.microchip LIKE ? ESCAPE '\' OR a.alt_id LIKE ? ESCAPE '\'
			OR EXISTS (SELECT 1 FROM animal_traits x JOIN traits t ON t.id = x.trait_id
			           WHERE x.animal_id = a.id AND (t.name LIKE ? ESCAPE '\' OR t.aliases LIKE ? ESCAPE '\'))`
		args = append(args, like, like, like, like, like, like, like)
		if n, err := strconv.ParseInt(strings.TrimPrefix(strings.ToUpper(q), "A-"), 10, 64); err == nil {
			cond += ` OR a.id = ?`
			args = append(args, n)
		}
		where = append(where, cond+")")
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}

	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*)`+animalFrom+clause, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("counting animals: %w", err)
	}
	limit := f.Limit
	if limit <= 0 || limit > 500 {
		limit = 60
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+animalCols+animalFrom+clause+
		` ORDER BY a.intake_date DESC, a.id DESC LIMIT ? OFFSET ?`, append(args, limit, f.Offset)...)
	if err != nil {
		return nil, 0, fmt.Errorf("listing animals: %w", err)
	}
	defer rows.Close()
	var out []Animal
	for rows.Next() {
		a, err := scanAnimal(rows)
		if err != nil {
			return nil, 0, fmt.Errorf("scanning animal: %w", err)
		}
		out = append(out, a)
	}
	return out, total, rows.Err()
}

func (s *Store) AnimalByID(ctx context.Context, id int64) (Animal, error) {
	a, err := scanAnimal(s.DB.QueryRowContext(ctx, `SELECT `+animalCols+animalFrom+` WHERE a.id = ?`, id))
	if err != nil {
		return Animal{}, fmt.Errorf("animal %d: %w", id, notFound(err))
	}
	return a, nil
}

func (s *Store) CountAnimals(ctx context.Context) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM animals`).Scan(&n)
	return n, err
}

func (s *Store) CountCareLogs(ctx context.Context, kind string) (int, error) {
	var n int
	err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM care_logs WHERE kind = ?`, kind).Scan(&n)
	return n, err
}

// animalValues lists the columns written by both create and update.
const animalEditCols = `name, species_id, sex, life_stage, birth_date, birth_date_estimated, intake_date, intake_type,
	intake_condition, intake_from, intake_notes, alerts, special_diet, adoption_notes, description, skill_override,
	feed_interval_override_days, fee_cents, microchip, alt_id`

func animalValues(a Animal) []any {
	return []any{strings.TrimSpace(a.Name), a.SpeciesID, a.Sex, a.LifeStage, nullString(a.BirthDate),
		boolInt(a.BirthEstimated), a.IntakeDate, a.IntakeType, a.IntakeCondition, strings.TrimSpace(a.IntakeFrom),
		strings.TrimSpace(a.IntakeNotes), strings.TrimSpace(a.Alerts), strings.TrimSpace(a.SpecialDiet),
		strings.TrimSpace(a.AdoptionNotes), strings.TrimSpace(a.Description), nullInt(a.SkillOverride),
		nullInt(a.FeedOverride), nullInt64Ptr(a.FeeCents), strings.TrimSpace(a.Microchip), strings.TrimSpace(a.AltID)}
}

// CreateAnimal records an intake. Status and location are set here too.
func (s *Store) CreateAnimal(ctx context.Context, q Querier, a Animal, userID int64, now time.Time) (int64, error) {
	ts := FormatTime(now)
	args := append(animalValues(a), a.Status, nullInt64(a.LocationID), nullInt64(userID), ts, ts)
	res, err := q.ExecContext(ctx, `INSERT INTO animals (`+animalEditCols+`, status, location_id, created_by, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, args...)
	if err != nil {
		return 0, fmt.Errorf("creating animal: %w", err)
	}
	return res.LastInsertId()
}

// UpdateAnimal saves the edit form. Status, location and brumation have their own setters.
func (s *Store) UpdateAnimal(ctx context.Context, q Querier, a Animal, now time.Time) error {
	cols := strings.Split(animalEditCols, ",")
	for i := range cols {
		cols[i] = strings.TrimSpace(cols[i]) + " = ?"
	}
	args := append(animalValues(a), FormatTime(now), a.ID)
	if _, err := q.ExecContext(ctx, `UPDATE animals SET `+strings.Join(cols, ", ")+`, updated_at = ? WHERE id = ?`, args...); err != nil {
		return fmt.Errorf("updating animal %d: %w", a.ID, err)
	}
	return nil
}

func (s *Store) SetAnimalStatus(ctx context.Context, q Querier, id int64, status string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE animals SET status = ?, updated_at = ? WHERE id = ?`, status, FormatTime(now), id)
	return err
}

func (s *Store) SetAnimalLocation(ctx context.Context, q Querier, id, locationID int64, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE animals SET location_id = ?, updated_at = ? WHERE id = ?`, nullInt64(locationID), FormatTime(now), id)
	return err
}

func (s *Store) SetAnimalBrumating(ctx context.Context, q Querier, id int64, on bool, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE animals SET brumating = ?, updated_at = ? WHERE id = ?`, boolInt(on), FormatTime(now), id)
	return err
}

func (s *Store) SetPrimaryPhoto(ctx context.Context, q Querier, id, fileID int64, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE animals SET primary_photo_id = ?, updated_at = ? WHERE id = ?`, nullInt64(fileID), FormatTime(now), id)
	return err
}

// DeleteAnimal removes a record entered by mistake (cascades to its logs, traits, events).
func (s *Store) DeleteAnimal(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM animals WHERE id = ?`, id)
	return err
}

// --- traits on animals ---

// AnimalTrait is a gene/locality/breed attached to an animal.
type AnimalTrait struct {
	AnimalID    int64
	TraitID     int64
	Kind        string
	Name        string
	Inheritance string
	Zygosity    string
	Pct         int
}

// AnimalTraits loads traits for many animals at once (no N+1 on list pages).
func (s *Store) AnimalTraits(ctx context.Context, animalIDs []int64) (map[int64][]AnimalTrait, error) {
	out := map[int64][]AnimalTrait{}
	if len(animalIDs) == 0 {
		return out, nil
	}
	ph := strings.TrimSuffix(strings.Repeat("?, ", len(animalIDs)), ", ")
	args := make([]any, len(animalIDs))
	for i, id := range animalIDs {
		args[i] = id
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT x.animal_id, x.trait_id, t.kind, t.name, COALESCE(t.inheritance, ''),
		x.zygosity, COALESCE(x.possible_pct, 0)
		FROM animal_traits x JOIN traits t ON t.id = x.trait_id
		WHERE x.animal_id IN (`+ph+`) ORDER BY t.name COLLATE NOCASE`, args...)
	if err != nil {
		return nil, fmt.Errorf("loading animal traits: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var t AnimalTrait
		if err := rows.Scan(&t.AnimalID, &t.TraitID, &t.Kind, &t.Name, &t.Inheritance, &t.Zygosity, &t.Pct); err != nil {
			return nil, err
		}
		out[t.AnimalID] = append(out[t.AnimalID], t)
	}
	return out, rows.Err()
}

// SetAnimalTraits replaces an animal's traits. Traits not belonging to the
// animal's species are ignored.
func (s *Store) SetAnimalTraits(ctx context.Context, q Querier, animalID, speciesID int64, traits []AnimalTrait) error {
	if _, err := q.ExecContext(ctx, `DELETE FROM animal_traits WHERE animal_id = ?`, animalID); err != nil {
		return fmt.Errorf("clearing animal traits: %w", err)
	}
	for _, t := range traits {
		var pct any
		if t.Zygosity == "possible_het" && t.Pct > 0 {
			pct = t.Pct
		}
		if _, err := q.ExecContext(ctx, `INSERT INTO animal_traits (animal_id, trait_id, zygosity, possible_pct)
			SELECT ?, id, ?, ? FROM traits WHERE id = ? AND species_id = ?`,
			animalID, t.Zygosity, pct, t.TraitID, speciesID); err != nil {
			return fmt.Errorf("adding animal trait: %w", err)
		}
	}
	return nil
}

// --- events and care log ---

func (s *Store) AddAnimalEvent(ctx context.Context, q Querier, animalID int64, kind, summary string, userID int64, at time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO animal_events (animal_id, kind, at, user_id, summary) VALUES (?, ?, ?, ?, ?)`,
		animalID, kind, FormatTime(at), nullInt64(userID), summary)
	if err != nil {
		return fmt.Errorf("adding animal event: %w", err)
	}
	return nil
}

// CareLog is one husbandry entry.
type CareLog struct {
	ID          int64
	AnimalID    int64
	Kind        string
	OccurredAt  time.Time
	UserID      int64
	FoodItem    string
	Quantity    int
	WeightG     int
	ShedQuality string
	Note        string
	CreatedAt   string
}

func (s *Store) AddCareLog(ctx context.Context, q Querier, c CareLog, now time.Time) (int64, error) {
	var qty, wt, shed any
	if c.Quantity > 0 {
		qty = c.Quantity
	}
	if c.WeightG > 0 {
		wt = c.WeightG
	}
	if c.ShedQuality != "" {
		shed = c.ShedQuality
	}
	res, err := q.ExecContext(ctx, `INSERT INTO care_logs (animal_id, kind, occurred_at, user_id, food_item, quantity,
		weight_g, shed_quality, note, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		c.AnimalID, c.Kind, FormatTime(c.OccurredAt), nullInt64(c.UserID), strings.TrimSpace(c.FoodItem), qty, wt, shed,
		strings.TrimSpace(c.Note), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("adding care log: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) CareLogByID(ctx context.Context, id int64) (CareLog, error) {
	var c CareLog
	var at string
	var qty, wt sql.NullInt64
	var shed sql.NullString
	var uid sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT id, animal_id, kind, occurred_at, user_id, food_item, quantity, weight_g,
		shed_quality, note, created_at FROM care_logs WHERE id = ?`, id).
		Scan(&c.ID, &c.AnimalID, &c.Kind, &at, &uid, &c.FoodItem, &qty, &wt, &shed, &c.Note, &c.CreatedAt)
	if err != nil {
		return CareLog{}, fmt.Errorf("care log %d: %w", id, notFound(err))
	}
	c.OccurredAt, _ = ParseTime(at)
	c.UserID, c.Quantity, c.WeightG, c.ShedQuality = uid.Int64, int(qty.Int64), int(wt.Int64), shed.String
	return c, nil
}

func (s *Store) DeleteCareLog(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM care_logs WHERE id = ?`, id)
	return err
}

// TimelineItem is a care log entry or an animal event, for the history list.
type TimelineItem struct {
	Source      string // "log" or "event"
	ID          int64
	Kind        string
	At          string
	UserID      int64
	UserName    string
	FoodItem    string
	Quantity    int
	WeightG     int
	ShedQuality string
	Note        string // care log note, or event summary
	CreatedAt   string
}

// Timeline merges care logs and events, newest first.
func (s *Store) Timeline(ctx context.Context, animalID int64, limit int) ([]TimelineItem, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT 'log', c.id, c.kind, c.occurred_at, COALESCE(c.user_id, 0), COALESCE(u.display_name, ''),
		       c.food_item, COALESCE(c.quantity, 0), COALESCE(c.weight_g, 0), COALESCE(c.shed_quality, ''), c.note, c.created_at
		  FROM care_logs c LEFT JOIN users u ON u.id = c.user_id WHERE c.animal_id = ?
		UNION ALL
		SELECT 'event', e.id, e.kind, e.at, COALESCE(e.user_id, 0), COALESCE(u.display_name, ''),
		       '', 0, 0, '', e.summary, e.at
		  FROM animal_events e LEFT JOIN users u ON u.id = e.user_id WHERE e.animal_id = ?
		ORDER BY 4 DESC, 2 DESC LIMIT ?`, animalID, animalID, limit)
	if err != nil {
		return nil, fmt.Errorf("loading timeline: %w", err)
	}
	defer rows.Close()
	var out []TimelineItem
	for rows.Next() {
		var t TimelineItem
		if err := rows.Scan(&t.Source, &t.ID, &t.Kind, &t.At, &t.UserID, &t.UserName, &t.FoodItem, &t.Quantity,
			&t.WeightG, &t.ShedQuality, &t.Note, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// RecentFoods returns the foods most recently logged for an animal, newest first.
func (s *Store) LastFoodItem(ctx context.Context, animalID int64) (string, error) {
	var f string
	err := s.DB.QueryRowContext(ctx, `SELECT food_item FROM care_logs WHERE animal_id = ? AND kind = 'fed' AND food_item <> ''
		ORDER BY occurred_at DESC LIMIT 1`, animalID).Scan(&f)
	if err == sql.ErrNoRows {
		return "", nil
	}
	return f, err
}

// --- files ---

type File struct {
	ID         int64
	OwnerType  string
	OwnerID    int64
	Kind       string
	Filename   string
	Mime       string
	Bytes      int64
	Path       string
	ThumbPath  string
	Width      int
	Height     int
	UploadedBy int64
	CreatedAt  string
}

func (s *Store) CreateFile(ctx context.Context, q Querier, f File, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO files (owner_type, owner_id, kind, filename, mime, bytes, path, thumb_path,
		width, height, uploaded_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		f.OwnerType, f.OwnerID, f.Kind, f.Filename, f.Mime, f.Bytes, f.Path, f.ThumbPath, f.Width, f.Height,
		nullInt64(f.UploadedBy), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("saving file record: %w", err)
	}
	return res.LastInsertId()
}

const fileCols = `id, owner_type, owner_id, kind, filename, mime, bytes, path, thumb_path, width, height, COALESCE(uploaded_by, 0), created_at`

func scanFile(row interface{ Scan(...any) error }) (File, error) {
	var f File
	err := row.Scan(&f.ID, &f.OwnerType, &f.OwnerID, &f.Kind, &f.Filename, &f.Mime, &f.Bytes, &f.Path, &f.ThumbPath,
		&f.Width, &f.Height, &f.UploadedBy, &f.CreatedAt)
	return f, err
}

func (s *Store) FileByID(ctx context.Context, id int64) (File, error) {
	f, err := scanFile(s.DB.QueryRowContext(ctx, `SELECT `+fileCols+` FROM files WHERE id = ?`, id))
	if err != nil {
		return File{}, fmt.Errorf("file %d: %w", id, notFound(err))
	}
	return f, nil
}

func (s *Store) FilesFor(ctx context.Context, ownerType string, ownerID int64) ([]File, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+fileCols+` FROM files WHERE owner_type = ? AND owner_id = ? ORDER BY created_at DESC`,
		ownerType, ownerID)
	if err != nil {
		return nil, fmt.Errorf("listing files: %w", err)
	}
	defer rows.Close()
	var out []File
	for rows.Next() {
		f, err := scanFile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func (s *Store) DeleteFile(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `DELETE FROM files WHERE id = ?`, id)
	return err
}

// SetAnimalOutcome sets a "left the rescue" status with its date and notes,
// or (for an in-care status) clears them. The full outcome flow with people
// and fees arrives in M6.
func (s *Store) SetAnimalOutcome(ctx context.Context, q Querier, id int64, status, date, notes string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE animals SET status = ?, outcome_date = ?, outcome_notes = ?, updated_at = ? WHERE id = ?`,
		status, nullString(date), strings.TrimSpace(notes), FormatTime(now), id)
	return err
}

// TraitFees returns fee add-ons by trait ID for one species.
func (s *Store) TraitFees(ctx context.Context, speciesID int64) (map[int64]int64, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, fee_addon_cents FROM traits WHERE species_id = ? AND fee_addon_cents IS NOT NULL`, speciesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int64{}
	for rows.Next() {
		var id, fee int64
		if err := rows.Scan(&id, &fee); err != nil {
			return nil, err
		}
		out[id] = fee
	}
	return out, rows.Err()
}
