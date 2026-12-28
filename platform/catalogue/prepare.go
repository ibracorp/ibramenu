package catalogue

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Prepare writes everything an app needs before Docker Compose starts it:
// compose.yaml, the private .env file, the storage folders and the settings
// files. It runs nothing. Files that already exist in storage are kept.
//
// The storage folders are created by the user who runs this. An app that does
// not run as root needs them handed over to PUID and PGID afterwards.
func (r *Recipe) Prepare(dir string, compose []byte, settings []Setting) error {
	env, err := EnvFile(settings)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.yaml"), compose, 0o644); err != nil {
		return err
	}
	// The .env file holds passwords, so only its owner may read it.
	if err := os.WriteFile(filepath.Join(dir, ".env"), []byte(env), 0o600); err != nil {
		return err
	}
	if err := os.Chmod(filepath.Join(dir, ".env"), 0o600); err != nil {
		return err
	}

	folders := map[string]string{}
	for _, s := range r.Storage {
		if s.Folder == "" {
			continue
		}
		place := s.Folder
		for _, setting := range settings {
			if setting.Name == s.Name {
				place = setting.Value
			}
		}
		if !filepath.IsAbs(place) {
			place = filepath.Join(dir, place)
		}
		if err := os.MkdirAll(place, 0o755); err != nil {
			return err
		}
		folders[s.Name] = place
	}
	for _, f := range r.Files {
		target := filepath.Join(folders[f.Storage], filepath.FromSlash(f.Path))
		if _, err := os.Lstat(target); err == nil {
			continue // keep what is there
		} else if !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		content, mode := f.Fill(settings)
		if err := os.WriteFile(target, []byte(content), mode); err != nil {
			return err
		}
	}
	return nil
}

// Fill gives the content of a settings file with ${NAME} replaced by the
// values of the settings, and the rights the file gets: a file that holds a
// password or key is for its owner only.
func (f File) Fill(settings []Setting) (string, os.FileMode) {
	mode := os.FileMode(0o644)
	content := fileReference.ReplaceAllStringFunc(f.Content, func(found string) string {
		match := fileReference.FindStringSubmatch(found)
		if match[1] != "" {
			return found[1:]
		}
		for _, setting := range settings {
			if setting.Name == match[2] {
				if setting.Secret {
					mode = 0o600
				}
				return setting.Value
			}
		}
		return found
	})
	return content, mode
}
