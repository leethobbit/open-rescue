package app

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"time"

	"github.com/leethobbit/open-rescue/internal/backup"
	"github.com/leethobbit/open-rescue/internal/store"
)

type backupsData struct {
	Backups    []backup.Info
	Dir        string
	LastAgo    string
	Stale      bool // no backup in over two days
	Configured bool
}

func (a *App) backupsPage(w http.ResponseWriter, r *http.Request) {
	d := backupsData{Configured: a.cfg.Backups != nil}
	if d.Configured {
		list, err := a.cfg.Backups.List()
		if err != nil {
			a.serverError(w, r, err)
			return
		}
		d.Backups, d.Dir = list, a.cfg.Backups.Dir
		if abs, err := filepath.Abs(d.Dir); err == nil {
			d.Dir = abs
		}
		if len(list) > 0 {
			org, err := a.store.Org(r.Context())
			if err != nil {
				a.serverError(w, r, err)
				return
			}
			d.LastAgo = ago(store.FormatTime(list[0].At), a.now(), org.TimeZone)
		}
		d.Stale = len(list) == 0 || a.now().Sub(list[0].At) > 48*time.Hour
	}
	a.render(w, r, http.StatusOK, "backups", Page{Title: "Backups", Active: "settings", Sub: "backups", Data: d})
}

func (a *App) backupNow(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Backups == nil {
		a.notFound(w, r)
		return
	}
	info, err := a.cfg.Backups.Run(r.Context())
	if err != nil {
		a.serverError(w, r, err)
		return
	}
	u := currentUser(r)
	if err := a.store.Audit(r.Context(), a.store.DB, a.now(), u.ID, store.ActionCreate, "backup", 0, "Backed up now: "+info.Name); err != nil {
		a.log.Error("audit backup", "err", err)
	}
	a.flash(w, r, "Backup saved.")
	http.Redirect(w, r, "/settings/backups", http.StatusSeeOther)
}

func (a *App) backupDownload(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Backups == nil {
		a.notFound(w, r)
		return
	}
	f, info, err := a.cfg.Backups.Open(r.PathValue("name"))
	if err != nil {
		a.notFound(w, r)
		return
	}
	defer f.Close()
	// Downloads can outlast the server's 60-second write timeout on slow links.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(30 * time.Minute))
	u := currentUser(r)
	if err := a.store.Audit(r.Context(), a.store.DB, a.now(), u.ID, "download", "backup", 0, "Downloaded backup "+info.Name); err != nil {
		a.log.Error("audit backup download", "err", err)
	}
	w.Header().Set("Content-Type", "application/vnd.sqlite3")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, info.Name))
	w.Header().Set("Cache-Control", "no-store")
	http.ServeContent(w, r, info.Name, info.At, f)
}

func (a *App) backupExport(w http.ResponseWriter, r *http.Request) {
	if a.cfg.Backups == nil {
		a.notFound(w, r)
		return
	}
	u := currentUser(r)
	if err := a.store.Audit(r.Context(), a.store.DB, a.now(), u.ID, "download", "backup", 0, "Downloaded all data (database + photos)"); err != nil {
		a.log.Error("audit export", "err", err)
	}
	_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(2 * time.Hour))
	name := "openrescue-export-" + a.now().Format("2006-01-02") + ".zip"
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, name))
	w.Header().Set("Cache-Control", "no-store")
	if err := a.cfg.Backups.WriteZip(r.Context(), w); err != nil {
		// Headers are already sent; the browser sees a broken download.
		a.log.Error("export failed", "err", err)
		io.WriteString(w, "\n\nEXPORT FAILED: "+err.Error())
	}
}
