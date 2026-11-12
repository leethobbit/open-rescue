package demo

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/leethobbit/open-rescue/internal/photo"
	"github.com/leethobbit/open-rescue/internal/store"
)

// Species photos for the demo: photos/<library key>.jpg, freely licensed,
// credited in photos/CREDITS.txt. Species without one keep the placeholder.
//
//go:embed photos/*.jpg photos/CREDITS.txt
var photoFS embed.FS

// PhotoCredits is the attribution for the demo's photos, served by the demo.
func PhotoCredits() string {
	b, _ := photoFS.ReadFile("photos/CREDITS.txt")
	return string(b)
}

// attachPhotos gives every demo animal its species' photo, written to
// filesDir the same way an upload is (a display copy and a thumbnail). Each
// animal gets its own copy, so deleting one animal's photo leaves the rest.
func attachPhotos(ctx context.Context, st *store.Store, filesDir string, now time.Time) error {
	species, err := st.ListSpecies(ctx, store.SpeciesFilter{})
	if err != nil {
		return err
	}
	processed := map[int64]photo.Result{} // by species ID
	for _, sp := range species {
		data, err := photoFS.ReadFile("photos/" + sp.LibraryKey + ".jpg")
		if err != nil || sp.LibraryKey == "" {
			continue
		}
		res, err := photo.Process(data)
		if err != nil {
			return fmt.Errorf("demo photo %s: %w", sp.LibraryKey, err)
		}
		processed[sp.ID] = res
	}
	animals, _, err := st.ListAnimals(ctx, store.AnimalFilter{Group: "all", Limit: 500})
	if err != nil {
		return err
	}
	return st.InTx(ctx, func(tx *sql.Tx) error {
		for _, an := range animals {
			res, ok := processed[an.SpeciesID]
			if !ok {
				continue
			}
			rel := fmt.Sprintf("animals/%d", an.ID)
			dir := filepath.Join(filesDir, filepath.FromSlash(rel))
			if err := os.MkdirAll(dir, 0o750); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "demo.jpg"), res.Display, 0o640); err != nil {
				return err
			}
			if err := os.WriteFile(filepath.Join(dir, "demo_t.jpg"), res.Thumb, 0o640); err != nil {
				return err
			}
			id, err := st.CreateFile(ctx, tx, store.File{OwnerType: "animal", OwnerID: an.ID, Kind: "photo",
				Filename: "demo.jpg", Mime: "image/jpeg", Bytes: int64(len(res.Display)), Path: rel + "/demo.jpg",
				ThumbPath: rel + "/demo_t.jpg", Width: res.Width, Height: res.Height}, now)
			if err != nil {
				return err
			}
			if err := st.SetPrimaryPhoto(ctx, tx, an.ID, id, now); err != nil {
				return err
			}
		}
		return nil
	})
}
