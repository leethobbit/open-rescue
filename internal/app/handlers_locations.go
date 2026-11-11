package app

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/leethobbit/open-rescue/internal/store"
)

type locationNode struct {
	store.Location
	Children []store.Location
}

type locationsData struct {
	Tree     []locationNode
	Archived []store.Location
	Parents  []store.Location // top-level rooms/offsite, for the "inside" select
	Kinds    []Option
}

func buildLocationTree(all []store.Location) ([]locationNode, []store.Location, []store.Location) {
	var tree []locationNode
	var archived, parents []store.Location
	idx := map[int64]int{}
	for _, l := range all {
		if !l.Active {
			archived = append(archived, l)
			continue
		}
		if l.ParentID == 0 {
			idx[l.ID] = len(tree)
			tree = append(tree, locationNode{Location: l})
			if l.Kind != "enclosure" {
				parents = append(parents, l)
			}
		}
	}
	for _, l := range all {
		if !l.Active || l.ParentID == 0 {
			continue
		}
		if i, ok := idx[l.ParentID]; ok {
			tree[i].Children = append(tree[i].Children, l)
		} else { // parent archived: show at top level so it isn't lost
			tree = append(tree, locationNode{Location: l})
		}
	}
	return tree, archived, parents
}

func (a *App) locationsPageWith(w http.ResponseWriter, r *http.Request, status int, form, errs map[string]string) {
	all, err := a.store.ListLocations(r.Context(), true)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	tree, archived, parents := buildLocationTree(all)
	a.render(w, r, status, "locations", Page{Title: "Locations", Active: "settings", Sub: "locations",
		Form: form, Errors: errs,
		Data: locationsData{Tree: tree, Archived: archived, Parents: parents, Kinds: locationKinds}})
}

func (a *App) locationsPage(w http.ResponseWriter, r *http.Request) {
	a.locationsPageWith(w, r, http.StatusOK, nil, nil)
}

// parseLocationForm validates the add/edit form. self is 0 when creating.
func (a *App) parseLocationForm(r *http.Request, self store.Location) (store.Location, map[string]string, map[string]string) {
	form := map[string]string{
		"name": strings.TrimSpace(r.PostFormValue("name")), "kind": r.PostFormValue("kind"),
		"parent_id": r.PostFormValue("parent_id"), "capacity": strings.TrimSpace(r.PostFormValue("capacity")),
		"notes": strings.TrimSpace(r.PostFormValue("notes")),
	}
	errs := map[string]string{}
	l := self
	l.Name, l.Kind, l.Notes = form["name"], form["kind"], form["notes"]
	if l.Name == "" {
		errs["name"] = "Please enter a name."
	} else if len([]rune(l.Name)) > 80 {
		errs["name"] = "Keep the name under 80 characters."
	}
	if !validOption(locationKinds, l.Kind) {
		errs["kind"] = "Pick what kind of place this is."
	}
	if len([]rune(l.Notes)) > 1000 {
		errs["notes"] = "Keep notes under 1000 characters."
	}
	l.ParentID = 0
	if pid, err := strconv.ParseInt(form["parent_id"], 10, 64); err == nil && pid > 0 {
		parent, err := a.store.LocationByID(r.Context(), pid)
		switch {
		case err != nil || !parent.Active:
			errs["parent_id"] = "That place no longer exists."
		case pid == self.ID:
			errs["parent_id"] = "A place can't be inside itself."
		case parent.ParentID != 0 || parent.Kind == "enclosure":
			errs["parent_id"] = "Pick a room or offsite place."
		case self.ChildCount > 0:
			errs["parent_id"] = "This place has enclosures inside it, so it can't go inside another place."
		default:
			l.ParentID = pid
		}
	}
	l.Capacity = nil
	if form["capacity"] != "" {
		n, err := strconv.Atoi(form["capacity"])
		if err != nil || n < 0 || n > 10000 {
			errs["capacity"] = "Capacity is a number of animals, or leave it empty."
		} else {
			l.Capacity = &n
		}
	}
	return l, form, errs
}

func (a *App) locationCreate(w http.ResponseWriter, r *http.Request) {
	l, form, errs := a.parseLocationForm(r, store.Location{})
	if len(errs) > 0 {
		a.locationsPageWith(w, r, http.StatusUnprocessableEntity, form, errs)
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		id, err := a.store.CreateLocation(r.Context(), tx, l, now)
		if err != nil {
			return err
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionCreate, "location", id, "Added location "+l.Name)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Added "+l.Name+".")
	http.Redirect(w, r, "/settings/locations", http.StatusSeeOther)
}

func (a *App) locationUpdate(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	orig, err := a.store.LocationByID(r.Context(), id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	l, _, errs := a.parseLocationForm(r, orig)
	l.Active = r.PostFormValue("active") == "1"
	if len(errs) > 0 {
		for _, msg := range errs { // inline row forms: report the first problem as a flash
			a.flash(w, r, orig.Name+": "+msg)
			break
		}
		http.Redirect(w, r, "/settings/locations", http.StatusSeeOther)
		return
	}
	u := currentUser(r)
	now := a.now()
	err = a.store.InTx(r.Context(), func(tx *sql.Tx) error {
		if err := a.store.UpdateLocation(r.Context(), tx, l, now); err != nil {
			return err
		}
		summary := "Edited location " + l.Name
		if orig.Active && !l.Active {
			summary = "Archived location " + l.Name
		}
		return a.store.Audit(r.Context(), tx, now, u.ID, store.ActionUpdate, "location", l.ID, summary)
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, fmt.Sprintf("Saved %s.", l.Name))
	http.Redirect(w, r, "/settings/locations", http.StatusSeeOther)
}
