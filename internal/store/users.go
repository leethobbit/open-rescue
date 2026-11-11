package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"
)

type Role string

const (
	RoleVolunteer Role = "volunteer"
	RoleStaff     Role = "staff"
	RoleAdmin     Role = "admin"
)

var roleRank = map[Role]int{RoleVolunteer: 1, RoleStaff: 2, RoleAdmin: 3}

// Valid reports whether r is a known role.
func (r Role) Valid() bool { return roleRank[r] > 0 }

// AtLeast reports whether r grants everything min grants.
func (r Role) AtLeast(min Role) bool { return roleRank[r] >= roleRank[min] && roleRank[min] > 0 }

// Label is the human-facing role name.
func (r Role) Label() string {
	switch r {
	case RoleAdmin:
		return "Admin"
	case RoleStaff:
		return "Staff"
	case RoleVolunteer:
		return "Volunteer"
	}
	return string(r)
}

type User struct {
	ID           int64
	Email        string
	DisplayName  string
	Role         Role
	PasswordHash string
	Active       bool
	LastLoginAt  string
	CreatedAt    string
}

// FirstName returns the first word of the display name, for greetings.
func (u User) FirstName() string {
	if f := strings.Fields(u.DisplayName); len(f) > 0 {
		return f[0]
	}
	return u.DisplayName
}

const userCols = `id, email, display_name, role, password_hash, active, COALESCE(last_login_at, ''), created_at`

func scanUser(row interface{ Scan(...any) error }) (User, error) {
	var u User
	var active int
	err := row.Scan(&u.ID, &u.Email, &u.DisplayName, &u.Role, &u.PasswordHash, &active, &u.LastLoginAt, &u.CreatedAt)
	u.Active = active == 1
	return u, err
}

// NormalizeEmail lower-cases and trims an email for storage and lookup.
func NormalizeEmail(e string) string { return strings.ToLower(strings.TrimSpace(e)) }

func (s *Store) CountUsers(ctx context.Context) (int, error) {
	var n int
	if err := s.DB.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&n); err != nil {
		return 0, fmt.Errorf("counting users: %w", err)
	}
	return n, nil
}

func (s *Store) CountActiveAdmins(ctx context.Context, q Querier) (int, error) {
	var n int
	err := q.QueryRowContext(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND active = 1`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("counting admins: %w", err)
	}
	return n, nil
}

func (s *Store) CreateUser(ctx context.Context, q Querier, u User, now time.Time) (int64, error) {
	ts := FormatTime(now)
	res, err := q.ExecContext(ctx,
		`INSERT INTO users (email, display_name, role, password_hash, active, created_at, updated_at)
		 VALUES (?, ?, ?, ?, 1, ?, ?)`,
		NormalizeEmail(u.Email), strings.TrimSpace(u.DisplayName), u.Role, u.PasswordHash, ts, ts)
	if err != nil {
		return 0, fmt.Errorf("creating user: %w", err)
	}
	return res.LastInsertId()
}

func (s *Store) UserByID(ctx context.Context, id int64) (User, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if err != nil {
		return User{}, fmt.Errorf("user %d: %w", id, notFound(err))
	}
	return u, nil
}

func (s *Store) UserByEmail(ctx context.Context, email string) (User, error) {
	u, err := scanUser(s.DB.QueryRowContext(ctx, `SELECT `+userCols+` FROM users WHERE email = ?`, NormalizeEmail(email)))
	if err != nil {
		return User{}, fmt.Errorf("user by email: %w", notFound(err))
	}
	return u, nil
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT `+userCols+` FROM users ORDER BY active DESC, display_name COLLATE NOCASE`)
	if err != nil {
		return nil, fmt.Errorf("listing users: %w", err)
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, fmt.Errorf("scanning user: %w", err)
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

func (s *Store) TouchLogin(ctx context.Context, id int64, now time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE users SET last_login_at = ? WHERE id = ?`, FormatTime(now), id)
	return err
}

func (s *Store) SetPassword(ctx context.Context, q Querier, id int64, hash string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET password_hash = ?, updated_at = ? WHERE id = ?`, hash, FormatTime(now), id)
	if err != nil {
		return fmt.Errorf("setting password: %w", err)
	}
	return nil
}

func (s *Store) SetDisplayName(ctx context.Context, q Querier, id int64, name string, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET display_name = ?, updated_at = ? WHERE id = ?`, strings.TrimSpace(name), FormatTime(now), id)
	if err != nil {
		return fmt.Errorf("setting display name: %w", err)
	}
	return nil
}

func (s *Store) SetRoleActive(ctx context.Context, q Querier, id int64, role Role, active bool, now time.Time) error {
	_, err := q.ExecContext(ctx, `UPDATE users SET role = ?, active = ?, updated_at = ? WHERE id = ?`,
		role, boolInt(active), FormatTime(now), id)
	if err != nil {
		return fmt.Errorf("updating user %d: %w", id, err)
	}
	return nil
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// nullInt64 maps 0 to NULL for optional foreign keys.
func nullInt64(v int64) sql.NullInt64 { return sql.NullInt64{Int64: v, Valid: v != 0} }
