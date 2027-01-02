package demo

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/ibracorp/ibramenu/platform/internal/agent/apps"
	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// box is one made-up container.
type box struct {
	ops.Container
	started, stopped time.Time
	restart          string
	mounts           []ops.Mount
	restarts         int
	socket           bool
	mode             string
}

// docker stands in for the Docker service of one made-up server. It keeps
// its containers in memory, and nothing it is asked reaches a real Docker.
type docker struct {
	mu sync.Mutex
	// root is the folder that stands in for the server's file system.
	root     string
	boxes    []*box
	networks []string
	// outdated holds, for an image, what its registry is said to have now.
	outdated map[string]string
	made     int
	// spare are images that no container uses, left behind by updates.
	spare []ops.Image
	// wait pauses, so that a change takes as long as a person expects.
	wait func(time.Duration)
}

func newDocker(root string, wait func(time.Duration)) *docker {
	return &docker{root: root, outdated: map[string]string{}, wait: wait}
}

func digestOf(parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])
}

// upFor writes how long a container has run, in Docker's own words.
func upFor(d time.Duration) string {
	switch {
	case d < time.Second:
		return "Less than a second"
	case d < time.Minute:
		return fmt.Sprintf("%d seconds", int(d.Seconds()))
	case d < 2*time.Minute:
		return "About a minute"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes", int(d.Minutes()))
	case d < 2*time.Hour:
		return "About an hour"
	case d < 48*time.Hour:
		return fmt.Sprintf("%d hours", int(d.Hours()))
	case d < 14*24*time.Hour:
		return fmt.Sprintf("%d days", int(d.Hours()/24))
	}
	return fmt.Sprintf("%d weeks", int(d.Hours()/24/7))
}

// view returns a container as it is right now. Callers hold d.mu.
func (b *box) view() ops.Container {
	c := b.Container
	c.Restarts = b.restarts
	switch c.State {
	case "running":
		c.Status = "Up " + upFor(time.Since(b.started))
		if c.Health != "" {
			c.Status += " (" + c.Health + ")"
		}
	default:
		c.Status = "Exited (0) " + upFor(time.Since(b.stopped)) + " ago"
		c.Health = ""
	}
	return c
}

func (d *docker) sorted() []*box {
	list := slices.Clone(d.boxes)
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	return list
}

func (d *docker) find(id string) *box {
	for _, b := range d.boxes {
		if strings.HasPrefix(b.ID, id) {
			return b
		}
	}
	return nil
}

// ---- what the app manager asks ----

func (d *docker) appContainers(context.Context) ([]apps.Container, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	list := make([]apps.Container, 0, len(d.boxes))
	for _, b := range d.boxes {
		list = append(list, apps.Container{Name: b.Name, Project: b.Project, Dir: b.ProjectDir, Running: b.State == "running"})
	}
	return list, nil
}

func (d *docker) publishes(port int) bool {
	for _, b := range d.boxes {
		for _, p := range b.Ports {
			if p.Public == port && b.State == "running" {
				return true
			}
		}
	}
	return false
}

func (d *docker) portFree(_ string, port int) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return port != 22 && !d.publishes(port)
}

// answers stands in for asking an app's web page: it answers when a running
// container publishes the port.
func (d *docker) answers(_ context.Context, address string) int {
	at, err := url.Parse(address)
	if err != nil {
		return 0
	}
	port, _ := strconv.Atoi(at.Port())
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.publishes(port) {
		return 200
	}
	return 0
}

var variable = regexp.MustCompile(`\$\{([A-Za-z0-9_]+)(?::?-([^}]*))?\}`)

// readEnv reads the lines NAME=value of a file. A missing file has none.
func readEnv(path string) map[string]string {
	values := map[string]string{}
	raw, _ := os.ReadFile(path)
	for _, line := range strings.Split(string(raw), "\n") {
		name, value, ok := strings.Cut(strings.TrimSpace(line), "=")
		if ok && !strings.HasPrefix(name, "#") {
			values[name] = strings.Trim(value, `"'`)
		}
	}
	return values
}

// project is as much of a Compose file as the stand-in looks at.
type project struct {
	Services map[string]struct {
		Image         string   `yaml:"image"`
		ContainerName string   `yaml:"container_name"`
		Ports         []any    `yaml:"ports"`
		Volumes       []any    `yaml:"volumes"`
		Networks      any      `yaml:"networks"`
		NetworkMode   string   `yaml:"network_mode"`
		Restart       string   `yaml:"restart"`
		Healthcheck   any      `yaml:"healthcheck"`
		Profiles      []string `yaml:"profiles"`
	} `yaml:"services"`
	Networks map[string]struct {
		Name string `yaml:"name"`
	} `yaml:"networks"`
}

func (d *docker) readProject(dir, file, env string) (project, error) {
	var p project
	if file == "" {
		file = filepath.Join(dir, "compose.yaml")
	}
	raw, err := os.ReadFile(file)
	if err != nil {
		return p, fmt.Errorf("no configuration file provided: %w", err)
	}
	// Compose also reads the file .env in the project's folder.
	values := readEnv(filepath.Join(dir, ".env"))
	if env != "" {
		for name, value := range readEnv(env) {
			values[name] = value
		}
	}
	text := variable.ReplaceAllStringFunc(string(raw), func(match string) string {
		parts := variable.FindStringSubmatch(match)
		if value, ok := values[parts[1]]; ok && value != "" {
			return value
		}
		return parts[2]
	})
	if err := yaml.Unmarshal([]byte(text), &p); err != nil {
		return p, fmt.Errorf("the Compose file can't be read: %w", err)
	}
	return p, nil
}

// onServer turns a path in the stand-in folder into the path on the made-up server.
func (d *docker) onServer(path string) string {
	if rest, ok := strings.CutPrefix(path, d.root); ok && (rest == "" || rest[0] == filepath.Separator) {
		if rest == "" {
			return "/"
		}
		return rest
	}
	return path
}

func parsePort(text string) (ops.Port, bool) {
	text, kind, _ := strings.Cut(text, "/")
	if kind == "" {
		kind = "tcp"
	}
	parts := strings.Split(text, ":")
	private, err := strconv.Atoi(parts[len(parts)-1])
	if err != nil {
		return ops.Port{}, false
	}
	port := ops.Port{Private: private, Type: kind}
	if len(parts) >= 2 {
		port.Public, _ = strconv.Atoi(parts[len(parts)-2])
		port.HostIP = "0.0.0.0"
		// An empty address in front, as recipes write it, is every address.
		if len(parts) == 3 && parts[0] != "" {
			port.HostIP = parts[0]
		}
	}
	return port, true
}

// up makes the containers of a project, like "docker compose up --detach".
func (d *docker) up(name, dir, file, env string, out io.Writer, when time.Time) error {
	p, err := d.readProject(dir, file, env)
	if err != nil {
		return err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	services := make([]string, 0, len(p.Services))
	for service := range p.Services {
		services = append(services, service)
	}
	sort.Strings(services)
	files := file
	if files == "" {
		files = filepath.Join(dir, "compose.yaml")
	}
	for _, service := range services {
		s := p.Services[service]
		if len(s.Profiles) > 0 {
			continue
		}
		container := s.ContainerName
		if container == "" {
			container = name + "-" + service + "-1"
		}
		d.boxes = slices.DeleteFunc(d.boxes, func(b *box) bool { return b.Name == container })
		d.made++
		b := &box{started: when, restart: s.Restart, mode: s.NetworkMode}
		b.Container = ops.Container{ID: digestOf(d.root, container, strconv.Itoa(d.made)), Name: container, Image: s.Image,
			ImageID: "sha256:" + digestOf("image", s.Image), State: "running", Created: when.Unix(), Project: name, Service: service,
			ProjectDir: d.onServer(dir), ProjectFiles: d.onServer(files)}
		if s.Healthcheck != nil {
			b.Health = "healthy"
		}
		for _, port := range s.Ports {
			if parsed, ok := parsePort(fmt.Sprint(port)); ok {
				b.Ports = append(b.Ports, parsed)
			}
		}
		for _, volume := range s.Volumes {
			text, ok := volume.(string)
			if !ok {
				continue
			}
			parts := strings.Split(text, ":")
			if len(parts) < 2 {
				continue
			}
			mount := ops.Mount{Type: "bind", Source: parts[0], Destination: parts[1], ReadOnly: len(parts) > 2 && parts[2] == "ro"}
			switch {
			case strings.HasPrefix(mount.Source, "."):
				mount.Source = filepath.Join(d.onServer(dir), mount.Source)
			case !strings.HasPrefix(mount.Source, "/"):
				mount.Type, mount.Source = "volume", name+"_"+mount.Source
			}
			mount.Source = d.onServer(mount.Source)
			if mount.Source == "/var/run/docker.sock" {
				b.socket = true
			}
			b.mounts = append(b.mounts, mount)
		}
		switch {
		case s.NetworkMode == "host":
			b.Networks = []string{"host"}
		default:
			var keys []string
			switch list := s.Networks.(type) {
			case []any:
				for _, key := range list {
					keys = append(keys, fmt.Sprint(key))
				}
			case map[string]any:
				for key := range list {
					keys = append(keys, key)
				}
			}
			if len(keys) == 0 {
				keys = []string{"default"}
			}
			sort.Strings(keys)
			for _, key := range keys {
				network := name + "_" + key
				if named := p.Networks[key].Name; named != "" {
					network = named
				}
				b.Networks = append(b.Networks, network)
				if !slices.Contains(d.networks, network) {
					d.networks = append(d.networks, network)
				}
			}
		}
		d.boxes = append(d.boxes, b)
		fmt.Fprintf(out, " Container %s  Created\n Container %s  Started\n", container, container)
	}
	return nil
}

// run stands in for the docker program, for the commands the app manager uses.
func (d *docker) run(ctx context.Context, out io.Writer, args ...string) error {
	if len(args) >= 2 && args[0] == "network" {
		name := args[len(args)-1]
		d.mu.Lock()
		defer d.mu.Unlock()
		switch args[1] {
		case "inspect":
			if !slices.Contains(d.networks, name) {
				return fmt.Errorf("network %s not found", name)
			}
			fmt.Fprintln(out, name)
			return nil
		case "create":
			if !slices.Contains(d.networks, name) {
				d.networks = append(d.networks, name)
			}
			return nil
		}
	}
	if len(args) == 0 || args[0] != "compose" {
		return fmt.Errorf("the demo's Docker doesn't know: docker %s", strings.Join(args, " "))
	}
	var name, dir, file, env string
	rest := args[1:]
	for len(rest) >= 2 && strings.HasPrefix(rest[0], "--") {
		switch rest[0] {
		case "--project-name":
			name = rest[1]
		case "--project-directory":
			dir = rest[1]
		case "--file":
			file = rest[1]
		case "--env-file":
			env = rest[1]
		}
		rest = rest[2:]
	}
	if len(rest) == 0 {
		return errors.New("the demo's Docker was given no Compose command")
	}
	switch rest[0] {
	case "version":
		fmt.Fprintln(out, composeVersion)
		return nil
	case "pull":
		p, err := d.readProject(dir, file, env)
		if err != nil {
			return err
		}
		for service, s := range p.Services {
			fmt.Fprintf(out, " %s Pulling\n", service)
			d.wait(1500 * time.Millisecond)
			fmt.Fprintf(out, " %s Pulled (%s)\n", service, s.Image)
		}
		return ctx.Err()
	case "up":
		d.wait(time.Second)
		return d.up(name, dir, file, env, out, time.Now())
	case "down":
		d.wait(time.Second)
		d.mu.Lock()
		defer d.mu.Unlock()
		d.boxes = slices.DeleteFunc(d.boxes, func(b *box) bool {
			if b.Project != name {
				return false
			}
			fmt.Fprintf(out, " Container %s  Stopped\n Container %s  Removed\n", b.Name, b.Name)
			return true
		})
		return nil
	case "stop", "start", "restart":
		d.wait(time.Second)
		d.mu.Lock()
		defer d.mu.Unlock()
		for _, b := range d.sorted() {
			if b.Project == name {
				d.act(b, rest[0])
				fmt.Fprintf(out, " Container %s  %s\n", b.Name, strings.ToUpper(actWords[rest[0]][:1])+actWords[rest[0]][1:])
			}
		}
		return nil
	}
	return fmt.Errorf("the demo's Docker doesn't know: docker compose %s", strings.Join(rest, " "))
}

// ---- what IBRAMENU asks about Docker ----

const (
	dockerVersion  = "29.1.3"
	composeVersion = "2.40.3"
)

var actWords = map[string]string{ops.ActStart: "started", ops.ActStop: "stopped", ops.ActRestart: "restarted"}

func (d *docker) act(b *box, action string) {
	now := time.Now()
	switch action {
	case ops.ActStop:
		b.State, b.stopped = "exited", now
	case ops.ActRestart:
		b.restarts++
		fallthrough
	default:
		b.State, b.started = "running", now
	}
}

func (d *docker) imageNames() []string {
	var names []string
	for _, b := range d.boxes {
		if !slices.Contains(names, b.Image) {
			names = append(names, b.Image)
		}
	}
	sort.Strings(names)
	return names
}

func (d *docker) usedBy(match func(*box) bool) []string {
	var names []string
	for _, b := range d.sorted() {
		if match(b) {
			names = append(names, b.Name)
		}
	}
	return names
}

// logLines are what a made-up container is said to have printed.
func logLines(b *box, lines int) string {
	said := []string{
		"Starting " + b.Service + " ...",
		"Configuration loaded from /config",
		"Database is up to date",
		"Listening on port " + strconv.Itoa(firstPort(b)),
		"Startup complete",
		"Health check passed",
		"Scheduled task finished in 412 ms",
		"Health check passed",
	}
	if strings.Contains(b.Image, "postgres") {
		said = []string{
			"PostgreSQL Database directory appears to contain a database; Skipping initialization",
			"LOG:  starting PostgreSQL on x86_64-pc-linux-musl",
			"LOG:  listening on IPv4 address \"0.0.0.0\", port 5432",
			"LOG:  database system was shut down cleanly",
			"LOG:  database system is ready to accept connections",
			"LOG:  checkpoint starting: time",
			"LOG:  checkpoint complete: wrote 44 buffers (0.3%)",
		}
	}
	if lines < len(said) {
		said = said[len(said)-lines:]
	}
	var text strings.Builder
	for i, line := range said {
		at := b.started.Add(time.Duration(i) * 1700 * time.Millisecond)
		if i >= 5 {
			at = time.Now().Add(-time.Duration(len(said)-i) * 7 * time.Minute)
		}
		fmt.Fprintf(&text, "%s %s\n", at.UTC().Format("2006-01-02T15:04:05.000000000Z"), line)
	}
	return text.String()
}

func firstPort(b *box) int {
	for _, p := range b.Ports {
		return p.Private
	}
	return 8080
}

// do answers one operation on Docker.
func (d *docker) do(req ops.Request) ops.Result {
	switch req.Op {
	case ops.DockerInfo, ops.DockerContainers, ops.DockerImages, ops.DockerNetworks, ops.DockerVolumes, ops.DockerImageCheck:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
	}
	if req.Op == ops.DockerImageCheck {
		d.wait(1200 * time.Millisecond) // asking registries takes a moment
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	switch req.Op {
	case ops.DockerInfo:
		facts := ops.DockerFacts{Installed: true, Running: true, Version: dockerVersion, StorageDriver: "overlayfs",
			RootDir: "/var/lib/docker", Compose: composeVersion, Containers: len(d.boxes), Images: len(d.imageNames())}
		for _, b := range d.boxes {
			if b.State == "running" {
				facts.ContainersRunning++
			}
		}
		return done(facts)
	case ops.DockerContainers:
		list := ops.ContainerList{Containers: []ops.Container{}}
		for _, b := range d.sorted() {
			list.Containers = append(list.Containers, b.view())
		}
		return done(list)
	case ops.DockerContainer:
		var p ops.ContainerRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		b := d.find(p.ID)
		if b == nil {
			return failed(errors.New("that container no longer exists"))
		}
		detail := ops.ContainerDetail{Container: b.view(), RestartPolicy: b.restart, Mounts: b.mounts,
			DockerSocket: b.socket, NetworkMode: b.mode, StartedAt: b.started.UTC().Format(time.RFC3339Nano)}
		if b.State != "running" {
			detail.FinishedAt = b.stopped.UTC().Format(time.RFC3339Nano)
		}
		for i, network := range b.Networks {
			attachment := ops.Attachment{Network: network}
			if network != "host" {
				attachment.IP = fmt.Sprintf("172.%d.0.%d", 18+slices.Index(d.networks, network), 2+i+slices.Index(d.boxes, b))
			}
			detail.Attachments = append(detail.Attachments, attachment)
		}
		return done(detail)
	case ops.DockerLogs:
		var p ops.ContainerLogRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		b := d.find(p.ID)
		if b == nil {
			return failed(errors.New("that container no longer exists"))
		}
		return done(ops.ContainerLog{ID: b.ID, Text: logLines(b, p.Lines)})
	case ops.DockerImages:
		list := ops.ImageList{Images: []ops.Image{}}
		for _, name := range d.imageNames() {
			id := digestOf("image", name)
			size, _ := strconv.ParseInt(id[:6], 16, 64)
			created := int64(0)
			for _, b := range d.boxes {
				if b.Image == name {
					created = b.Created - 9*86400
				}
			}
			list.Images = append(list.Images, ops.Image{ID: "sha256:" + id, Tags: []string{name}, Size: 60<<20 + size%(700<<20),
				Created: created, UsedBy: d.usedBy(func(b *box) bool { return b.Image == name })})
		}
		list.Images = append(list.Images, d.spare...)
		return done(list)
	case ops.DockerNetworks:
		list := ops.NetworkList{Networks: []ops.Network{
			{ID: digestOf("network", "bridge"), Name: "bridge", Driver: "bridge", Subnets: []string{"172.17.0.0/16"}},
			{ID: digestOf("network", "host"), Name: "host", Driver: "host", UsedBy: d.usedBy(func(b *box) bool { return b.mode == "host" })},
			{ID: digestOf("network", "none"), Name: "none", Driver: "null"},
		}}
		for i, name := range d.networks {
			list.Networks = append(list.Networks, ops.Network{ID: digestOf("network", name), Name: name, Driver: "bridge",
				Subnets: []string{fmt.Sprintf("172.%d.0.0/16", 18+i)},
				UsedBy:  d.usedBy(func(b *box) bool { return slices.Contains(b.Networks, name) })})
		}
		return done(list)
	case ops.DockerVolumes:
		list := ops.VolumeList{Volumes: []ops.Volume{}}
		seen := map[string]bool{}
		for _, b := range d.sorted() {
			for _, mount := range b.mounts {
				if mount.Type != "volume" || seen[mount.Source] {
					continue
				}
				seen[mount.Source] = true
				name := mount.Source
				list.Volumes = append(list.Volumes, ops.Volume{Name: name, Driver: "local", Mountpoint: "/var/lib/docker/volumes/" + name + "/_data",
					CreatedAt: time.Unix(b.Created, 0).UTC().Format(time.RFC3339),
					UsedBy: d.usedBy(func(other *box) bool {
						return slices.ContainsFunc(other.mounts, func(m ops.Mount) bool { return m.Type == "volume" && m.Source == name })
					})})
			}
		}
		return done(list)
	case ops.DockerImageCheck:
		check := ops.ImageCheck{Images: []ops.ImageState{}}
		for _, name := range d.imageNames() {
			state := ops.ImageState{Image: name, State: "current", Digest: "sha256:" + digestOf("image", name),
				Containers: d.usedBy(func(b *box) bool { return b.Image == name }), Projects: []string{}}
			if digest, ok := d.outdated[name]; ok {
				state.State, state.Digest = "update", digest
			}
			for _, b := range d.sorted() {
				if b.Image == name && b.Project != "" && !slices.Contains(state.Projects, b.Project) {
					state.Projects = append(state.Projects, b.Project)
				}
			}
			check.Images = append(check.Images, state)
		}
		return done(check)
	case ops.DockerContainerAct:
		var p ops.ContainerActRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		b := d.find(p.ID)
		if b == nil {
			return failed(errors.New("that container no longer exists"))
		}
		d.pause(1500 * time.Millisecond)
		d.act(b, p.Action)
		return done(ops.Outcome{Output: b.Name + " was " + actWords[p.Action] + ". " + b.view().Status + ".\n"})
	case ops.DockerProjectAct:
		var p ops.ProjectActRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		var text strings.Builder
		d.pause(2 * time.Second)
		for _, b := range d.sorted() {
			if b.Project == p.Project {
				d.act(b, p.Action)
				fmt.Fprintf(&text, " Container %s  %s\n", b.Name, strings.ToUpper(actWords[p.Action][:1])+actWords[p.Action][1:])
			}
		}
		if text.Len() == 0 {
			return failed(fmt.Errorf("no containers of the project %s are on this server", p.Project))
		}
		return done(ops.Outcome{Output: text.String()})
	case ops.DockerProjectUpdate:
		var p ops.ProjectUpdateRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		for _, image := range p.Images {
			if d.outdated[image.Image] != image.Digest {
				return refused("%s is no longer offered with the approved content, so nothing was updated", image.Image)
			}
		}
		var text strings.Builder
		now := time.Now()
		for _, image := range p.Images {
			fmt.Fprintf(&text, " %s Pulling\n", image.Image)
			d.pause(2 * time.Second)
			fmt.Fprintf(&text, " %s Pulled\n", image.Image)
			delete(d.outdated, image.Image)
			for _, b := range d.sorted() {
				if b.Project == p.Project && b.Image == image.Image {
					b.started, b.Created, b.State = now, now.Unix(), "running"
					fmt.Fprintf(&text, " Container %s  Recreated\n Container %s  Started\n", b.Name, b.Name)
				}
			}
		}
		return done(ops.Outcome{Output: text.String()})
	case ops.DockerImagesRemove:
		var p ops.ImagesRemoveRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		var text strings.Builder
		removed, kept, freed := 0, 0, int64(0)
		for _, id := range p.IDs {
			i := slices.IndexFunc(d.spare, func(image ops.Image) bool { return image.ID == id })
			switch {
			case i < 0:
				fmt.Fprintf(&text, "%s is gone already, or in use now.\n", id[:19])
			case !d.spare[i].Unused():
				kept++
				fmt.Fprintf(&text, "Kept %s: a restore point of %s goes back to it.\n", d.spare[i].Tags[0], d.spare[i].KeptFor)
			default:
				name := id[:19]
				if len(d.spare[i].Tags) > 0 {
					name = d.spare[i].Tags[0]
				}
				removed++
				freed += d.spare[i].Size
				fmt.Fprintf(&text, "Removed %s.\n", name)
				d.spare = slices.Delete(d.spare, i, i+1)
			}
		}
		fmt.Fprintf(&text, "%d removed, %d kept. Images share parts, so up to %.1f GB was freed.\n", removed, kept, float64(freed)/(1<<30))
		return done(ops.Outcome{Output: text.String()})
	}
	return refused("%s is planned and not built yet", req.Op)
}

// pause waits without holding up others who ask meanwhile. Callers hold d.mu.
func (d *docker) pause(length time.Duration) {
	d.mu.Unlock()
	d.wait(length)
	d.mu.Lock()
}
