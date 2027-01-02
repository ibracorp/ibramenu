package apps

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
	"github.com/ibracorp/ibramenu/platform/internal/agent/policy"
)

// ErrBusy says that a change to an app is already under way on this host.
var ErrBusy = errors.New("another app change is in progress on this host")

const maxStepOutput = 48 << 10 // bytes of output that are kept for one step

// stepWriter adds what a program prints to the step that runs, so that
// apps.progress can show it while it happens.
type stepWriter struct {
	m    *Manager
	step int
}

func (w stepWriter) Write(p []byte) (int, error) {
	w.m.mu.Lock()
	defer w.m.mu.Unlock()
	s := &w.m.progress.Steps[w.step]
	s.Output += strings.ToValidUTF8(string(p), "\uFFFD")
	if len(s.Output) > maxStepOutput {
		s.Output = strings.ToValidUTF8(s.Output[len(s.Output)-maxStepOutput:], "")
	}
	return len(p), nil
}

// begin starts a change with its steps. Only one runs at a time.
func (m *Manager) begin(app, mode string, steps ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.busy {
		return ErrBusy
	}
	m.busy = true
	m.progress = ops.AppProgress{App: app, Mode: mode, Running: true, StartedAt: m.now().Unix()}
	for _, name := range steps {
		m.progress.Steps = append(m.progress.Steps, ops.AppStep{Name: name, State: ops.StepWaiting})
	}
	return nil
}

// end closes the change. Steps that never ran are marked as skipped.
func (m *Manager) end() ops.AppProgress {
	m.mu.Lock()
	for i := range m.progress.Steps {
		if m.progress.Steps[i].State == ops.StepWaiting {
			m.progress.Steps[i].State = ops.StepSkipped
		}
	}
	m.progress.Running = false
	m.busy = false
	m.mu.Unlock()
	return m.Progress()
}

// step runs one step and records how it went.
func (m *Manager) step(index int, do func(out io.Writer) error) error {
	m.mu.Lock()
	m.progress.Steps[index].State = ops.StepRunning
	m.mu.Unlock()
	out := stepWriter{m, index}
	err := do(out)
	if err != nil {
		fmt.Fprintf(out, "%v\n", err)
	}
	m.mu.Lock()
	m.progress.Steps[index].State = ops.StepOK
	if err != nil {
		m.progress.Steps[index].State = ops.StepFailed
	}
	m.mu.Unlock()
	return err
}

// skip marks a step that this change does not need.
func (m *Manager) skip(index int) {
	m.mu.Lock()
	m.progress.Steps[index].State = ops.StepSkipped
	m.mu.Unlock()
}

// addStep adds a step that only happens when something went wrong.
func (m *Manager) addStep(name string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.progress.Steps = append(m.progress.Steps, ops.AppStep{Name: name, State: ops.StepWaiting})
	return len(m.progress.Steps) - 1
}

func (m *Manager) composeArgs(project, folder, file, env string) []string {
	args := []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", project}
	if folder != "" {
		args = append(args, "--project-directory", m.path(folder))
	}
	if file != "" {
		args = append(args, "--file", file)
	}
	if env != "" {
		args = append(args, "--env-file", env)
	}
	return args
}

// compose runs Docker Compose for an app with the files that only root can
// reach, never with the copies in the app's folder.
func (m *Manager) compose(ctx context.Context, out io.Writer, id, folder string, command ...string) error {
	state := m.stateDir(id)
	args := m.composeArgs(id, folder, filepath.Join(state, "compose.yaml"), filepath.Join(state, ".env"))
	return m.Run(ctx, out, append(args, command...)...)
}

// Apply installs an app, updates it, or takes over an install of IBRAMENU 2.
// It returns every step with what it printed, also when one failed.
func (m *Manager) Apply(ctx context.Context, req ops.AppRequest, pol policy.Policy) (ops.AppProgress, error) {
	var steps []string
	switch req.Mode {
	case ops.AppInstall:
		steps = []string{"Check", "Write the app's files", "Pull the images", "Start the app", "Wait for it to come up"}
	case ops.AppUpdate:
		steps = []string{"Check", "Back up the current files", "Write the app's files", "Pull the images", "Stop the app", "Save a restore point", "Recreate the containers", "Wait for it to come up"}
	case ops.AppAdopt:
		steps = []string{"Check", "Back up the IBRAMENU 2 files", "Write the app's files", "Pull the images", "Remove the IBRAMENU 2 containers", "Start the app", "Wait for it to come up"}
	default:
		return ops.AppProgress{}, fmt.Errorf("%q is not install, update or adopt", req.Mode)
	}
	if err := m.begin(req.App, req.Mode, steps...); err != nil {
		return ops.AppProgress{}, err
	}
	err := m.apply(ctx, req, pol)
	return m.end(), err
}

func (m *Manager) apply(ctx context.Context, req ops.AppRequest, pol policy.Policy) error {
	var w *work
	if err := m.step(0, func(out io.Writer) error {
		var err error
		if w, err = m.prepare(ctx, req, pol); err != nil {
			return err
		}
		stops := 0
		for _, check := range w.plan.Checks {
			fmt.Fprintf(out, "%s: %s\n", check.State, check.Text)
			if check.State == ops.CheckStop {
				stops++
			}
		}
		if stops > 0 {
			return fmt.Errorf("blocked by %d of these checks, so nothing was changed", stops)
		}
		return nil
	}); err != nil {
		return err
	}
	name := w.recipe.Name
	id := w.recipe.ID

	switch req.Mode {
	case ops.AppInstall:
		rec := &record{ID: id, Recipe: w.print, Runs: w.runs, State: ops.AppFailed, Folder: w.folder, Detail: "The install didn't finish."}
		if w.rec != nil {
			rec.CreatedFolder, rec.OldProject = w.rec.CreatedFolder, w.rec.OldProject
		}
		fail := func(err error, format string, args ...any) error {
			rec.Detail = fmt.Sprintf(format, args...)
			m.save(rec)
			return fmt.Errorf("%s: %w", rec.Detail, err)
		}
		if err := m.step(1, func(out io.Writer) error { return m.writeFiles(ctx, out, w, rec) }); err != nil {
			return fmt.Errorf("couldn't write the files for %s: %w", name, err)
		}
		if err := m.step(2, func(out io.Writer) error { return m.compose(ctx, out, id, w.folder, "pull") }); err != nil {
			return fail(err, "Couldn't pull the images for %s, so it wasn't started. Its files were written and nothing else was changed.", name)
		}
		if err := m.step(3, func(out io.Writer) error { return m.compose(ctx, out, id, w.folder, "up", "--detach") }); err != nil {
			return fail(err, "Couldn't start %s. Whatever was created has been left in place for you to inspect.", name)
		}
		if err := m.step(4, func(out io.Writer) error { return m.healthy(ctx, out, w) }); err != nil {
			return fail(err, "%s started but isn't working yet. Its containers were left running so you can check their logs.", name)
		}
		rec.State, rec.Detail = ops.AppInstalled, ""
		return m.save(rec)

	case ops.AppUpdate:
		state := m.stateDir(id)
		previous := filepath.Join(state, "previous")
		if err := m.step(1, func(out io.Writer) error {
			return copyFiles(state, previous, "compose.yaml", ".env")
		}); err != nil {
			return fmt.Errorf("couldn't back up the files of %s, so nothing was changed: %w", name, err)
		}
		rec := *w.rec
		rec.Recipe, rec.Runs = w.print, w.runs
		// saved is the restore point of this update, once there is one.
		var saved *point
		// back puts the files back and, if the app was stopped or its
		// containers were made again, starts the app from them. If the
		// newer version has run, it may have changed the data, so the copy
		// in the restore point is put back as well.
		back := func(cause error, restart, data bool) error {
			data = data && saved != nil && saved.DataSaved
			ctx, cancel := unhurried(ctx)
			defer cancel()
			title := "Restore the previous files"
			if data {
				title = "Restore the previous version and data"
			}
			index := m.addStep(title)
			err := m.step(index, func(out io.Writer) error {
				if data {
					if err := m.stop(ctx, out, id); err != nil {
						return err
					}
					if err := m.restoreData(ctx, out, w.folder, saved); err != nil {
						return err
					}
				}
				if err := copyFiles(previous, state, "compose.yaml", ".env"); err != nil {
					return err
				}
				if err := m.copyToFolder(w.folder, state); err != nil {
					return err
				}
				if !restart {
					return nil
				}
				return m.compose(ctx, out, id, w.folder, "up", "--detach")
			})
			if err != nil {
				broken := *w.rec
				broken.State = ops.AppFailed
				broken.Detail = fmt.Sprintf("Updating %s failed, and the previous version couldn't be restored either. The original files are in %s.", name, filepath.Join(StateDir, id, "previous"))
				if saved != nil {
					broken.Detail = fmt.Sprintf("Updating %s failed, and the previous version couldn't be restored either. It's saved as a restore point, so try \"Undo update\".", name)
				}
				m.save(&broken)
				return fmt.Errorf("%s: %w", broken.Detail, cause)
			}
			m.save(w.rec)
			if saved != nil {
				// The app is as the restore point has it, so that is not needed.
				os.RemoveAll(filepath.Join(m.pointsDir(id), saved.ID))
			}
			return fmt.Errorf("updating %s failed, and it's running again as it was before: %w", name, cause)
		}
		if err := m.step(2, func(out io.Writer) error { return m.writeFiles(ctx, out, w, &rec) }); err != nil {
			return back(err, false, false)
		}
		if err := m.step(3, func(out io.Writer) error { return m.compose(ctx, out, id, w.folder, "pull") }); err != nil {
			return back(err, false, false)
		}
		// Only now, with the new images on the host, is the app stopped
		// for the copy of its data.
		copyData := w.point && len(w.places) > 0
		if copyData {
			if err := m.step(4, func(out io.Writer) error { return m.stop(ctx, out, id) }); err != nil {
				return back(err, true, false)
			}
		} else {
			m.skip(4)
		}
		if w.point {
			if err := m.step(5, func(out io.Writer) error {
				var err error
				saved, err = m.savePoint(ctx, out, w.recipe, w.rec, previous, ops.PointUpdate, copyData)
				return err
			}); err != nil {
				return back(err, copyData, false)
			}
		} else {
			m.skip(5)
		}
		if err := m.step(6, func(out io.Writer) error { return m.compose(ctx, out, id, w.folder, "up", "--detach") }); err != nil {
			return back(err, true, true)
		}
		if err := m.step(7, func(out io.Writer) error { return m.healthy(ctx, out, w) }); err != nil {
			return back(err, true, true)
		}
		rec.State, rec.Detail = ops.AppInstalled, ""
		if err := m.save(&rec); err != nil {
			return err
		}
		m.prune(id)
		return nil
	}

	// Take over an install of IBRAMENU 2.
	state := m.stateDir(id)
	old := filepath.Join(state, "version-2")
	if err := m.step(1, func(out io.Writer) error {
		if err := os.MkdirAll(old, 0o700); err != nil {
			return err
		}
		if err := os.Chmod(m.path(StateDir), 0o700); err != nil {
			return err
		}
		root, err := os.OpenRoot(m.path(w.folder))
		if err != nil {
			return err
		}
		defer root.Close()
		for _, file := range []string{"compose.yaml", ".env"} {
			data, err := readInside(root, file)
			if errors.Is(err, fs.ErrNotExist) && file == ".env" {
				os.Remove(filepath.Join(old, file))
				continue
			}
			if err != nil {
				return err
			}
			if err := writeFile(filepath.Join(old, file), data, 0o600); err != nil {
				return err
			}
		}
		fmt.Fprintf(out, "Kept in %s\n", filepath.Join(StateDir, id, "version-2"))
		return nil
	}); err != nil {
		return fmt.Errorf("couldn't back up the IBRAMENU 2 files, so nothing was changed: %w", err)
	}
	rec := &record{ID: id, Recipe: w.print, Runs: w.runs, State: ops.AppFailed, Folder: w.folder, OldProject: w.oldProject,
		Detail: "The take-over didn't finish."}
	removed := false
	// back puts the install of IBRAMENU 2 back as it was.
	back := func(cause error) error {
		index := m.addStep("Restore the IBRAMENU 2 files")
		err := m.step(index, func(out io.Writer) error {
			if removed {
				// The new containers go, so that the old ones can have their names.
				if err := m.Run(ctx, out, append(m.composeArgs(id, "", "", ""), "down")...); err != nil {
					return err
				}
			}
			if err := m.copyToFolder(w.folder, old); err != nil {
				return err
			}
			if !removed {
				return nil
			}
			args := m.composeArgs(w.oldProject, w.folder, filepath.Join(old, "compose.yaml"), "")
			return m.Run(ctx, out, append(args, "up", "--detach")...)
		})
		if err != nil {
			rec.Detail = fmt.Sprintf("Taking over %s failed, and the IBRAMENU 2 install couldn't be restored either. Its files are in %s, and its data wasn't touched.", name, filepath.Join(StateDir, id, "version-2"))
			m.save(rec)
			return fmt.Errorf("%s: %w", rec.Detail, cause)
		}
		// As before: the agent forgets the app, and keeps the copy.
		for _, file := range []string{"app.json", "compose.yaml", ".env"} {
			os.Remove(filepath.Join(state, file))
		}
		return fmt.Errorf("taking over %s failed, and it's running again as IBRAMENU 2 installed it: %w", name, cause)
	}
	if err := m.step(2, func(out io.Writer) error { return m.writeFiles(ctx, out, w, rec) }); err != nil {
		return back(err)
	}
	if err := m.step(3, func(out io.Writer) error { return m.compose(ctx, out, id, w.folder, "pull") }); err != nil {
		return back(err)
	}
	if err := m.step(4, func(out io.Writer) error {
		removed = true
		// By the project's name alone: its containers say which they are,
		// and the old Compose file is not read. Volumes and data stay.
		return m.Run(ctx, out, append(m.composeArgs(w.oldProject, "", "", ""), "down")...)
	}); err != nil {
		return back(err)
	}
	if err := m.step(5, func(out io.Writer) error { return m.compose(ctx, out, id, w.folder, "up", "--detach") }); err != nil {
		return back(err)
	}
	if err := m.step(6, func(out io.Writer) error { return m.healthy(ctx, out, w) }); err != nil {
		return back(err)
	}
	rec.State, rec.Detail = ops.AppInstalled, ""
	return m.save(rec)
}

// healthy waits until the app works, as its recipe says how to tell.
func (m *Manager) healthy(ctx context.Context, out io.Writer, w *work) error {
	h := w.recipe.Health
	if h == nil || h.Running {
		m.pause(ctx, 20*time.Second)
		containers, err := m.Containers(ctx)
		if err != nil {
			return err
		}
		all, running := 0, 0
		for _, c := range containers {
			if c.Project == w.recipe.ID {
				all++
				if c.Running {
					running++
				}
			}
		}
		if all == 0 || running < all {
			return fmt.Errorf("only %d of its %d containers are running after 20 seconds", running, all)
		}
		fmt.Fprintf(out, "Its %d container(s) are still running after 20 seconds.\n", all)
		return nil
	}
	values := map[string]string{}
	for _, s := range w.settings {
		values[s.Name] = s.Value
	}
	// The app is asked on this host itself, or on the one address of this
	// host that its ports listen on.
	at := "127.0.0.1"
	if bind := values["BIND_ADDRESS"]; bind != "" && catalogue.PublishesPorts(w.compose) {
		at = bind
	}
	address := "http://" + net.JoinHostPort(at, portValue(h.Port, values)) + h.Path
	seconds := max(h.StartSeconds, 30)
	code := 0
	for waited := 0; waited < seconds && ctx.Err() == nil; waited += 2 {
		if code = m.Answers(ctx, address); code >= 200 && code < 400 {
			fmt.Fprintf(out, "%s responded with %d after about %d seconds.\n", address, code, waited)
			return nil
		}
		m.pause(ctx, 2*time.Second)
	}
	if code == 0 {
		return fmt.Errorf("%s didn't respond within %d seconds", address, seconds)
	}
	return fmt.Errorf("%s is returning %d, which isn't a working page, after %d seconds", address, code, seconds)
}

// Remove removes an app's containers. Its data goes only if asked.
func (m *Manager) Remove(ctx context.Context, req ops.AppRemoveRequest) (ops.AppProgress, error) {
	recipe, _, _, err := m.recipe(req.App)
	name := req.App
	if err == nil {
		name = recipe.Name
	}
	rec, err := m.load(req.App)
	if err != nil {
		return ops.AppProgress{}, err
	}
	if rec == nil {
		if recipe != nil && m.isLegacy(recipe) {
			return ops.AppProgress{}, fmt.Errorf("IBRAMENU 2 installed %s and IBRAMENU 3 hasn't taken it over, so it won't remove it", name)
		}
		return ops.AppProgress{}, fmt.Errorf("%s isn't installed on this host", name)
	}
	steps := []string{"Stop and remove the containers"}
	if req.DeleteData {
		steps = append(steps, "Delete the app's folder and volumes")
	}
	if err := m.begin(req.App, "remove", steps...); err != nil {
		return ops.AppProgress{}, err
	}
	err = m.remove(ctx, req, rec, name)
	return m.end(), err
}

func (m *Manager) remove(ctx context.Context, req ops.AppRemoveRequest, rec *record, name string) error {
	state := m.stateDir(rec.ID)
	if err := m.step(0, func(out io.Writer) error {
		command := []string{"down"}
		if req.DeleteData {
			command = append(command, "--volumes")
		}
		if _, err := os.Stat(filepath.Join(state, "compose.yaml")); err == nil {
			if err := m.compose(ctx, out, rec.ID, rec.Folder, command...); err != nil {
				return err
			}
		} else if err := m.Run(ctx, out, append(m.composeArgs(rec.ID, "", "", ""), command...)...); err != nil {
			return err
		}
		if !req.DeleteData {
			fmt.Fprintf(out, "Kept: %s, with the app's data and passwords. Installing %s again will reuse them.\n", rec.Folder, name)
		}
		return nil
	}); err != nil {
		return fmt.Errorf("couldn't remove the containers of %s, and nothing was deleted: %w", name, err)
	}
	if !req.DeleteData {
		rec.State, rec.Detail = ops.AppRemoved, ""
		return m.save(rec)
	}
	return m.step(1, func(out io.Writer) error {
		// Only a folder of its own, directly in the apps folder, is ever
		// deleted, and through a handle that cannot leave the apps folder.
		base := filepath.Base(rec.Folder)
		if filepath.Dir(rec.Folder) != AppsDir || base == "." || base == ".." || base == "/" {
			return fmt.Errorf("%s isn't its own folder inside %s, so it wasn't deleted", rec.Folder, AppsDir)
		}
		root, err := os.OpenRoot(m.path(AppsDir))
		if err == nil {
			defer root.Close()
			err = root.RemoveAll(base)
		}
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("couldn't fully delete %s: %w", rec.Folder, err)
		}
		fmt.Fprintf(out, "Deleted %s. Folders you pointed the app at, such as a media library, weren't touched.\n", rec.Folder)
		return os.RemoveAll(state)
	})
}

// ---- files ----

// readInside reads a small plain file of a folder. A link is not followed
// out of the folder.
func readInside(root *os.Root, name string) ([]byte, error) {
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 1<<20 {
		return nil, fmt.Errorf("%s is not a plain file of a usual size", name)
	}
	return io.ReadAll(file)
}

// writeInside replaces a file of a folder in one step. If a link sits where
// the file goes, the link is replaced and not followed.
func writeInside(root *os.Root, name string, data []byte, mode os.FileMode) error {
	tmp := name + ".ibramenu-new"
	root.Remove(tmp)
	file, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	_, err = file.Write(data)
	if err == nil {
		err = file.Chmod(mode)
	}
	if cerr := file.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = root.Rename(tmp, name)
	}
	if err != nil {
		root.Remove(tmp)
	}
	return err
}

// makeDirs creates a folder inside root with the folders above it, and
// hands it to the app's user if it is new. Folders that exist are left as
// they are.
func makeDirs(root *os.Root, rel string, uid, gid int) error {
	rel = filepath.Clean(rel)
	if rel == "." {
		return nil
	}
	if filepath.IsAbs(rel) || rel == ".." || strings.HasPrefix(rel, "../") {
		return fmt.Errorf("%s is not inside the folder", rel)
	}
	at := ""
	parts := strings.Split(rel, "/")
	for i, part := range parts {
		at = filepath.Join(at, part)
		info, err := root.Lstat(at)
		if err == nil {
			if !info.IsDir() {
				return fmt.Errorf("%s already exists and isn't a folder", at)
			}
			continue
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := root.Mkdir(at, 0o755); err != nil {
			return err
		}
		// Only the folder that was asked for goes to the app's user. The
		// ones above it stay root's.
		if i == len(parts)-1 && os.Geteuid() == 0 {
			if err := root.Chown(at, uid, gid); err != nil {
				return err
			}
		}
	}
	return nil
}

func copyFiles(from, to string, names ...string) error {
	if err := os.MkdirAll(to, 0o700); err != nil {
		return err
	}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(from, name))
		if errors.Is(err, fs.ErrNotExist) {
			os.Remove(filepath.Join(to, name))
			continue
		}
		if err != nil {
			return err
		}
		if err := writeFile(filepath.Join(to, name), data, 0o600); err != nil {
			return err
		}
	}
	return nil
}

// copyToFolder puts compose.yaml and .env from a folder that only root can
// reach into the app's folder, for the person. A file that is not in from
// is removed from the app's folder too.
func (m *Manager) copyToFolder(folder, from string) error {
	root, err := os.OpenRoot(m.path(folder))
	if err != nil {
		return err
	}
	defer root.Close()
	for name, mode := range map[string]os.FileMode{"compose.yaml": 0o644, ".env": 0o600} {
		data, err := os.ReadFile(filepath.Join(from, name))
		if errors.Is(err, fs.ErrNotExist) {
			root.Remove(name)
			continue
		}
		if err != nil {
			return err
		}
		if err := writeInside(root, name, data, mode); err != nil {
			return err
		}
	}
	return nil
}

// writeFiles writes everything the app needs before Docker Compose starts
// it, and saves what the agent knows about it.
func (m *Manager) writeFiles(ctx context.Context, out io.Writer, w *work, rec *record) error {
	uid, _ := strconv.Atoi(w.value("PUID"))
	gid, _ := strconv.Atoi(w.value("PGID"))
	env, err := catalogue.EnvFile(w.settings)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(m.path(AppsDir), 0o755); err != nil {
		return err
	}
	folder := m.path(w.folder)
	info, err := os.Lstat(folder)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if err := os.Mkdir(folder, 0o755); err != nil {
			return err
		}
		rec.CreatedFolder = true
	case err != nil:
		return err
	case !info.IsDir():
		return fmt.Errorf("%s is not a folder", w.folder)
	}
	root, err := os.OpenRoot(folder)
	if err != nil {
		return err
	}
	defer root.Close()

	// Storage folders, each handed to the app's user when it is new.
	places := map[string]string{}
	for _, s := range w.recipe.Storage {
		if s.Folder == "" {
			continue
		}
		place := w.value(s.Name)
		if err := makeDirs(root, place, uid, gid); err != nil {
			return fmt.Errorf("%s: %w", s.Label, err)
		}
		places[s.Name] = place
	}
	// Folders that the person pointed the app at, if they are not there yet.
	for _, in := range w.recipe.Inputs {
		if in.Type == "path" {
			if err := m.makeOutside(w.value(in.Name), uid, gid); err != nil {
				return fmt.Errorf("%s: %w", in.Label, err)
			}
		}
	}
	// Settings files. One that is already there is kept.
	for _, f := range w.recipe.Files {
		target := filepath.Join(places[f.Storage], filepath.FromSlash(f.Path))
		if _, err := root.Lstat(target); err == nil {
			continue
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := makeDirs(root, filepath.Dir(target), uid, gid); err != nil {
			return err
		}
		content, mode := f.Fill(w.settings)
		if err := writeInside(root, target, []byte(content), mode); err != nil {
			return err
		}
		if os.Geteuid() == 0 {
			if err := root.Chown(target, uid, gid); err != nil {
				return err
			}
		}
	}

	// What Docker Compose is given, where only root can reach it.
	state := m.stateDir(w.recipe.ID)
	if err := os.MkdirAll(state, 0o700); err != nil {
		return err
	}
	if err := os.Chmod(m.path(StateDir), 0o700); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(state, "compose.yaml"), w.compose, 0o600); err != nil {
		return err
	}
	if err := writeFile(filepath.Join(state, ".env"), []byte(env), 0o600); err != nil {
		return err
	}
	// The same two files in the app's folder, so that the app can be run
	// by hand with "docker compose" and without IBRAMENU.
	if err := m.copyToFolder(w.folder, state); err != nil {
		return err
	}
	if err := m.save(rec); err != nil {
		return err
	}
	fmt.Fprintf(out, "Wrote compose.yaml and .env to %s.\n", w.folder)

	// The network that apps share with a reverse proxy.
	if network := w.value("SHARED_NETWORK"); strings.Contains(string(w.compose), "${SHARED_NETWORK}") {
		if m.Run(ctx, io.Discard, "network", "inspect", "--format", "{{.Name}}", network) != nil {
			if err := m.Run(ctx, io.Discard, "network", "create", network); err != nil {
				return fmt.Errorf("couldn't create the Docker network %s: %w", network, err)
			}
			fmt.Fprintf(out, "Created the Docker network %s, which apps share with your reverse proxy.\n", network)
		}
	}
	return nil
}

// makeOutside creates a folder that the person pointed an app at, if it
// does not exist. The plan has checked that it is in an allowed place. It is
// created from the deepest folder that exists, through a handle that a
// link cannot lead out of.
func (m *Manager) makeOutside(path string, uid, gid int) error {
	path = filepath.Clean(path)
	if _, err := os.Stat(m.path(path)); err == nil {
		return nil
	}
	base := path
	for {
		base = filepath.Dir(base)
		if _, err := os.Stat(m.path(base)); err == nil || base == "/" {
			break
		}
	}
	root, err := os.OpenRoot(m.path(base))
	if err != nil {
		return err
	}
	defer root.Close()
	rel, err := filepath.Rel(base, path)
	if err != nil {
		return err
	}
	return makeDirs(root, rel, uid, gid)
}
