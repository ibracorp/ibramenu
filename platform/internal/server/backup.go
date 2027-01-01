package server

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"mime/multipart"
	"net/http"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/backup"
	"github.com/ibracorp/ibramenu/platform/internal/updates"
)

// Option adds something to the site that not every caller has.
type Option func(*server)

// WithBackup lets people download a backup of this installation and restore
// one. restart is called after a restore is ready: it has to stop IBRAMENU
// and start it again, because the restored data moves into place at a start.
func WithBackup(paths backup.Paths, restart func()) Option {
	return func(s *server) {
		s.backupPaths = paths
		s.restart = restart
	}
}

// WithScheduledBackups lets administrators have IBRAMENU back itself up to a
// folder on chosen days. It needs WithBackup.
func WithScheduledBackups(scheduler *backup.Scheduler) Option {
	return func(s *server) { s.scheduled = scheduler }
}

// WithUpdates tells administrators when a newer IBRAMENU has been released.
func WithUpdates(checker *updates.Checker) Option {
	return func(s *server) { s.updates = checker }
}

// How long a backup may take to make and send, or to arrive. The usual
// limits are meant for small answers.
const backupTime = 30 * time.Minute

// backupInfo says what the Backup page can offer.
func (s *server) backupInfo(w http.ResponseWriter, r *http.Request) {
	info := map[string]any{"available": s.restart != nil}
	if s.restart != nil && s.scheduled != nil {
		status, err := s.scheduled.Status(r.Context())
		if err != nil {
			writeError(w, r, err)
			return
		}
		info["scheduled"] = status
	}
	writeJSON(w, http.StatusOK, info)
}

// scheduledBackups answers whether this installation makes scheduled
// backups, and says so to the person if it doesn't.
func (s *server) scheduledBackups(w http.ResponseWriter) bool {
	if s.restart == nil || s.scheduled == nil {
		writeJSON(w, http.StatusNotFound, problem{"Backups aren't available here."})
		return false
	}
	return true
}

// saveBackupPlan changes when IBRAMENU backs itself up, how many backups it
// keeps and the backup password it uses. That password decides who can open
// the backups from then on, so the person proves once more who they are.
func (s *server) saveBackupPlan(w http.ResponseWriter, r *http.Request) {
	var in struct {
		backup.Plan
		Password, Code, Passphrase string
	}
	if !readJSON(w, r, &in) || !s.scheduledBackups(w) {
		return
	}
	user := signedInUser(r)
	if err := s.auth.ConfirmFully(r.Context(), r.RemoteAddr, user, in.Password, in.Code); err != nil {
		s.refused(r, user, "change scheduled backups", err)
		writeError(w, r, err)
		return
	}
	if err := s.scheduled.Save(r.Context(), user.Name, in.Plan, in.Passphrase); err != nil {
		writeError(w, r, err)
		return
	}
	s.backupInfo(w, r)
}

// backUpNow makes a backup into the folder straight away.
func (s *server) backUpNow(w http.ResponseWriter, r *http.Request) {
	if !s.scheduledBackups(w) {
		return
	}
	extend(w)
	_, err := s.scheduled.Run(r.Context(), signedInUser(r).Name)
	if errors.Is(err, backup.ErrBusy) {
		writeJSON(w, http.StatusConflict, problem{err.Error()})
		return
	} else if err != nil {
		writeError(w, r, err)
		return
	}
	s.backupInfo(w, r)
}

// savedBackup sends one of the backups in the folder. It is encrypted with
// the saved backup password, and useless without it.
func (s *server) savedBackup(w http.ResponseWriter, r *http.Request) {
	if !s.scheduledBackups(w) {
		return
	}
	name := r.PathValue("name")
	file, err := s.scheduled.Open(name)
	if err != nil {
		writeJSON(w, http.StatusNotFound, problem{backup.ErrNoCopy.Error()})
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		writeError(w, r, err)
		return
	}
	extend(w)
	s.record(r, signedInUser(r).Name, "download a saved backup", name, "ok")
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", fmt.Sprint(info.Size()))
	h.Set("Content-Disposition", `attachment; filename="`+name+`"`)
	h.Set("Cache-Control", "no-store")
	if _, err := io.Copy(w, file); err != nil {
		slog.Warn("a saved backup was not downloaded completely", "error", err)
	}
}

// downloadBackup answers with a backup of everything IBRAMENU keeps,
// encrypted with the backup password in the request. The file is worth as
// much as the account, so the person proves once more who they are.
func (s *server) downloadBackup(w http.ResponseWriter, r *http.Request) {
	var in struct{ Password, Code, Passphrase string }
	if !readJSON(w, r, &in) {
		return
	}
	if s.restart == nil {
		writeJSON(w, http.StatusNotFound, problem{"Backups aren't available here."})
		return
	}
	user := signedInUser(r)
	if err := backup.CheckPassphrase(in.Passphrase); err != nil {
		writeError(w, r, err)
		return
	}
	if err := s.auth.ConfirmFully(r.Context(), r.RemoteAddr, user, in.Password, in.Code); err != nil {
		s.refused(r, user, "download a backup", err)
		writeError(w, r, err)
		return
	}
	extend(w)
	file, err := backup.Create(r.Context(), s.db, s.backupPaths, s.version, in.Passphrase)
	if err != nil {
		s.record(r, user.Name, "download a backup", "IBRAMENU", "failed")
		writeError(w, r, err)
		return
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		writeError(w, r, err)
		return
	}
	s.record(r, user.Name, "download a backup", "IBRAMENU", "ok")
	h := w.Header()
	h.Set("Content-Type", "application/octet-stream")
	h.Set("Content-Length", fmt.Sprint(info.Size()))
	h.Set("Content-Disposition", `attachment; filename="`+backupName(time.Now())+`"`)
	h.Set("Cache-Control", "no-store")
	if _, err := io.Copy(w, file); err != nil {
		slog.Warn("a backup was not downloaded completely", "error", err)
	}
}

func backupName(at time.Time) string {
	return "ibramenu-backup-" + at.Format("2006-01-02-1504") + ".ibramenu"
}

// restore replaces everything IBRAMENU keeps with a backup, for someone who
// is signed in. The form has the fields password, code and passphrase, and
// then the file.
func (s *server) restore(w http.ResponseWriter, r *http.Request) {
	user := signedInUser(r)
	s.restoreFrom(w, r, user.Name, []string{"password", "code", "passphrase"}, func(fields map[string]string) error {
		err := s.auth.ConfirmFully(r.Context(), r.RemoteAddr, user, fields["password"], fields["code"])
		if err != nil {
			s.refused(r, user, "restore a backup", err)
		}
		return err
	})
}

// restoreAtSetup restores a backup into an installation that has no
// administrator yet. The setup code stands in for the password, as it does
// when the first account is created. The form has the fields code and
// passphrase, and then the file.
func (s *server) restoreAtSetup(w http.ResponseWriter, r *http.Request) {
	s.restoreFrom(w, r, "setup", []string{"code", "passphrase"}, func(fields map[string]string) error {
		return s.auth.CheckSetupCode(r.RemoteAddr, fields["code"])
	})
}

func (s *server) restoreFrom(w http.ResponseWriter, r *http.Request, who string, names []string, allowed func(map[string]string) error) {
	if s.restart == nil {
		writeJSON(w, http.StatusNotFound, problem{"Backups aren't available here."})
		return
	}
	extend(w)
	r.Body = http.MaxBytesReader(w, r.Body, backup.MaxSize)
	form, err := r.MultipartReader()
	if err != nil {
		writeJSON(w, http.StatusBadRequest, problem{"Couldn't read the request."})
		return
	}
	// The fields come before the file, so nothing of the file is read
	// before the person has proved who they are.
	fields := map[string]string{}
	for _, name := range names {
		value, err := formField(form, name)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, problem{"Couldn't read the request."})
			return
		}
		fields[name] = value
	}
	if err := allowed(fields); err != nil {
		writeError(w, r, err)
		return
	}
	file, err := form.NextPart()
	if err != nil || file.FormName() != "file" {
		writeJSON(w, http.StatusBadRequest, problem{"Choose a backup file first."})
		return
	}
	manifest, err := backup.Stage(file, fields["passphrase"], s.backupPaths)
	if err != nil {
		if backup.ForPerson(err) {
			s.record(r, who, "restore a backup", "IBRAMENU", "refused: "+err.Error())
		}
		writeError(w, r, err)
		return
	}
	// The restored data gets a line about this in its own audit log.
	if err := backup.By(s.backupPaths, who); err != nil {
		slog.Warn("could not note who restored the backup", "error", err)
	}
	// The last line the current data gets. The restored data has a log of its own.
	s.record(r, who, "restore a backup", "IBRAMENU", "ok, restarting")
	slog.Info("a backup is ready to be restored, so IBRAMENU restarts", "made by version", manifest.Version,
		"made at", time.Unix(manifest.Created, 0).UTC().Format(time.RFC3339))
	writeJSON(w, http.StatusOK, map[string]any{"state": "restarting", "version": manifest.Version, "created": manifest.Created})
	// Let the answer leave first.
	time.AfterFunc(500*time.Millisecond, s.restart)
}

// formField reads the next part of a form, which must be a short text
// field with this name.
func formField(form *multipart.Reader, name string) (string, error) {
	part, err := form.NextPart()
	if err != nil {
		return "", err
	}
	if part.FormName() != name || part.FileName() != "" {
		return "", errors.New("unexpected field")
	}
	value, err := io.ReadAll(io.LimitReader(part, 1024+1))
	if err != nil || len(value) > 1024 {
		return "", errors.New("field too long")
	}
	return string(value), nil
}

// extend gives a request more time than the server allows by default.
func extend(w http.ResponseWriter) {
	control := http.NewResponseController(w)
	until := time.Now().Add(backupTime)
	// Not every connection can do this: then the usual limits stay.
	_ = control.SetReadDeadline(until)
	_ = control.SetWriteDeadline(until)
}
