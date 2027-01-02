// Package catalogue reads and checks app recipes.
//
// A recipe is a folder with two files: app.yaml describes the app, and
// compose.yaml is a standard Docker Compose file. Recipes hold no scripts.
// The format is explained in README.md, next to this file.
package catalogue

import (
	"fmt"
	"regexp"

	"go.yaml.in/yaml/v3"
)

// FormatVersion is the value of "recipe:" that this code understands.
const FormatVersion = 1

// Recipe is the content of one app.yaml.
type Recipe struct {
	Format        int      `yaml:"recipe"`
	ID            string   `yaml:"id"`
	Name          string   `yaml:"name"`
	Summary       string   `yaml:"summary"`
	Description   string   `yaml:"description"`
	Category      string   `yaml:"category"`
	Website       string   `yaml:"website"`
	Maintainers   []string `yaml:"maintainers"`
	Credits       []string `yaml:"credits"`
	Architectures []string `yaml:"architectures"`
	Requires      Requires `yaml:"requires"`
	Conflicts     []string `yaml:"conflicts"`
	Inputs        Inputs   `yaml:"inputs"`
	Secrets       Secrets  `yaml:"secrets"`
	Storage       Storages `yaml:"storage"`
	Files         []File   `yaml:"files"`
	Web           *Web     `yaml:"web"`
	Health        *Health  `yaml:"health"`
	Access        []Access `yaml:"access"`
	FirstRun      FirstRun `yaml:"first_run"`
	Upgrade       Upgrade  `yaml:"upgrade"`
	Legacy        *Legacy  `yaml:"legacy"`
}

// Requires says what the app needs before it can be installed.
type Requires struct {
	MemoryMB int      `yaml:"memory_mb"`
	Apps     []string `yaml:"apps"`
	// Accounts lists what the person must have outside their own server, such
	// as a domain name. Such an app cannot be started in an automatic test.
	Accounts []string `yaml:"accounts"`
}

// Input is a setting the person installing the app can change.
type Input struct {
	Name     string   `yaml:"-"`
	Type     string   `yaml:"type"`
	Label    string   `yaml:"label"`
	Help     string   `yaml:"help"`
	Default  *string  `yaml:"default"`
	Choices  []string `yaml:"choices"`
	Advanced bool     `yaml:"advanced"`
}

// Secret is a password or key that IBRAMENU creates once and then keeps.
type Secret struct {
	Name       string `yaml:"-"`
	Label      string `yaml:"label"`
	Length     int    `yaml:"length"`
	Characters string `yaml:"characters"`
}

// Storage is a place where the app keeps data: a folder or a Docker volume.
type Storage struct {
	Name   string `yaml:"-"`
	Label  string `yaml:"label"`
	Folder string `yaml:"folder"`
	Volume string `yaml:"volume"`
	Backup *bool  `yaml:"backup"`
}

// File is a settings file that IBRAMENU writes into a storage folder when the
// app is installed. ${NAME} in the content is replaced by the value of an
// input, a secret or one of IBRAMENU's own values; everything else is written
// as it stands. A file that already exists is left alone, so that nobody's
// changes are lost.
type File struct {
	Storage string `yaml:"storage"`
	Path    string `yaml:"path"`
	Content string `yaml:"content"`
}

// Web is the address to open once the app runs.
type Web struct {
	Port string `yaml:"port"`
	Path string `yaml:"path"`
}

// Health is how IBRAMENU finds out that the app works: either an address that
// answers, or, for an app without one, that its containers keep running.
type Health struct {
	Running      bool   `yaml:"running"`
	Port         string `yaml:"port"`
	Path         string `yaml:"path"`
	StartSeconds int    `yaml:"start_seconds"`
}

// Access is something the app may do beyond a normal container.
type Access struct {
	Type   string `yaml:"type"`
	Value  string `yaml:"value"`
	Reason string `yaml:"reason"`
}

// FirstRun says what the app is like straight after it is installed.
type FirstRun struct {
	// Start is what someone who reaches the new app finds, before its owner
	// has set it up: one of Starts. An app that opens a port must say it.
	Start string `yaml:"start"`
	// Notes are the first steps, in a sentence or two. Without them, people
	// are told what Start means in general words.
	Notes string `yaml:"notes"`
}

// Upgrade says how to move the app to a newer recipe.
type Upgrade struct {
	BackupFirst *bool `yaml:"backup_first"`
	// Notes are shown before an update. They are about moving to a newer
	// version only: what to do after installing belongs under first_run.
	Notes string `yaml:"notes"`
	// Manual is true for an app whose updates a person must start, because
	// there is something to read or to do first. A schedule leaves it alone.
	Manual bool `yaml:"manual"`
}

// Legacy says how IBRAMENU 2.x installed the app, so that an existing install
// can be taken over with its data left where it is.
type Legacy struct {
	Folder  string                 `yaml:"folder"`
	Storage map[string]string      `yaml:"storage"`
	Values  map[string]LegacyValue `yaml:"values"`
	Notes   string                 `yaml:"notes"`
}

// LegacyValue says where a value of an existing 2.x install is found.
type LegacyValue struct {
	Env        string `yaml:"env"`         // a name in the old .env file
	ComposeEnv string `yaml:"compose_env"` // a name under "environment" in the old compose.yaml
	ImageTag   string `yaml:"image_tag"`   // the version of a service's image in the old compose.yaml
}

// Inputs, Secrets and Storages keep the order in which app.yaml lists them.
type (
	Inputs   []Input
	Secrets  []Secret
	Storages []Storage
)

var variableName = regexp.MustCompile(`^[A-Z][A-Z0-9_]*$`)

// entries walks a YAML mapping of name to settings, in the order written, and
// refuses settings that are not in allowed.
func entries(node *yaml.Node, allowed []string, each func(name string, value *yaml.Node) error) error {
	if node.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: expected a list of names, each with its settings", node.Line)
	}
	seen := map[string]bool{}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, value := node.Content[i], node.Content[i+1]
		if seen[key.Value] {
			return fmt.Errorf("line %d: %s is listed twice", key.Line, key.Value)
		}
		seen[key.Value] = true
		if value.Kind != yaml.MappingNode {
			return fmt.Errorf("line %d: %s needs settings below it", key.Line, key.Value)
		}
		for j := 0; j+1 < len(value.Content); j += 2 {
			setting := value.Content[j]
			if !contains(allowed, setting.Value) {
				return fmt.Errorf("line %d: unknown setting %q for %s", setting.Line, setting.Value, key.Value)
			}
		}
		if err := each(key.Value, value); err != nil {
			return fmt.Errorf("line %d: %s: %w", key.Line, key.Value, err)
		}
	}
	return nil
}

func (list *Inputs) UnmarshalYAML(node *yaml.Node) error {
	return entries(node, []string{"type", "label", "help", "default", "choices", "advanced"}, func(name string, value *yaml.Node) error {
		item := Input{Name: name}
		if err := value.Decode(&item); err != nil {
			return err
		}
		*list = append(*list, item)
		return nil
	})
}

func (list *Secrets) UnmarshalYAML(node *yaml.Node) error {
	return entries(node, []string{"label", "length", "characters"}, func(name string, value *yaml.Node) error {
		item := Secret{Name: name}
		if err := value.Decode(&item); err != nil {
			return err
		}
		*list = append(*list, item)
		return nil
	})
}

func (list *Storages) UnmarshalYAML(node *yaml.Node) error {
	return entries(node, []string{"label", "folder", "volume", "backup"}, func(name string, value *yaml.Node) error {
		item := Storage{Name: name}
		if err := value.Decode(&item); err != nil {
			return err
		}
		*list = append(*list, item)
		return nil
	})
}

func (r *Recipe) input(name string) *Input {
	for i := range r.Inputs {
		if r.Inputs[i].Name == name {
			return &r.Inputs[i]
		}
	}
	return nil
}

// Publishes reports whether the app can be reached from outside its own
// containers: compose.yaml publishes a port, or the app uses the server's
// network directly.
func (r *Recipe) Publishes(compose []byte) bool {
	if r.usesHostNetwork() {
		return true
	}
	return PublishesPorts(compose)
}

// PublishesPorts reports whether a Compose file publishes a port, which is
// what the address an app listens on applies to.
func PublishesPorts(compose []byte) bool {
	var file struct {
		Services map[string]struct {
			Ports []any `yaml:"ports"`
		} `yaml:"services"`
	}
	if yaml.Unmarshal(compose, &file) != nil {
		return false
	}
	for _, service := range file.Services {
		if len(service.Ports) > 0 {
			return true
		}
	}
	return false
}

// usesHostNetwork reports whether the recipe declares that the app uses the
// server's network directly. Such an app publishes no ports.
func (r *Recipe) usesHostNetwork() bool {
	for _, a := range r.Access {
		if a.Type == "host-network" {
			return true
		}
	}
	return false
}

// PortValue returns the port that web or health names: the value of an input,
// or the number itself for an app on the server's network.
func (r *Recipe) PortValue(port string, settings []Setting) string {
	for _, s := range settings {
		if s.Name == port {
			return s.Value
		}
	}
	return port
}

func contains(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
