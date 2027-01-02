package apps

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ibracorp/ibramenu/platform/catalogue"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// A restore point is what an app needs to go back to an earlier moment: the
// Compose file and the settings it ran with, and a copy of its data. Going
// back to an older image alone is not enough, because a newer version may
// have changed the data in a way the older one cannot read.
//
// Restore points are kept in the app's folder under StateDir, where only
// root can reach them. That matters twice: the copy holds everything the
// app knows, and the Compose file in it is handed to Docker again when
// someone undoes an update. Both were written by the agent itself.

// keepPoints is how many restore points are kept for each app. A copy of
// the data can be large, so older ones are deleted.
const keepPoints = 2

// pointData is one storage folder of an app in a restore point.
type pointData struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Place is where the folder is, inside the app's folder.
	Place   string `json:"place"`
	Archive string `json:"archive"`
	Files   int    `json:"files"`
	Bytes   int64  `json:"bytes"`
}

// KeptImages names the images that a restore point goes back to, each with
// the app that it belongs to.
func (m *Manager) KeptImages() map[string]string {
	kept := map[string]string{}
	for _, id := range catalogue.IDs(m.recipes()) {
		for _, p := range m.points(id) {
			for _, image := range p.Images {
				kept[image] = id
			}
		}
	}
	return kept
}

// point is what the agent writes down about a restore point.
type point struct {
	ID        string   `json:"id"`
	App       string   `json:"app"`
	CreatedAt int64    `json:"createdAt"`
	Reason    string   `json:"reason"`
	Recipe    string   `json:"recipe"`
	Runs      string   `json:"runs,omitempty"` // as in the app's record
	Images    []string `json:"images"`
	// DataSaved is false if the person chose to update without a copy.
	DataSaved bool        `json:"dataSaved"`
	Data      []pointData `json:"data"`
	// Complete is set last. A restore point without it was cut short and
	// is never used.
	Complete bool `json:"complete"`
}

func (m *Manager) pointsDir(id string) string { return filepath.Join(m.stateDir(id), "points") }

// loadPoint reads one restore point. It returns nil if there is none that
// was finished.
func (m *Manager) loadPoint(id, pointID string) *point {
	if !ops.ValidPoint(pointID) {
		return nil
	}
	raw, err := os.ReadFile(filepath.Join(m.pointsDir(id), pointID, "point.json"))
	if err != nil || len(raw) > 1<<20 {
		return nil
	}
	var p point
	if json.Unmarshal(raw, &p) != nil || p.ID != pointID || p.App != id || !p.Complete {
		return nil
	}
	return &p
}

// points lists the finished restore points of an app, newest first.
func (m *Manager) points(id string) []point {
	entries, _ := os.ReadDir(m.pointsDir(id))
	var list []point
	for _, entry := range entries {
		if p := m.loadPoint(id, entry.Name()); p != nil {
			list = append(list, *p)
		}
	}
	sort.Slice(list, func(i, j int) bool {
		if list[i].CreatedAt != list[j].CreatedAt {
			return list[i].CreatedAt > list[j].CreatedAt
		}
		return list[i].ID > list[j].ID
	})
	return list
}

// listed is a restore point as apps.list reports it.
func (m *Manager) listed(p point) ops.AppPoint {
	out := ops.AppPoint{ID: p.ID, CreatedAt: p.CreatedAt, Reason: p.Reason, Images: p.Images, Data: p.DataSaved}
	entries, _ := os.ReadDir(filepath.Join(m.pointsDir(p.App), p.ID))
	for _, entry := range entries {
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			out.Bytes += info.Size()
		}
	}
	return out
}

// prune deletes the restore points of an app beyond the newest ones, and
// any that were cut short.
func (m *Manager) prune(id string) {
	kept := map[string]bool{}
	for i, p := range m.points(id) {
		if i < keepPoints {
			kept[p.ID] = true
		}
	}
	entries, _ := os.ReadDir(m.pointsDir(id))
	for _, entry := range entries {
		if !kept[entry.Name()] {
			os.RemoveAll(filepath.Join(m.pointsDir(id), entry.Name()))
		}
	}
}

// sizeWords writes a number of bytes the way people say it.
func sizeWords(n int64) string {
	switch {
	case n >= 1<<30:
		return fmt.Sprintf("%.1f GiB", float64(n)/(1<<30))
	case n >= 1<<20:
		return fmt.Sprintf("%d MiB", n>>20)
	case n >= 1<<10:
		return fmt.Sprintf("%d KiB", n>>10)
	}
	return fmt.Sprintf("%d bytes", n)
}

// counted writes a number with its noun, such as "1 file" or "3 files".
func counted(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// spaceFor is the free space that a copy of this much data asks for. The
// copy is compressed, but photos and video don't get smaller, so nothing
// is assumed to.
func spaceFor(bytes int64) int64 { return bytes + bytes/10 + 32<<20 }

// free returns the free space where restore points are kept, or -1 if it
// cannot be told.
func (m *Manager) free() int64 {
	if m.Free != nil {
		return m.Free(m.path(StateDir))
	}
	dir := m.path(StateDir)
	for {
		if _, err := os.Stat(dir); err == nil || dir == "/" || dir == "." {
			break
		}
		dir = filepath.Dir(dir)
	}
	return freeBytes(dir)
}

// dataPlaces says which storage folders of an app belong in a restore
// point, by the values the app runs with. A folder that the recipe says
// can be made again, such as a cache, is left out, and so is one that lies
// inside another. volumes names the storage that is in a Docker volume.
func dataPlaces(recipe *catalogue.Recipe, values map[string]string) (places []pointData, volumes []string) {
	for _, s := range recipe.Storage {
		if s.Backup != nil && !*s.Backup {
			continue
		}
		if s.Folder == "" {
			volumes = append(volumes, s.Label)
			continue
		}
		value, ok := values[s.Name]
		if !ok {
			continue // new in this recipe, so there is nothing yet
		}
		place := filepath.Clean(value)
		if place != "." && !filepath.IsLocal(place) {
			continue
		}
		places = append(places, pointData{Name: s.Name, Label: s.Label, Place: place})
	}
	// The app's whole folder comes first, then what is in it is left out.
	sort.SliceStable(places, func(i, j int) bool { return len(places[i].Place) < len(places[j].Place) })
	var out []pointData
	for _, p := range places {
		within := false
		for _, o := range out {
			if o.Place == "." || p.Place == o.Place || strings.HasPrefix(p.Place, o.Place+"/") {
				within = true
			}
		}
		if !within {
			out = append(out, p)
		}
	}
	return out, volumes
}

// openPlace opens one storage folder through the app's folder, so that a
// link cannot lead anywhere else. It returns nil if the folder is not there.
func (m *Manager) openPlace(folder, place string) (*os.Root, error) {
	root, err := os.OpenRoot(m.path(folder))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	sub, err := root.OpenRoot(place)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return sub, err
}

// measure adds up the files of the storage folders.
func (m *Manager) measure(ctx context.Context, folder string, places []pointData) (bytes int64, files int, err error) {
	for _, p := range places {
		sub, err := m.openPlace(folder, p.Place)
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", p.Label, err)
		}
		if sub == nil {
			continue
		}
		err = fs.WalkDir(sub.FS(), ".", func(_ string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if d.Type().IsRegular() {
				if info, err := d.Info(); err == nil {
					bytes += info.Size()
					files++
				}
			}
			return nil
		})
		sub.Close()
		if err != nil {
			return 0, 0, fmt.Errorf("%s: %w", p.Label, err)
		}
	}
	return bytes, files, nil
}

// checkPoint says in a plan what is saved before an update to a newer
// version, and stops the update if there is no room for it. A change of
// settings alone saves nothing: no newer version touches the data.
func (m *Manager) checkPoint(ctx context.Context, w *work) {
	if w.req.Mode != ops.AppUpdate || w.rec == nil || w.rec.Recipe == w.print {
		return
	}
	// A recipe that was only reworded runs what the app runs now.
	if ran := m.ranFrom(w.rec, w.print); ran != "" && ran == w.runs {
		return
	}
	w.point = true
	kept := readEnv(filepath.Join(m.stateDir(w.recipe.ID), ".env"))
	// The same images can't change the data into something that the
	// current version doesn't read, so there is nothing to copy for.
	values := map[string]string{}
	for _, s := range w.settings {
		values[s.Name] = s.Value
	}
	before := images(readFile(filepath.Join(m.stateDir(w.recipe.ID), "compose.yaml")), kept)
	if after := images(w.compose, values); len(before) > 0 && slices.Equal(before, after) {
		w.check(ops.CheckOK, "The app keeps the version it has: only its recipe's settings change. A restore point of the current settings is saved, and the app's data isn't copied because nothing changes it.")
		return
	}
	places, volumes := dataPlaces(w.recipe, kept)
	for _, label := range volumes {
		w.check(ops.CheckWarn, "%s is in a Docker volume, which restore points don't cover yet. Undoing this update won't bring that data back.", label)
	}
	if w.req.SkipData {
		if len(places) > 0 {
			w.check(ops.CheckWarn, "The app's data won't be copied before the update. If the new version changes its data, undoing the update can't bring the old data back.")
		}
		return
	}
	if len(places) == 0 {
		w.check(ops.CheckOK, "A restore point will be saved before the update: the current version and its settings.")
		return
	}
	bytes, files, err := m.measure(ctx, w.folder, places)
	if err != nil {
		w.check(ops.CheckStop, "Couldn't read the app's data to copy it before the update: %v.", err)
		return
	}
	w.places = places
	where := StateDir
	free := m.free()
	switch {
	case free >= 0 && free < spaceFor(bytes):
		w.check(ops.CheckStop, "There isn't enough free space to copy the app's data before the update. The copy needs about %s in %s, and %s is free. Free up some space or delete an older restore point, or update without the copy.",
			sizeWords(spaceFor(bytes)), where, sizeWords(free))
	case free >= 0:
		w.check(ops.CheckOK, "A restore point will be saved before the update: the current version, its settings and a copy of its data (%s in %s). %s is free in %s.",
			sizeWords(bytes), counted(files, "file"), sizeWords(free), where)
	default:
		w.check(ops.CheckOK, "A restore point will be saved before the update: the current version, its settings and a copy of its data (%s in %s).", sizeWords(bytes), counted(files, "file"))
	}
}

// savePoint saves a restore point of an app. The Compose file and the
// settings are read from files, a folder that only root can reach. With
// data, the app must be stopped: a copy of a database that is being written
// to may not open again.
func (m *Manager) savePoint(ctx context.Context, out io.Writer, recipe *catalogue.Recipe, rec *record, files, reason string, data bool) (*point, error) {
	id := rec.ID
	stamp := m.now().UTC().Format("20060102-150405")
	pointID := stamp
	for n := 2; ; n++ {
		if _, err := os.Lstat(filepath.Join(m.pointsDir(id), pointID)); errors.Is(err, fs.ErrNotExist) {
			break
		}
		if n > 999 {
			return nil, fmt.Errorf("there are too many restore points from this second")
		}
		pointID = fmt.Sprintf("%s-%d", stamp, n)
	}
	dir := filepath.Join(m.pointsDir(id), pointID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.Chmod(m.path(StateDir), 0o700); err != nil {
		return nil, err
	}
	values := readEnv(filepath.Join(files, ".env"))
	p := &point{ID: pointID, App: id, CreatedAt: m.now().Unix(), Reason: reason, Recipe: rec.Recipe, Runs: rec.Runs,
		Images: images(readFile(filepath.Join(files, "compose.yaml")), values), Data: []pointData{}}
	if p.Images == nil {
		p.Images = []string{}
	}
	write := func() error {
		raw, err := json.MarshalIndent(p, "", "  ")
		if err != nil {
			return err
		}
		return writeFile(filepath.Join(dir, "point.json"), raw, 0o600)
	}
	err := func() error {
		if err := write(); err != nil {
			return err
		}
		if err := copyFiles(files, dir, "compose.yaml", ".env"); err != nil {
			return err
		}
		if !data {
			return nil
		}
		places, _ := dataPlaces(recipe, values)
		for _, place := range places {
			sub, err := m.openPlace(rec.Folder, place.Place)
			if err != nil {
				return fmt.Errorf("%s: %w", place.Label, err)
			}
			if sub == nil {
				continue
			}
			place.Archive = place.Name + ".tar.gz"
			var skipped int
			place.Files, place.Bytes, skipped, err = archive(ctx, sub, filepath.Join(dir, place.Archive))
			sub.Close()
			if err != nil {
				return fmt.Errorf("%s: %w", place.Label, err)
			}
			fmt.Fprintf(out, "Copied %s: %s, %s.\n", place.Label, counted(place.Files, "file"), sizeWords(place.Bytes))
			if skipped > 0 {
				fmt.Fprintf(out, "Left out %d sockets, pipes or devices, which apps make again when they start.\n", skipped)
			}
			p.Data = append(p.Data, place)
		}
		p.DataSaved = true
		return nil
	}()
	if err == nil {
		p.Complete = true
		err = write()
	}
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	fmt.Fprintf(out, "Saved restore point %s in %s.\n", pointID, filepath.Join(StateDir, id, "points"))
	return p, nil
}

// archive writes everything in a folder to a compressed file: folders,
// files and links, with their owners, modes and times. Links are saved as
// links and never followed.
func archive(ctx context.Context, root *os.Root, name string) (files int, bytes int64, skipped int, err error) {
	tmp := name + ".new"
	file, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, 0, 0, err
	}
	defer os.Remove(tmp)
	defer file.Close()
	zip, _ := gzip.NewWriterLevel(file, gzip.BestSpeed)
	tw := tar.NewWriter(zip)
	err = fs.WalkDir(root.FS(), ".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		info, err := root.Lstat(path)
		if err != nil {
			return err
		}
		mode := info.Mode()
		link := ""
		switch {
		case mode.IsDir(), mode.IsRegular():
		case mode&fs.ModeSymlink != 0:
			if link, err = root.Readlink(path); err != nil {
				return err
			}
		default:
			skipped++
			return nil
		}
		header, err := tar.FileInfoHeader(info, link)
		if err != nil {
			return err
		}
		header.Name, header.Uname, header.Gname, header.Format = path, "", "", tar.FormatPAX
		if mode.IsDir() {
			header.Name += "/"
		}
		if !mode.IsRegular() {
			return tw.WriteHeader(header)
		}
		source, err := root.Open(path)
		if err != nil {
			return err
		}
		defer source.Close()
		// The file as it was opened is what counts, not what was listed.
		if opened, err := source.Stat(); err != nil || !opened.Mode().IsRegular() {
			skipped++
			return nil
		} else {
			header.Size = opened.Size()
		}
		if err := tw.WriteHeader(header); err != nil {
			return err
		}
		if _, err := io.CopyN(tw, source, header.Size); err != nil {
			return fmt.Errorf("%s changed while it was copied: %w", path, err)
		}
		files++
		bytes += header.Size
		return nil
	})
	for _, end := range []func() error{tw.Close, zip.Close, file.Sync, file.Close} {
		if cerr := end(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		return 0, 0, 0, err
	}
	return files, bytes, skipped, os.Rename(tmp, name)
}

// restoreData puts the data of a restore point back where it was. What
// is in each folder now is deleted first, so callers save it before.
func (m *Manager) restoreData(ctx context.Context, out io.Writer, folder string, p *point) error {
	dir := filepath.Join(m.pointsDir(p.App), p.ID)
	for _, place := range p.Data {
		if place.Place != "." && !filepath.IsLocal(place.Place) || place.Archive != place.Name+".tar.gz" || !valueName(place.Name) {
			return fmt.Errorf("restore point %s can't be read", p.ID)
		}
		root, err := os.OpenRoot(m.path(folder))
		if err != nil {
			return err
		}
		if err := root.MkdirAll(place.Place, 0o755); err != nil && place.Place != "." {
			root.Close()
			return fmt.Errorf("%s: %w", place.Label, err)
		}
		sub, err := root.OpenRoot(place.Place)
		root.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", place.Label, err)
		}
		err = empty(sub)
		if err == nil {
			err = extract(ctx, sub, filepath.Join(dir, place.Archive))
		}
		sub.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", place.Label, err)
		}
		fmt.Fprintf(out, "Restored %s: %s, %s.\n", place.Label, counted(place.Files, "file"), sizeWords(place.Bytes))
	}
	return nil
}

func valueName(name string) bool {
	if name == "" || len(name) > 61 {
		return false
	}
	for _, r := range name {
		if !(r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_') {
			return false
		}
	}
	return true
}

// empty deletes everything in a folder and keeps the folder.
func empty(root *os.Root) error {
	dir, err := root.Open(".")
	if err != nil {
		return err
	}
	names, err := dir.Readdirnames(-1)
	dir.Close()
	if err != nil {
		return err
	}
	for _, name := range names {
		if err := root.RemoveAll(name); err != nil {
			return err
		}
	}
	return nil
}

// extract unpacks a file that archive wrote into a folder. Every name is
// opened through the folder, so nothing in the file can be written
// anywhere else.
func extract(ctx context.Context, root *os.Root, name string) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	zip, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	tr := tar.NewReader(zip)
	asRoot := os.Geteuid() == 0
	var folders []*tar.Header
	for {
		header, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		path := filepath.Clean(header.Name)
		if path != "." && !filepath.IsLocal(path) {
			return fmt.Errorf("%q isn't a name inside the folder", header.Name)
		}
		header.Name = path
		mode := header.FileInfo().Mode()
		switch header.Typeflag {
		case tar.TypeDir:
			if path != "." {
				if err := root.MkdirAll(path, 0o700); err != nil {
					return err
				}
			}
			// Owners, modes and times of folders come last: a folder that
			// its owner can't write to must still be filled.
			folders = append(folders, header)
		case tar.TypeReg:
			target, err := root.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
			if err != nil {
				return err
			}
			_, err = io.Copy(target, tr)
			if cerr := target.Close(); err == nil {
				err = cerr
			}
			if err != nil {
				return err
			}
			if asRoot {
				if err := root.Chown(path, header.Uid, header.Gid); err != nil {
					return err
				}
			}
			if err := root.Chmod(path, mode); err != nil {
				return err
			}
			if err := root.Chtimes(path, header.ModTime, header.ModTime); err != nil {
				return err
			}
		case tar.TypeSymlink:
			if err := root.Symlink(header.Linkname, path); err != nil {
				return err
			}
			if asRoot {
				if err := root.Lchown(path, header.Uid, header.Gid); err != nil {
					return err
				}
			}
		}
	}
	for i := len(folders) - 1; i >= 0; i-- {
		header := folders[i]
		if asRoot {
			if err := root.Chown(header.Name, header.Uid, header.Gid); err != nil {
				return err
			}
		}
		if err := root.Chmod(header.Name, header.FileInfo().Mode()); err != nil {
			return err
		}
		if err := root.Chtimes(header.Name, header.ModTime, header.ModTime); err != nil {
			return err
		}
	}
	return nil
}

// unhurried returns a context for putting things back after a failure.
// A change that ran out of time must still be able to undo itself.
func unhurried(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), 30*time.Minute)
}

// stop stops an app's containers and keeps them. By the project's name
// alone, so no Compose file is read.
func (m *Manager) stop(ctx context.Context, out io.Writer, id string) error {
	return m.Run(ctx, out, append(m.composeArgs(id, "", "", ""), "stop")...)
}

// Undo puts an app back to a restore point: the version, the settings and
// the data it had then. What it has now is saved as a restore point first,
// so that an undo can itself be undone.
func (m *Manager) Undo(ctx context.Context, req ops.AppUndoRequest) (ops.AppProgress, error) {
	steps := []string{"Check", "Stop the app", "Save what it has now", "Restore the earlier data", "Restore the earlier version and settings", "Start the app", "Wait for it to come up"}
	if err := m.begin(req.App, "undo", steps...); err != nil {
		return ops.AppProgress{}, err
	}
	err := m.undo(ctx, req)
	return m.end(), err
}

func (m *Manager) undo(ctx context.Context, req ops.AppUndoRequest) error {
	var (
		recipe *catalogue.Recipe
		rec    *record
		target *point
		name   = req.App
	)
	state := m.stateDir(req.App)
	if err := m.step(0, func(out io.Writer) error {
		var err error
		if recipe, _, _, err = m.recipe(req.App); err != nil {
			return err
		}
		name = recipe.Name
		if rec, err = m.load(req.App); err != nil {
			return err
		}
		if rec == nil || rec.State != ops.AppInstalled && rec.State != ops.AppFailed {
			return fmt.Errorf("%s isn't installed on this host, so there's nothing to undo", name)
		}
		if target = m.loadPoint(req.App, req.Point); target == nil {
			return fmt.Errorf("that restore point of %s no longer exists", name)
		}
		fmt.Fprintf(out, "Going back to %s, as saved on %s.\n", strings.Join(target.Images, ", "), time.Unix(target.CreatedAt, 0).UTC().Format("2 January 2006"))
		if !target.DataSaved {
			fmt.Fprintln(out, "This restore point has no copy of the data. The app's data stays as it is now.")
			return nil
		}
		places, _ := dataPlaces(recipe, readEnv(filepath.Join(state, ".env")))
		bytes, _, err := m.measure(ctx, rec.Folder, places)
		if err != nil {
			return fmt.Errorf("couldn't read the app's data: %w", err)
		}
		if free := m.free(); free >= 0 && free < spaceFor(bytes) {
			return fmt.Errorf("there isn't enough free space to save what %s has now before going back. That needs about %s in %s, and %s is free, so nothing was changed",
				name, sizeWords(spaceFor(bytes)), StateDir, sizeWords(free))
		}
		return nil
	}); err != nil {
		return err
	}
	id := rec.ID

	if err := m.step(1, func(out io.Writer) error { return m.stop(ctx, out, id) }); err != nil {
		return fmt.Errorf("couldn't stop %s, so nothing was changed: %w", name, err)
	}
	// start starts the app from the files that are in place now.
	start := func(ctx context.Context, out io.Writer) error {
		return m.compose(ctx, out, id, rec.Folder, "up", "--detach")
	}
	var now *point
	if err := m.step(2, func(out io.Writer) error {
		var err error
		now, err = m.savePoint(ctx, out, recipe, rec, state, ops.PointUndo, target.DataSaved)
		return err
	}); err != nil {
		ctx, cancel := unhurried(ctx)
		defer cancel()
		index := m.addStep("Start the app as it was")
		if serr := m.step(index, func(out io.Writer) error { return start(ctx, out) }); serr != nil {
			return fmt.Errorf("couldn't save what %s has now, so nothing was changed, but it didn't start again either: %w", name, err)
		}
		return fmt.Errorf("couldn't save what %s has now, so nothing was changed and it's running again: %w", name, err)
	}

	// back puts everything as it was before the undo.
	back := func(cause error) error {
		ctx, cancel := unhurried(ctx)
		defer cancel()
		index := m.addStep("Put back what it had before the undo")
		err := m.step(index, func(out io.Writer) error {
			if now.DataSaved {
				if err := m.restoreData(ctx, out, rec.Folder, now); err != nil {
					return err
				}
			}
			if err := m.usePoint(rec, now); err != nil {
				return err
			}
			return start(ctx, out)
		})
		if err != nil {
			broken := *rec
			broken.State = ops.AppFailed
			broken.Detail = fmt.Sprintf("Undoing the update of %s failed, and what it had before couldn't be put back either. Both are saved as restore points in %s.", name, filepath.Join(StateDir, id, "points"))
			m.save(&broken)
			return fmt.Errorf("%s: %w", broken.Detail, cause)
		}
		return fmt.Errorf("undoing the update of %s failed, and it's running again as it was before the undo: %w", name, cause)
	}
	if target.DataSaved {
		if err := m.step(3, func(out io.Writer) error { return m.restoreData(ctx, out, rec.Folder, target) }); err != nil {
			return back(err)
		}
	} else {
		m.skip(3)
	}
	restored := *rec
	if err := m.step(4, func(out io.Writer) error { return m.usePoint(&restored, target) }); err != nil {
		return back(err)
	}
	if err := m.step(5, func(out io.Writer) error { return start(ctx, out) }); err != nil {
		return back(err)
	}
	m.prune(id)
	values := readEnv(filepath.Join(state, ".env"))
	w := &work{recipe: recipe}
	for name, value := range values {
		w.settings = append(w.settings, catalogue.Setting{Name: name, Value: value})
	}
	if err := m.step(6, func(out io.Writer) error { return m.healthy(ctx, out, w) }); err != nil {
		// The version that was undone is not started again by itself: it is
		// the one the person wanted to get away from.
		return fmt.Errorf("%s is back on %s but isn't working yet. Its containers were left running so you can check their logs. What it had before the undo is saved as a restore point: %w",
			name, strings.Join(target.Images, ", "), err)
	}
	return nil
}

// usePoint makes the Compose file and the settings of a restore point the
// ones the app runs from, and writes down which recipe they came from.
func (m *Manager) usePoint(rec *record, p *point) error {
	state := m.stateDir(rec.ID)
	if err := copyFiles(filepath.Join(m.pointsDir(rec.ID), p.ID), state, "compose.yaml", ".env"); err != nil {
		return err
	}
	if err := m.copyToFolder(rec.Folder, state); err != nil {
		return err
	}
	rec.Recipe, rec.Runs, rec.State, rec.Detail = p.Recipe, p.Runs, ops.AppInstalled, ""
	return m.save(rec)
}

// RemovePoint deletes one restore point of an app.
func (m *Manager) RemovePoint(ctx context.Context, req ops.AppPointRemoveRequest) (ops.AppProgress, error) {
	if m.loadPoint(req.App, req.Point) == nil {
		return ops.AppProgress{}, fmt.Errorf("that restore point no longer exists")
	}
	if err := m.begin(req.App, "point-remove", "Delete the restore point"); err != nil {
		return ops.AppProgress{}, err
	}
	err := m.step(0, func(out io.Writer) error {
		if err := os.RemoveAll(filepath.Join(m.pointsDir(req.App), req.Point)); err != nil {
			return err
		}
		fmt.Fprintf(out, "Deleted restore point %s. The app itself wasn't touched.\n", req.Point)
		return nil
	})
	return m.end(), err
}
