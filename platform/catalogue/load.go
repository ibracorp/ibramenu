package catalogue

import (
	"bytes"
	"embed"
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

var unknownField = regexp.MustCompile(`field (\S+) not found in type \S+`)

//go:embed apps
var embedded embed.FS

// Apps returns the recipes that are built into the program.
func Apps() fs.FS {
	sub, err := fs.Sub(embedded, "apps")
	if err != nil {
		panic(err) // cannot happen: the folder is embedded above
	}
	return sub
}

// Load reads and checks the recipe in one folder of apps. The recipe is nil
// if app.yaml cannot be read at all.
func Load(apps fs.FS, folder string) (*Recipe, []Problem) {
	appFile := path.Join(folder, "app.yaml")
	composeFile := path.Join(folder, "compose.yaml")

	var problems []Problem
	names, err := fs.ReadDir(apps, folder)
	if err != nil {
		return nil, []Problem{{File: folder, Message: "cannot be read: " + err.Error()}}
	}
	for _, entry := range names {
		if name := entry.Name(); name != "app.yaml" && name != "compose.yaml" && name != "README.md" {
			problems = append(problems, Problem{File: path.Join(folder, name), Message: "a recipe holds only app.yaml, compose.yaml and an optional README.md. Scripts and other files are not allowed"})
		}
	}

	data, err := fs.ReadFile(apps, appFile)
	if err != nil {
		return nil, append(problems, Problem{File: appFile, Message: "is missing"})
	}
	recipe := &Recipe{}
	decoder := yaml.NewDecoder(bytes.NewReader(data))
	decoder.KnownFields(true)
	if err := decoder.Decode(recipe); err != nil {
		message := strings.TrimPrefix(err.Error(), "yaml: ")
		message = strings.ReplaceAll(message, "unmarshal errors:\n  ", "")
		message = unknownField.ReplaceAllString(message, `"$1" is not a known setting`)
		return nil, append(problems, Problem{File: appFile, Message: message})
	}
	problems = append(problems, checkApp(recipe, path.Base(folder), appFile)...)

	compose, err := fs.ReadFile(apps, composeFile)
	if err != nil {
		return recipe, append(problems, Problem{File: composeFile, Message: "is missing"})
	}
	return recipe, append(problems, checkCompose(recipe, compose, composeFile)...)
}

// LoadAll reads and checks every recipe, and checks them against each other.
func LoadAll(apps fs.FS) ([]*Recipe, []Problem) {
	entries, err := fs.ReadDir(apps, ".")
	if err != nil {
		return nil, []Problem{{File: ".", Message: "cannot be read: " + err.Error()}}
	}
	var recipes []*Recipe
	var problems []Problem
	for _, entry := range entries {
		if !entry.IsDir() {
			problems = append(problems, Problem{File: entry.Name(), Message: "only recipe folders belong here"})
			continue
		}
		recipe, found := Load(apps, entry.Name())
		problems = append(problems, found...)
		if recipe != nil {
			recipes = append(recipes, recipe)
		}
	}
	sort.Slice(recipes, func(i, j int) bool { return recipes[i].ID < recipes[j].ID })

	ids := map[string]bool{}
	for _, r := range recipes {
		ids[r.ID] = true
	}
	// Apps that say they cannot be installed together may share a default port.
	exclusive := map[string]bool{}
	for _, r := range recipes {
		for _, other := range r.Conflicts {
			exclusive[r.ID+" "+other], exclusive[other+" "+r.ID] = true, true
		}
	}
	ports := map[string]string{}
	for _, r := range recipes {
		file := path.Join(r.ID, "app.yaml")
		for _, other := range r.Conflicts {
			if !ids[other] || other == r.ID {
				problems = append(problems, Problem{File: file, Field: "conflicts", Message: fmt.Sprintf("%q is not another app in the catalogue", other)})
			}
		}
		for _, needed := range r.Requires.Apps {
			if !ids[needed] || needed == r.ID {
				problems = append(problems, Problem{File: file, Field: "requires.apps", Message: fmt.Sprintf("%q is not another app in the catalogue", needed)})
			}
		}
		// Two apps with the same port could not both be installed with their defaults.
		for _, in := range r.Inputs {
			if in.Type != "port" || in.Default == nil {
				continue
			}
			other := ports[*in.Default]
			if other == "" {
				ports[*in.Default] = r.ID
			} else if !exclusive[r.ID+" "+other] {
				problems = append(problems, Problem{File: file, Field: "inputs." + in.Name, Message: fmt.Sprintf("port %s is already the default of %s. Pick a free one, or list %s under conflicts if the two can never be installed together", *in.Default, other, other)})
			}
		}
	}
	return recipes, problems
}
