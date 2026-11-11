package store

import (
	"context"
	"fmt"
	"time"

	"github.com/leethobbit/open-rescue/internal/care"
)

// Batch queries for the Today page: one query each, never one per animal.

// RefusalStreaks counts "refused" entries since each animal's last feeding.
func (s *Store) RefusalStreaks(ctx context.Context) (map[int64]int, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.animal_id, count(*)
		  FROM care_logs c
		 WHERE c.kind = 'refused'
		   AND c.occurred_at > COALESCE((SELECT max(f.occurred_at) FROM care_logs f
		                                 WHERE f.animal_id = c.animal_id AND f.kind = 'fed'), '')
		 GROUP BY c.animal_id`)
	if err != nil {
		return nil, fmt.Errorf("refusal streaks: %w", err)
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// WeightsSince returns each animal's weighings since the given time.
func (s *Store) WeightsSince(ctx context.Context, since time.Time) (map[int64][]care.WeightPoint, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT animal_id, occurred_at, weight_g FROM care_logs
		WHERE kind = 'weight' AND occurred_at >= ? ORDER BY animal_id, occurred_at`, FormatTime(since))
	if err != nil {
		return nil, fmt.Errorf("recent weights: %w", err)
	}
	defer rows.Close()
	out := map[int64][]care.WeightPoint{}
	for rows.Next() {
		var id int64
		var at string
		var g int
		if err := rows.Scan(&id, &at, &g); err != nil {
			return nil, err
		}
		t, err := ParseTime(at)
		if err != nil {
			return nil, err
		}
		out[id] = append(out[id], care.WeightPoint{At: t, Grams: g})
	}
	return out, rows.Err()
}

// Issue is a recent care-log entry worth a second look.
type Issue struct {
	AnimalID int64
	Kind     string // regurgitated, shed
	At       string
}

// RecentIssues lists regurgitations and stuck or partial sheds since the given time.
func (s *Store) RecentIssues(ctx context.Context, since time.Time) ([]Issue, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT animal_id, kind, occurred_at FROM care_logs
		WHERE occurred_at >= ? AND (kind = 'regurgitated' OR (kind = 'shed' AND shed_quality IN ('stuck', 'partial')))
		ORDER BY occurred_at DESC`, FormatTime(since))
	if err != nil {
		return nil, fmt.Errorf("recent issues: %w", err)
	}
	defer rows.Close()
	var out []Issue
	for rows.Next() {
		var i Issue
		if err := rows.Scan(&i.AnimalID, &i.Kind, &i.At); err != nil {
			return nil, err
		}
		out = append(out, i)
	}
	return out, rows.Err()
}

// LastFoods returns each animal's most recent food item, for one-tap "Fed" on Today.
func (s *Store) LastFoods(ctx context.Context) (map[int64]string, error) {
	rows, err := s.DB.QueryContext(ctx, `
		SELECT c.animal_id, c.food_item FROM care_logs c
		 WHERE c.kind = 'fed' AND c.food_item <> ''
		   AND c.occurred_at = (SELECT max(f.occurred_at) FROM care_logs f
		                         WHERE f.animal_id = c.animal_id AND f.kind = 'fed' AND f.food_item <> '')`)
	if err != nil {
		return nil, fmt.Errorf("last foods: %w", err)
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var id int64
		var f string
		if err := rows.Scan(&id, &f); err != nil {
			return nil, err
		}
		out[id] = f
	}
	return out, rows.Err()
}
