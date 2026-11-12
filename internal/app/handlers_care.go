package app

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/leethobbit/open-rescue/internal/auth"
	"github.com/leethobbit/open-rescue/internal/photo"
	"github.com/leethobbit/open-rescue/internal/store"
	"github.com/leethobbit/open-rescue/internal/units"
)

// --- care log ---

var careKinds = []string{"fed", "refused", "regurgitated", "shed", "weight", "cleaned", "note"}

func (a *App) careLogSubmit(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/animals/%d#care", an.ID)
	if r.PostFormValue("return") == "today" { // one-tap logging from the Today page
		back = "/#feeding"
	}
	fail := func(msg string) {
		a.flash(w, r, msg)
		http.Redirect(w, r, back, http.StatusSeeOther)
	}
	org, err := a.store.Org(ctx)
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	now := a.now()
	c := store.CareLog{AnimalID: an.ID, Kind: r.PostFormValue("kind"), OccurredAt: now, UserID: currentUser(r).ID,
		FoodItem: strings.TrimSpace(r.PostFormValue("food_item")), Note: strings.TrimSpace(r.PostFormValue("note"))}
	if !validOption(optionsFrom(careKinds, nil), c.Kind) {
		fail("Pick what you're logging.")
		return
	}
	if len([]rune(c.FoodItem)) > 80 || len([]rune(c.Note)) > 2000 {
		fail("That entry is too long.")
		return
	}
	// Backdating: "when" is a local datetime in the rescue's time zone.
	if v := strings.TrimSpace(r.PostFormValue("when")); v != "" {
		t, err := time.ParseInLocation("2006-01-02T15:04", v, orgLocation(org))
		if err != nil {
			fail("That date and time didn't look right.")
			return
		}
		if t.After(now.Add(5 * time.Minute)) {
			fail("Care can't be logged in the future.")
			return
		}
		if now.Sub(t) > 5*365*24*time.Hour {
			fail("That date is more than five years ago.")
			return
		}
		c.OccurredAt = t
	}
	switch c.Kind {
	case "fed":
		if q := strings.TrimSpace(r.PostFormValue("quantity")); q != "" {
			n, err := strconv.Atoi(q)
			if err != nil || n < 1 || n > 1000 {
				fail("Quantity should be a number like 1 or 3.")
				return
			}
			c.Quantity = n
		}
	case "shed":
		c.ShedQuality = r.PostFormValue("shed_quality")
		if shedLabels[c.ShedQuality] == "" {
			c.ShedQuality = "complete"
		}
	case "weight":
		g, err := units.ParseWeight(r.PostFormValue("weight"), r.PostFormValue("weight_unit"))
		if err != nil {
			fail("Weight: " + err.Error() + ".")
			return
		}
		c.WeightG = g
	case "note":
		if c.Note == "" {
			fail("Write the note first.")
			return
		}
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		id, err := a.store.AddCareLog(ctx, tx, c, now)
		if err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, c.UserID, store.ActionCreate, "care_log", id,
			fmt.Sprintf("%s: %s", an.DisplayName(), labelOr(logLabels, c.Kind)))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	msg := "Logged: " + labelOr(logLabels, c.Kind)
	switch {
	case c.Kind == "fed" && c.FoodItem != "":
		msg += " " + c.FoodItem
	case c.Kind == "weight":
		msg += " " + units.FormatWeight(c.WeightG, org.WeightUnits)
	case c.Kind == "shed":
		msg = "Logged: " + labelOr(shedLabels, c.ShedQuality)
	}
	a.flash(w, r, msg+".")
	http.Redirect(w, r, back, http.StatusSeeOther)
}

func (a *App) careLogDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	c, err := a.store.CareLogByID(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		a.notFound(w, r)
		return
	}
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	created, _ := store.ParseTime(c.CreatedAt)
	if !u.Role.AtLeast(store.RoleAdmin) && (c.UserID != u.ID || now.Sub(created) >= 24*time.Hour) {
		a.renderError(w, r, http.StatusForbidden, "You can't remove this entry",
			"You can remove your own entries for 24 hours. After that, ask an admin.")
		return
	}
	err = a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.DeleteCareLog(ctx, tx, id); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "care_log", id,
			fmt.Sprintf("Removed a %q entry from animal A-%05d", labelOr(logLabels, c.Kind), c.AnimalID))
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Entry removed.")
	http.Redirect(w, r, fmt.Sprintf("/animals/%d#care", c.AnimalID), http.StatusSeeOther)
}

// --- photos ---

const maxUploadBytes = 40 << 20 // a few phone photos at once

func (a *App) photoUpload(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return
	}
	back := fmt.Sprintf("/animals/%d#photos", an.ID)
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)
	if err := r.ParseMultipartForm(8 << 20); err != nil {
		a.flash(w, r, "Those photos are too large together. Try fewer at a time.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	defer r.MultipartForm.RemoveAll()
	headers := r.MultipartForm.File["photos"]
	if len(headers) == 0 {
		a.flash(w, r, "Choose a photo first.")
		http.Redirect(w, r, back, http.StatusSeeOther)
		return
	}
	if len(headers) > 10 {
		headers = headers[:10]
	}

	dirRel := filepath.ToSlash(filepath.Join("animals", strconv.FormatInt(an.ID, 10)))
	dirAbs := filepath.Join(a.cfg.DataDir, "files", filepath.FromSlash(dirRel))
	if err := os.MkdirAll(dirAbs, 0o750); err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	now := a.now()
	var saved []store.File
	var rejected []string
	for _, fh := range headers {
		f, err := fh.Open()
		if err != nil {
			rejected = append(rejected, fh.Filename)
			continue
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			rejected = append(rejected, fh.Filename)
			continue
		}
		res, err := photo.Process(data)
		if err != nil {
			a.log.Info("photo rejected", "file", fh.Filename, "err", err)
			rejected = append(rejected, fh.Filename)
			continue
		}
		token, _, err := auth.NewToken()
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		name := token[:20]
		rec := store.File{OwnerType: "animal", OwnerID: an.ID, Kind: "photo", Filename: filepath.Base(fh.Filename),
			Mime: "image/jpeg", Bytes: int64(len(res.Display)), Path: dirRel + "/" + name + ".jpg",
			ThumbPath: dirRel + "/" + name + "_t.jpg", Width: res.Width, Height: res.Height, UploadedBy: u.ID}
		if err := os.WriteFile(filepath.Join(dirAbs, name+".jpg"), res.Display, 0o640); err != nil {
			a.serverError(w, r, err)
			return
		}
		if err := os.WriteFile(filepath.Join(dirAbs, name+"_t.jpg"), res.Thumb, 0o640); err != nil {
			a.serverError(w, r, err)
			return
		}
		saved = append(saved, rec)
	}
	if len(saved) > 0 {
		err := a.store.InTx(ctx, func(tx *sql.Tx) error {
			var firstID int64
			for _, rec := range saved {
				id, err := a.store.CreateFile(ctx, tx, rec, now)
				if err != nil {
					return err
				}
				if firstID == 0 {
					firstID = id
				}
			}
			if an.PrimaryPhotoID == 0 {
				if err := a.store.SetPrimaryPhoto(ctx, tx, an.ID, firstID, now); err != nil {
					return err
				}
			}
			summary := fmt.Sprintf("Added %d photo%s", len(saved), plural(len(saved)))
			if err := a.store.AddAnimalEvent(ctx, tx, an.ID, "photo", summary, u.ID, now); err != nil {
				return err
			}
			return a.store.Audit(ctx, tx, now, u.ID, store.ActionCreate, "file", firstID, an.DisplayName()+": "+summary)
		})
		if err != nil {
			a.serverError(w, r, err)
			return
		}
	}
	switch {
	case len(rejected) > 0 && len(saved) == 0:
		a.flash(w, r, "That file couldn't be used. Photos must be JPEG, PNG, GIF or WebP. On iPhone, set Camera → Formats → Most Compatible.")
	case len(rejected) > 0:
		a.flash(w, r, fmt.Sprintf("Added %d photo%s; %d couldn't be used.", len(saved), plural(len(saved)), len(rejected)))
	default:
		a.flash(w, r, fmt.Sprintf("Added %d photo%s.", len(saved), plural(len(saved))))
	}
	http.Redirect(w, r, back, http.StatusSeeOther)
}

// loadAnimalPhoto checks the {fid} file belongs to the {id} animal.
func (a *App) loadAnimalPhoto(w http.ResponseWriter, r *http.Request) (store.Animal, store.File, bool) {
	an, ok := a.loadAnimal(w, r)
	if !ok {
		return an, store.File{}, false
	}
	f, err := a.store.FileByID(r.Context(), atoi64(r.PathValue("fid")))
	if err != nil || f.OwnerType != "animal" || f.OwnerID != an.ID {
		a.notFound(w, r)
		return an, store.File{}, false
	}
	return an, f, true
}

func (a *App) photoPrimary(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, f, ok := a.loadAnimalPhoto(w, r)
	if !ok {
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.SetPrimaryPhoto(ctx, tx, an.ID, f.ID, now); err != nil {
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionUpdate, "animal", an.ID, an.DisplayName()+": new main photo")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.flash(w, r, "Main photo updated.")
	http.Redirect(w, r, fmt.Sprintf("/animals/%d#photos", an.ID), http.StatusSeeOther)
}

func (a *App) photoDelete(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	an, f, ok := a.loadAnimalPhoto(w, r)
	if !ok {
		return
	}
	u := currentUser(r)
	now := a.now()
	err := a.store.InTx(ctx, func(tx *sql.Tx) error {
		if err := a.store.DeleteFile(ctx, tx, f.ID); err != nil { // primary_photo_id is SET NULL by the FK
			return err
		}
		return a.store.Audit(ctx, tx, now, u.ID, store.ActionDelete, "file", f.ID, an.DisplayName()+": removed a photo")
	})
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	a.removeStoredFile(f)
	a.flash(w, r, "Photo removed.")
	http.Redirect(w, r, fmt.Sprintf("/animals/%d#photos", an.ID), http.StatusSeeOther)
}

// serveFile streams a stored file to logged-in users, with an ETag so
// browsers revalidate instead of trusting a cached copy by URL.
func (a *App) serveFile(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok {
		a.notFound(w, r)
		return
	}
	f, err := a.store.FileByID(r.Context(), id)
	if err != nil {
		a.notFound(w, r)
		return
	}
	if f.OwnerType == "person" && !currentUser(r).Role.AtLeast(store.RoleStaff) {
		a.notFound(w, r) // don't reveal personal documents exist
		return
	}
	rel := f.Path
	if r.URL.Query().Get("size") == "thumb" && f.ThumbPath != "" {
		rel = f.ThumbPath
	}
	root := filepath.Join(a.cfg.DataDir, "files")
	full := filepath.Join(root, filepath.FromSlash(rel))
	if !strings.HasPrefix(full, filepath.Clean(root)+string(os.PathSeparator)) {
		a.notFound(w, r)
		return
	}
	fh, err := os.Open(full)
	if err != nil {
		a.notFound(w, r)
		return
	}
	defer fh.Close()
	st, err := fh.Stat()
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	w.Header().Set("Content-Type", f.Mime)
	// A file ID isn't a lasting identity for its content: SQLite reuses the
	// highest ID after a delete, a restored backup brings old IDs back, and
	// every demo start puts new photos under the same IDs. So browsers keep a
	// copy but check it each time; an unchanged file costs a 304.
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%s|%d|%d", rel, f.CreatedAt, st.Size(), st.ModTime().UnixNano())))
	w.Header().Set("ETag", `"`+hex.EncodeToString(sum[:12])+`"`)
	w.Header().Set("Cache-Control", "private, no-cache")
	http.ServeContent(w, r, "", st.ModTime(), fh)
}
