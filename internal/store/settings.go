package store

import (
	"context"
	"fmt"
)

// Setting keys.
const (
	KeyOrgName   = "org_name"
	KeyTimeZone  = "timezone"
	KeyUnits     = "units"      // "us" or "metric"
	KeyCurrency  = "currency"   // ISO 4217 code
	KeySetupStep = "setup_step" // "" (no admin yet), "rescue", "done"
	// KeyWeightUnits is separate from Units: reptile keepers weigh in grams
	// even in the US. "metric" (g/kg) or "us" (lb/oz).
	KeyWeightUnits = "weight_units"
)

// Org is the typed view of the settings table.
type Org struct {
	Name        string
	TimeZone    string
	Units       string
	Currency    string
	WeightUnits string
	SetupStep   string
}

func (o Org) SetupDone() bool { return o.SetupStep == "done" }

// Org reads all settings, filling defaults for missing keys.
func (s *Store) Org(ctx context.Context) (Org, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT key, value FROM settings`)
	if err != nil {
		return Org{}, fmt.Errorf("reading settings: %w", err)
	}
	defer rows.Close()
	m := map[string]string{}
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return Org{}, fmt.Errorf("scanning setting: %w", err)
		}
		m[k] = v
	}
	if err := rows.Err(); err != nil {
		return Org{}, fmt.Errorf("reading settings: %w", err)
	}
	o := Org{
		Name:        m[KeyOrgName],
		TimeZone:    m[KeyTimeZone],
		Units:       m[KeyUnits],
		Currency:    m[KeyCurrency],
		WeightUnits: m[KeyWeightUnits],
		SetupStep:   m[KeySetupStep],
	}
	if o.TimeZone == "" {
		o.TimeZone = "UTC"
	}
	if o.Units == "" {
		o.Units = "us"
	}
	if o.WeightUnits == "" {
		o.WeightUnits = "metric"
	}
	if o.Currency == "" {
		o.Currency = "USD"
	}
	return o, nil
}

// SetSetting upserts one setting.
func (s *Store) SetSetting(ctx context.Context, q Querier, key, value string) error {
	_, err := q.ExecContext(ctx,
		`INSERT INTO settings (key, value) VALUES (?, ?)
		 ON CONFLICT (key) DO UPDATE SET value = excluded.value`, key, value)
	if err != nil {
		return fmt.Errorf("setting %s: %w", key, err)
	}
	return nil
}

// SaveOrgDetails writes the user-editable org fields.
func (s *Store) SaveOrgDetails(ctx context.Context, q Querier, o Org) error {
	for k, v := range map[string]string{
		KeyOrgName:     o.Name,
		KeyTimeZone:    o.TimeZone,
		KeyUnits:       o.Units,
		KeyCurrency:    o.Currency,
		KeyWeightUnits: o.WeightUnits,
	} {
		if err := s.SetSetting(ctx, q, k, v); err != nil {
			return err
		}
	}
	return nil
}
