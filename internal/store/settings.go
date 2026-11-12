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
	// Thank-you letter settings (M8).
	KeyTaxID          = "tax_id"
	KeyOrgAddress     = "org_address"
	KeyLetterSigner   = "letter_signer"
	KeyLetterTemplate = "letter_template"
	// Adoption record wording (M10).
	KeyAdoptionTemplate = "adoption_template"
)

// DefaultAdoptionTemplate is the adoption record's agreement until an admin
// edits it. It is a starting point, not legal advice.
const DefaultAdoptionTemplate = `{adopter} is adopting {animal} ({tag}), a {species}, from {rescue} on {date}, for an adoption fee of {fee}.

The adopter agrees to:
• give {animal} proper housing, heat, lighting, food, water and veterinary care for the rest of its life, following the care sheet they were given;
• follow every law that applies to keeping this species where they live, including any permits;
• not sell, trade, breed or give away {animal}. If they can no longer keep it, they will contact {rescue} first and return it to us;
• let {rescue} check in on how {animal} is doing.

{rescue} has shared everything it knows about this animal's health and history, but can't promise its future health or temperament. The adoption fee is not refundable.

The adopter has read this agreement and the care sheet, and accepts them.`

// DefaultLetterTemplate is the donation thank-you letter until an admin edits it.
// U.S. donors need a written acknowledgment for gifts of $250 or more, stating
// the amount (or describing non-cash items) and whether anything was given in return.
const DefaultLetterTemplate = `Dear {donor},

Thank you for your generous gift of {gift}, received on {date}. Your support helps {rescue} care for animals in need and find them safe, permanent homes.

No goods or services were provided in exchange for this contribution. Please keep this letter for your tax records. Our tax ID (EIN) is {tax_id}.

With gratitude,

{signer}
{rescue}`

// Org is the typed view of the settings table.
type Org struct {
	Name           string
	TimeZone       string
	Units          string
	Currency       string
	WeightUnits    string
	SetupStep      string
	TaxID          string
	Address        string // mailing address, several lines
	LetterSigner   string // name and title under the letter
	LetterTemplate string
	// AdoptionTemplate is the agreement printed on adoption records.
	AdoptionTemplate string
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
		Name:             m[KeyOrgName],
		TimeZone:         m[KeyTimeZone],
		Units:            m[KeyUnits],
		Currency:         m[KeyCurrency],
		WeightUnits:      m[KeyWeightUnits],
		SetupStep:        m[KeySetupStep],
		TaxID:            m[KeyTaxID],
		Address:          m[KeyOrgAddress],
		LetterSigner:     m[KeyLetterSigner],
		LetterTemplate:   m[KeyLetterTemplate],
		AdoptionTemplate: m[KeyAdoptionTemplate],
	}
	if o.LetterTemplate == "" {
		o.LetterTemplate = DefaultLetterTemplate
	}
	if o.AdoptionTemplate == "" {
		o.AdoptionTemplate = DefaultAdoptionTemplate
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
