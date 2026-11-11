package store

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// AnimalRef is the little bit of an animal shown next to medical items.
type AnimalRef struct {
	ID             int64
	Name           string
	SpeciesName    string
	LocationName   string
	LocationParent string
	PrimaryPhotoID int64
	Status         string
}

func (a AnimalRef) Tag() string { return fmt.Sprintf("A-%05d", a.ID) }
func (a AnimalRef) DisplayName() string {
	if strings.TrimSpace(a.Name) != "" {
		return a.Name
	}
	return a.Tag()
}
func (a AnimalRef) Place() string {
	if a.LocationParent != "" {
		return a.LocationParent + " › " + a.LocationName
	}
	return a.LocationName
}

const refCols = `a.id, a.name, s.common_name, COALESCE(l.name, ''), COALESCE(lp.name, ''), COALESCE(a.primary_photo_id, 0), a.status`
const refJoin = ` JOIN animals a ON a.id = %s JOIN species s ON s.id = a.species_id
	LEFT JOIN locations l ON l.id = a.location_id LEFT JOIN locations lp ON lp.id = l.parent_id`

func refPtrs(r *AnimalRef) []any {
	return []any{&r.ID, &r.Name, &r.SpeciesName, &r.LocationName, &r.LocationParent, &r.PrimaryPhotoID, &r.Status}
}

const inCareSQL = `a.status IN ('quarantine', 'medical_hold', 'available', 'adoption_pending', 'not_available', 'ambassador')`

// --- exams ---

type Exam struct {
	ID            int64
	AnimalID      int64
	ExamDate      string
	Examiner      string
	WeightG       int
	Findings      string
	Assessment    string
	Plan          string
	VetCleared    bool
	NextCheckDate string
	CreatedBy     string
	CreatedAt     string
}

func (s *Store) CreateExam(ctx context.Context, q Querier, e Exam, userID int64, now time.Time) (int64, error) {
	var wt any
	if e.WeightG > 0 {
		wt = e.WeightG
	}
	res, err := q.ExecContext(ctx, `INSERT INTO exams (animal_id, exam_date, examiner, weight_g, findings, assessment, plan,
		vet_cleared, next_check_date, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		e.AnimalID, e.ExamDate, strings.TrimSpace(e.Examiner), wt, strings.TrimSpace(e.Findings),
		strings.TrimSpace(e.Assessment), strings.TrimSpace(e.Plan), boolInt(e.VetCleared), nullString(e.NextCheckDate),
		nullInt64(userID), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("saving exam: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) ExamsFor(ctx context.Context, animalID int64, limit int) ([]Exam, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT e.id, e.animal_id, e.exam_date, e.examiner, COALESCE(e.weight_g, 0), e.findings,
		e.assessment, e.plan, e.vet_cleared, COALESCE(e.next_check_date, ''), COALESCE(u.display_name, ''), e.created_at
		FROM exams e LEFT JOIN users u ON u.id = e.created_by WHERE e.animal_id = ?
		ORDER BY e.exam_date DESC, e.id DESC LIMIT ?`, animalID, limit)
	if err != nil {
		return nil, fmt.Errorf("listing exams: %w", err)
	}
	defer rows.Close()
	var out []Exam
	for rows.Next() {
		var e Exam
		var cleared int
		if err := rows.Scan(&e.ID, &e.AnimalID, &e.ExamDate, &e.Examiner, &e.WeightG, &e.Findings, &e.Assessment,
			&e.Plan, &cleared, &e.NextCheckDate, &e.CreatedBy, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.VetCleared = cleared == 1
		out = append(out, e)
	}
	return out, rows.Err()
}

// CheckDue is an animal whose most recent exam asked for a follow-up by a date.
type CheckDue struct {
	Animal AnimalRef
	Due    string
}

// ChecksDue lists in-care animals whose latest exam's next check date is on or before `until`.
func (s *Store) ChecksDue(ctx context.Context, until string) ([]CheckDue, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+refCols+`, e.next_check_date FROM exams e`+fmt.Sprintf(refJoin, "e.animal_id")+`
		WHERE e.next_check_date IS NOT NULL AND e.next_check_date <= ? AND `+inCareSQL+`
		  AND e.id = (SELECT x.id FROM exams x WHERE x.animal_id = e.animal_id ORDER BY x.exam_date DESC, x.id DESC LIMIT 1)
		ORDER BY e.next_check_date`, until)
	if err != nil {
		return nil, fmt.Errorf("checks due: %w", err)
	}
	defer rows.Close()
	var out []CheckDue
	for rows.Next() {
		var c CheckDue
		if err := rows.Scan(append(refPtrs(&c.Animal), &c.Due)...); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// --- treatments and doses ---

type Treatment struct {
	ID           int64
	AnimalID     int64
	Drug         string
	Dose         string
	Route        string
	EveryHours   int
	DosesTotal   int
	StartAt      time.Time
	PrescribedBy string
	Notes        string
	StoppedAt    string
	CreatedAt    string
	// Derived.
	Given, Skipped, Pending int
	NextDue                 string
}

// Active reports whether doses are still to come.
func (t Treatment) Active() bool { return t.StoppedAt == "" && t.Pending > 0 }

// CreateTreatment saves a course and generates its doses at the given times.
func (s *Store) CreateTreatment(ctx context.Context, q Querier, t Treatment, doseTimes []time.Time, userID int64, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO treatments (animal_id, drug, dose, route, every_hours, doses_total, start_at,
		prescribed_by, notes, created_by, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		t.AnimalID, strings.TrimSpace(t.Drug), strings.TrimSpace(t.Dose), t.Route, t.EveryHours, len(doseTimes),
		FormatTime(t.StartAt), strings.TrimSpace(t.PrescribedBy), strings.TrimSpace(t.Notes), nullInt64(userID), FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("saving treatment: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	for _, at := range doseTimes {
		if _, err := q.ExecContext(ctx, `INSERT INTO treatment_doses (treatment_id, due_at) VALUES (?, ?)`, id, FormatTime(at)); err != nil {
			return 0, fmt.Errorf("scheduling dose: %w", err)
		}
	}
	return id, nil
}

const treatmentCols = `t.id, t.animal_id, t.drug, t.dose, t.route, t.every_hours, t.doses_total, t.start_at, t.prescribed_by,
	t.notes, COALESCE(t.stopped_at, ''), t.created_at,
	(SELECT count(*) FROM treatment_doses d WHERE d.treatment_id = t.id AND d.given_at IS NOT NULL),
	(SELECT count(*) FROM treatment_doses d WHERE d.treatment_id = t.id AND d.skipped = 1),
	(SELECT count(*) FROM treatment_doses d WHERE d.treatment_id = t.id AND d.given_at IS NULL AND d.skipped = 0),
	COALESCE((SELECT min(d.due_at) FROM treatment_doses d WHERE d.treatment_id = t.id AND d.given_at IS NULL AND d.skipped = 0), '')`

func scanTreatment(row interface{ Scan(...any) error }) (Treatment, error) {
	var t Treatment
	var start string
	err := row.Scan(&t.ID, &t.AnimalID, &t.Drug, &t.Dose, &t.Route, &t.EveryHours, &t.DosesTotal, &start, &t.PrescribedBy,
		&t.Notes, &t.StoppedAt, &t.CreatedAt, &t.Given, &t.Skipped, &t.Pending, &t.NextDue)
	if err == nil {
		t.StartAt, err = ParseTime(start)
	}
	return t, err
}

func (s *Store) TreatmentsFor(ctx context.Context, animalID int64) ([]Treatment, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+treatmentCols+` FROM treatments t WHERE t.animal_id = ? ORDER BY t.start_at DESC`, animalID)
	if err != nil {
		return nil, fmt.Errorf("listing treatments: %w", err)
	}
	defer rows.Close()
	var out []Treatment
	for rows.Next() {
		t, err := scanTreatment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) TreatmentByID(ctx context.Context, id int64) (Treatment, error) {
	t, err := scanTreatment(s.DB.QueryRowContext(ctx, `SELECT `+treatmentCols+` FROM treatments t WHERE t.id = ?`, id))
	if err != nil {
		return Treatment{}, fmt.Errorf("treatment %d: %w", id, notFound(err))
	}
	return t, nil
}

// StopTreatment ends a course early: doses not yet given are removed.
func (s *Store) StopTreatment(ctx context.Context, q Querier, id int64, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE treatments SET stopped_at = ? WHERE id = ? AND stopped_at IS NULL`, FormatTime(now), id); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `DELETE FROM treatment_doses WHERE treatment_id = ? AND given_at IS NULL AND skipped = 0`, id)
	return err
}

// Dose is one scheduled dose.
type Dose struct {
	ID          int64
	TreatmentID int64
	DueAt       string
	GivenAt     string
	GivenBy     string
	Skipped     bool
	Note        string
}

func (d Dose) Pending() bool { return d.GivenAt == "" && !d.Skipped }

func (s *Store) DosesFor(ctx context.Context, treatmentID int64) ([]Dose, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, d.treatment_id, d.due_at, COALESCE(d.given_at, ''), COALESCE(u.display_name, ''),
		d.skipped, d.note FROM treatment_doses d LEFT JOIN users u ON u.id = d.given_by
		WHERE d.treatment_id = ? ORDER BY d.due_at`, treatmentID)
	if err != nil {
		return nil, fmt.Errorf("listing doses: %w", err)
	}
	defer rows.Close()
	var out []Dose
	for rows.Next() {
		var d Dose
		var skipped int
		if err := rows.Scan(&d.ID, &d.TreatmentID, &d.DueAt, &d.GivenAt, &d.GivenBy, &skipped, &d.Note); err != nil {
			return nil, err
		}
		d.Skipped = skipped == 1
		out = append(out, d)
	}
	return out, rows.Err()
}

// DueDose is a pending dose with what's needed to give it.
type DueDose struct {
	Dose
	Animal AnimalRef
	Drug   string
	Amount string
	Route  string
}

// DosesDue lists pending doses due at or before `until`, for animals in care, oldest first.
func (s *Store) DosesDue(ctx context.Context, until time.Time) ([]DueDose, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT d.id, d.treatment_id, d.due_at, t.drug, t.dose, t.route, `+refCols+`
		FROM treatment_doses d JOIN treatments t ON t.id = d.treatment_id`+fmt.Sprintf(refJoin, "t.animal_id")+`
		WHERE d.given_at IS NULL AND d.skipped = 0 AND t.stopped_at IS NULL AND d.due_at <= ? AND `+inCareSQL+`
		ORDER BY d.due_at, a.name`, FormatTime(until))
	if err != nil {
		return nil, fmt.Errorf("doses due: %w", err)
	}
	defer rows.Close()
	var out []DueDose
	for rows.Next() {
		var d DueDose
		if err := rows.Scan(append([]any{&d.ID, &d.TreatmentID, &d.DueAt, &d.Drug, &d.Amount, &d.Route}, refPtrs(&d.Animal)...)...); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// DoseByID returns a dose with its treatment, for permission checks and redirects.
func (s *Store) DoseByID(ctx context.Context, id int64) (Dose, Treatment, error) {
	var d Dose
	var skipped int
	err := s.DB.QueryRowContext(ctx, `SELECT id, treatment_id, due_at, COALESCE(given_at, ''), skipped, note
		FROM treatment_doses WHERE id = ?`, id).Scan(&d.ID, &d.TreatmentID, &d.DueAt, &d.GivenAt, &skipped, &d.Note)
	if err != nil {
		return Dose{}, Treatment{}, fmt.Errorf("dose %d: %w", id, notFound(err))
	}
	d.Skipped = skipped == 1
	t, err := s.TreatmentByID(ctx, d.TreatmentID)
	return d, t, err
}

// RecordDose marks a pending dose given, or skipped. It fails with
// ErrNotFound if the dose was already recorded, so a double tap counts once.
// Skipped doses keep given_at NULL; given_by and the note say who and why.
func (s *Store) RecordDose(ctx context.Context, q Querier, id int64, skipped bool, note string, userID int64, now time.Time) error {
	var givenAt any
	if !skipped {
		givenAt = FormatTime(now)
	}
	res, err := q.ExecContext(ctx, `UPDATE treatment_doses SET given_at = ?, given_by = ?, skipped = ?, note = ?
		WHERE id = ? AND given_at IS NULL AND skipped = 0`,
		givenAt, nullInt64(userID), boolInt(skipped), strings.TrimSpace(note), id)
	if err != nil {
		return fmt.Errorf("recording dose: %w", err)
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return fmt.Errorf("dose %d already recorded: %w", id, ErrNotFound)
	}
	return nil
}

// UndoDose puts a recorded dose back to pending.
func (s *Store) UndoDose(ctx context.Context, q Querier, id int64) error {
	_, err := q.ExecContext(ctx, `UPDATE treatment_doses SET given_at = NULL, given_by = NULL, skipped = 0, note = '' WHERE id = ?`, id)
	return err
}

// --- recurring care ---

type Recurring struct {
	ID           int64
	AnimalID     int64
	Name         string
	IntervalDays int
	NextDue      string
	LastDone     string
	Active       bool
}

func (s *Store) RecurringFor(ctx context.Context, animalID int64) ([]Recurring, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, animal_id, name, interval_days, next_due, COALESCE(last_done, ''), active
		FROM recurring_care WHERE animal_id = ? ORDER BY active DESC, next_due`, animalID)
	if err != nil {
		return nil, fmt.Errorf("listing recurring care: %w", err)
	}
	defer rows.Close()
	var out []Recurring
	for rows.Next() {
		var r Recurring
		var active int
		if err := rows.Scan(&r.ID, &r.AnimalID, &r.Name, &r.IntervalDays, &r.NextDue, &r.LastDone, &active); err != nil {
			return nil, err
		}
		r.Active = active == 1
		out = append(out, r)
	}
	return out, rows.Err()
}

func (s *Store) RecurringByID(ctx context.Context, id int64) (Recurring, error) {
	var r Recurring
	var active int
	err := s.DB.QueryRowContext(ctx, `SELECT id, animal_id, name, interval_days, next_due, COALESCE(last_done, ''), active
		FROM recurring_care WHERE id = ?`, id).Scan(&r.ID, &r.AnimalID, &r.Name, &r.IntervalDays, &r.NextDue, &r.LastDone, &active)
	if err != nil {
		return Recurring{}, fmt.Errorf("recurring care %d: %w", id, notFound(err))
	}
	r.Active = active == 1
	return r, nil
}

func (s *Store) CreateRecurring(ctx context.Context, q Querier, r Recurring, now time.Time) (int64, error) {
	res, err := q.ExecContext(ctx, `INSERT INTO recurring_care (animal_id, name, interval_days, next_due, created_at)
		VALUES (?, ?, ?, ?, ?)`, r.AnimalID, strings.TrimSpace(r.Name), r.IntervalDays, r.NextDue, FormatTime(now))
	if err != nil {
		return 0, fmt.Errorf("adding recurring care: %w", err)
	}
	return res.LastInsertId()
}

// CopySpeciesRecurring gives a new animal its species' default recurring care, due on startDate.
func (s *Store) CopySpeciesRecurring(ctx context.Context, q Querier, animalID, speciesID int64, startDate string, now time.Time) error {
	_, err := q.ExecContext(ctx, `INSERT INTO recurring_care (animal_id, name, interval_days, next_due, created_at)
		SELECT ?, name, interval_days, ?, ? FROM species_recurring WHERE species_id = ? ORDER BY position`,
		animalID, startDate, FormatTime(now), speciesID)
	if err != nil {
		return fmt.Errorf("copying species recurring care: %w", err)
	}
	return nil
}

// MarkRecurringDone records it done on doneOn and schedules the next one.
func (s *Store) MarkRecurringDone(ctx context.Context, q Querier, r Recurring, doneOn, nextDue, note string, userID int64, now time.Time) error {
	if _, err := q.ExecContext(ctx, `UPDATE recurring_care SET last_done = ?, next_due = ? WHERE id = ?`, doneOn, nextDue, r.ID); err != nil {
		return err
	}
	_, err := q.ExecContext(ctx, `INSERT INTO recurring_care_log (recurring_care_id, done_on, by_user, note, created_at)
		VALUES (?, ?, ?, ?, ?)`, r.ID, doneOn, nullInt64(userID), strings.TrimSpace(note), FormatTime(now))
	return err
}

func (s *Store) UpdateRecurring(ctx context.Context, q Querier, r Recurring) error {
	_, err := q.ExecContext(ctx, `UPDATE recurring_care SET name = ?, interval_days = ?, next_due = ?, active = ? WHERE id = ?`,
		strings.TrimSpace(r.Name), r.IntervalDays, r.NextDue, boolInt(r.Active), r.ID)
	return err
}

// DueRecurring is a recurring care item that is due, with its animal.
type DueRecurring struct {
	Recurring
	Animal AnimalRef
}

// RecurringDue lists active items due on or before `until` (YYYY-MM-DD) for animals in care.
func (s *Store) RecurringDue(ctx context.Context, until string) ([]DueRecurring, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT r.id, r.animal_id, r.name, r.interval_days, r.next_due, COALESCE(r.last_done, ''), `+refCols+`
		FROM recurring_care r`+fmt.Sprintf(refJoin, "r.animal_id")+`
		WHERE r.active = 1 AND r.next_due <= ? AND `+inCareSQL+` ORDER BY r.next_due, a.name`, until)
	if err != nil {
		return nil, fmt.Errorf("recurring due: %w", err)
	}
	defer rows.Close()
	var out []DueRecurring
	for rows.Next() {
		var d DueRecurring
		if err := rows.Scan(append([]any{&d.ID, &d.AnimalID, &d.Name, &d.IntervalDays, &d.NextDue, &d.LastDone}, refPtrs(&d.Animal)...)...); err != nil {
			return nil, err
		}
		d.Active = true
		out = append(out, d)
	}
	return out, rows.Err()
}

// HoldAnimals lists animals in quarantine or on medical hold, longest-held first.
func (s *Store) HoldAnimals(ctx context.Context) ([]AnimalRef, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+refCols+` FROM animals a JOIN species s ON s.id = a.species_id
		LEFT JOIN locations l ON l.id = a.location_id LEFT JOIN locations lp ON lp.id = l.parent_id
		WHERE a.status IN ('quarantine', 'medical_hold') ORDER BY a.intake_date`)
	if err != nil {
		return nil, fmt.Errorf("animals on hold: %w", err)
	}
	defer rows.Close()
	var out []AnimalRef
	for rows.Next() {
		var r AnimalRef
		if err := rows.Scan(refPtrs(&r)...); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
