package demo

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/store"
)

// Login is one of the demo's sign-ins. Demo passwords are random and never
// shown: the sign-in page has a button per role instead, so one visitor can't
// lock the others out by changing a password.
type Login struct {
	Role  store.Role
	Email string
	Name  string
	Blurb string // what this role is for, on the sign-in button
}

// Logins are the demo's users, one per role.
var Logins = []Login{
	{store.RoleAdmin, "robin@example.org", "Robin Ellis", "Runs the rescue: everything, including reports and settings."},
	{store.RoleStaff, "sam@example.org", "Sam Okafor", "Intake, medical, people, the calendar and money."},
	{store.RoleVolunteer, "vic@example.org", "Vic Moreno", "Feeds, logs care, and works shifts."},
}

// ErrNotFresh means demo mode was pointed at a database that already has users.
var ErrNotFresh = errors.New("demo mode needs a brand-new, empty database")

// Start turns a brand-new database into a ready demo rescue: setup finished,
// one login per role, two years of history, and species photos written under
// filesDir (the data folder's files/). It returns the user ID for each role.
// passwordHash is set on every demo user and should hash a random secret
// nobody knows.
func Start(ctx context.Context, st *store.Store, filesDir string, now time.Time, seed uint64, passwordHash string) (map[store.Role]int64, error) {
	n, err := st.CountUsers(ctx)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, ErrNotFresh
	}
	ids := map[store.Role]int64{}
	today := now.Format("2006-01-02")
	err = st.InTx(ctx, func(tx *sql.Tx) error {
		if err := st.SaveOrgDetails(ctx, tx, store.Org{Name: "Demo Reptile Rescue", TimeZone: "America/New_York",
			Units: "us", Currency: "USD", WeightUnits: "metric"}); err != nil {
			return err
		}
		for k, v := range map[string]string{
			store.KeySetupStep:    "done",
			store.KeyOrgAddress:   "100 Example Road\nSpringfield, OH 44000",
			store.KeyLetterSigner: "Robin Ellis, Director",
			store.KeyTaxID:        "00-0000000",
		} {
			if err := st.SetSetting(ctx, tx, k, v); err != nil {
				return err
			}
		}
		for _, l := range Logins {
			uid, err := st.CreateUser(ctx, tx, store.User{Email: l.Email, DisplayName: l.Name, Role: l.Role,
				PasswordHash: passwordHash}, now)
			if err != nil {
				return err
			}
			first, last, _ := strings.Cut(l.Name, " ")
			pid, err := st.CreatePerson(ctx, tx, store.Person{FirstName: first, LastName: last, Email: l.Email}, now)
			if err != nil {
				return err
			}
			tag := "staff"
			if l.Role == store.RoleVolunteer {
				tag = "volunteer"
			}
			if err := st.SetTag(ctx, tx, pid, tag, "active", today); err != nil {
				return err
			}
			if err := st.LinkUserPerson(ctx, tx, uid, pid); err != nil {
				return err
			}
			ids[l.Role] = uid
		}
		return st.Audit(ctx, tx, now, 0, store.ActionCreate, "settings", 0, "Demo rescue created")
	})
	if err != nil {
		return nil, err
	}
	if err := Seed(ctx, st, now, seed); err != nil {
		return nil, err
	}
	if err := attachPhotos(ctx, st, filesDir, now); err != nil {
		return nil, fmt.Errorf("demo photos: %w", err)
	}
	return ids, nil
}
