package hostexec

// Docker, through the local socket of the host's own Docker service.
//
// Only this half of the agent, which runs as root and never uses the
// network, opens the socket. Nothing that IBRAMENU sends becomes part of an
// address on it except a container ID that has passed ops.ValidContainerID,
// and names that the Docker service gave out itself. What comes back is
// copied field by field into the answers defined in package ops, so that an
// answer holds nothing but what is chosen there. A container's environment
// and command are never read out.

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// DockerSocket is where the Docker service listens on a host.
const DockerSocket = "/var/run/docker.sock"

// Labels that Docker Compose puts on the containers it makes.
const (
	labelProject = "com.docker.compose.project"
	labelService = "com.docker.compose.service"
	labelDir     = "com.docker.compose.project.working_dir"
	labelFiles   = "com.docker.compose.project.config_files"
	labelEnv     = "com.docker.compose.project.environment_file"
)

// maxAnswer is the most that an answer to IBRAMENU may weigh, in bytes.
// IBRAMENU takes no more than 1 MiB from an agent.
const maxAnswer = 900 << 10

var errNoDocker = errors.New("Docker isn't installed on this host, or it isn't using the socket " + DockerSocket)

// dockerError is what the Docker service said when it refused something.
type dockerError struct {
	Status  int
	Message string
}

func (e dockerError) Error() string { return "Docker said: " + e.Message }

func (e *Executor) dockerSocket() string {
	if e.DockerSocket != "" {
		return e.DockerSocket
	}
	return DockerSocket
}

func (e *Executor) dockerClient() *http.Client {
	e.dockerOnce.Do(func() {
		socket := e.dockerSocket()
		e.dockerHTTP = &http.Client{Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{Timeout: 5 * time.Second}).DialContext(ctx, "unix", socket)
			},
			// A socket on this host: no proxy, whatever the environment says.
			Proxy:               nil,
			MaxIdleConns:        4,
			IdleConnTimeout:     30 * time.Second,
			DisableCompression:  true,
			MaxIdleConnsPerHost: 4,
		}}
	})
	return e.dockerHTTP
}

// dockerCall sends one request to the Docker service and returns the body
// of a successful answer. The caller closes it.
func (e *Executor) dockerCall(ctx context.Context, method, path string, query url.Values) (*http.Response, error) {
	if _, err := os.Stat(e.dockerSocket()); errors.Is(err, os.ErrNotExist) {
		return nil, errNoDocker
	}
	// No version in the address: the service then speaks its newest one.
	address := "http://docker" + path
	if len(query) > 0 {
		address += "?" + query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, address, nil)
	if err != nil {
		return nil, err
	}
	resp, err := e.dockerClient().Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, errors.New("the Docker service did not answer in time")
		}
		return nil, errors.New("the Docker service does not answer on " + e.dockerSocket())
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var said struct{ Message string }
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16<<10))
		if json.Unmarshal(raw, &said) != nil || said.Message == "" {
			said.Message = resp.Status
		}
		return nil, dockerError{Status: resp.StatusCode, Message: short(said.Message, 400)}
	}
	return resp, nil
}

// dockerGet reads a JSON answer of the Docker service.
func (e *Executor) dockerGet(ctx context.Context, path string, query url.Values, into any) error {
	resp, err := e.dockerCall(ctx, http.MethodGet, path, query)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	if err != nil {
		return errors.New("the answer of the Docker service broke off")
	}
	if err := json.Unmarshal(raw, into); err != nil {
		return errors.New("the answer of the Docker service could not be read")
	}
	return nil
}

// short cuts text to at most max bytes, at a character.
func short(text string, max int) string {
	text = strings.ToValidUTF8(text, "\uFFFD")
	if len(text) > max {
		text = strings.ToValidUTF8(text[:max], "")
	}
	return text
}

// fit shortens a list until its answer is small enough to send. It returns
// whether it had to.
func fit[T any](list []T, answer func([]T) any) ([]T, bool) {
	cut := false
	for len(list) > 0 {
		raw, err := json.Marshal(answer(list))
		if err == nil && len(raw) <= maxAnswer {
			break
		}
		list, cut = list[:len(list)/2], true
	}
	return list, cut
}

// docker carries out the operations of the Docker area.
func (e *Executor) docker(ctx context.Context, req ops.Request) ops.Result {
	switch req.Op {
	case ops.DockerInfo, ops.DockerContainers, ops.DockerImages, ops.DockerNetworks, ops.DockerVolumes, ops.DockerImageCheck:
		if err := ops.NoParams(req.Params); err != nil {
			return invalid(err)
		}
	}
	var (
		data any
		err  error
	)
	switch req.Op {
	case ops.DockerInfo:
		data = e.dockerInfo(ctx)
	case ops.DockerContainers:
		data, err = e.dockerContainers(ctx)
	case ops.DockerImages:
		data, err = e.dockerImages(ctx)
	case ops.DockerNetworks:
		data, err = e.dockerNetworks(ctx)
	case ops.DockerVolumes:
		data, err = e.dockerVolumes(ctx)
	case ops.DockerImageCheck:
		data, err = e.dockerImageCheck(ctx)
	case ops.DockerContainer:
		var p ops.ContainerRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		data, err = e.dockerContainer(ctx, p.ID)
	case ops.DockerLogs:
		var p ops.ContainerLogRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		data, err = e.dockerLogs(ctx, p)
	case ops.DockerContainerAct:
		var p ops.ContainerActRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.dockerContainerAct(ctx, p)
	case ops.DockerProjectAct:
		var p ops.ProjectActRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.dockerProjectAct(ctx, p)
	case ops.DockerProjectUpdate:
		var p ops.ProjectUpdateRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.dockerProjectUpdate(ctx, p)
	case ops.DockerImagesRemove:
		var p ops.ImagesRemoveRequest
		if err := ops.Decode(req.Params, &p); err != nil {
			return invalid(err)
		}
		return e.dockerImagesRemove(ctx, p)
	default:
		return refused("%s is planned and not built yet", req.Op)
	}
	if err != nil {
		return failed(err)
	}
	return done(data)
}

// ---- reading ----

func (e *Executor) dockerInfo(ctx context.Context) ops.DockerFacts {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var info struct {
		ServerVersion     string
		Driver            string
		DockerRootDir     string
		Containers        int
		ContainersRunning int
		Images            int
	}
	err := e.dockerGet(ctx, "/info", nil, &info)
	if errors.Is(err, errNoDocker) {
		return ops.DockerFacts{}
	}
	if err != nil {
		return ops.DockerFacts{Installed: true}
	}
	facts := ops.DockerFacts{
		Installed: true, Running: true, Version: short(info.ServerVersion, 60), StorageDriver: short(info.Driver, 60),
		RootDir: short(info.DockerRootDir, 300), Containers: info.Containers, ContainersRunning: info.ContainersRunning, Images: info.Images,
	}
	// Prints only the version, such as "2.29.7". It fails without the plugin.
	if out, err := e.Run(ctx, "docker", "compose", "version", "--short"); err == nil {
		if version := strings.TrimSpace(string(out)); len(version) <= 40 && !strings.ContainsAny(version, " \n") {
			facts.Compose = version
		}
	}
	return facts
}

// rawContainer is one entry of the Docker service's list of containers.
type rawContainer struct {
	ID      string `json:"Id"`
	Names   []string
	Image   string
	ImageID string
	Created int64
	State   string
	Status  string
	Labels  map[string]string
	Ports   []struct {
		IP          string
		PrivatePort int
		PublicPort  int
		Type        string
	}
	Health *struct{ Status string }
	Mounts []struct {
		Type string
		Name string
	}
	NetworkSettings struct {
		Networks map[string]json.RawMessage
	}
}

func (c rawContainer) name() string {
	if len(c.Names) == 0 {
		return short(c.ID, 12)
	}
	return short(strings.TrimPrefix(c.Names[0], "/"), 200)
}

// health reads a container's health from the list. Older Docker services
// only say it in the words of the status.
func (c rawContainer) health() string {
	if c.Health != nil {
		switch c.Health.Status {
		case "healthy", "unhealthy", "starting":
			return c.Health.Status
		case "none", "":
			return ""
		}
	}
	switch {
	case strings.HasSuffix(c.Status, "(healthy)"):
		return "healthy"
	case strings.HasSuffix(c.Status, "(unhealthy)"):
		return "unhealthy"
	case strings.HasSuffix(c.Status, "(health: starting)"):
		return "starting"
	}
	return ""
}

const maxPorts = 30 // ports that are listed for one container

func (c rawContainer) summary() ops.Container {
	out := ops.Container{
		ID: c.ID, Name: c.name(), Image: short(c.Image, 300), ImageID: short(c.ImageID, 80),
		State: short(c.State, 20), Status: short(c.Status, 100), Health: c.health(), Created: c.Created,
		Project: short(c.Labels[labelProject], 100), Service: short(c.Labels[labelService], 100),
		ProjectDir: short(c.Labels[labelDir], 400), ProjectFiles: short(c.Labels[labelFiles], 1000),
	}
	seen := map[ops.Port]bool{}
	for _, p := range c.Ports {
		port := ops.Port{HostIP: short(p.IP, 50), Public: p.PublicPort, Private: p.PrivatePort, Type: short(p.Type, 10)}
		if !seen[port] && len(out.Ports) < maxPorts {
			seen[port] = true
			out.Ports = append(out.Ports, port)
		}
	}
	for name := range c.NetworkSettings.Networks {
		if len(out.Networks) < 20 {
			out.Networks = append(out.Networks, short(name, 100))
		}
	}
	slices.Sort(out.Networks)
	return out
}

// rawContainers asks the Docker service for every container, running or not.
func (e *Executor) rawContainers(ctx context.Context) ([]rawContainer, error) {
	var list []rawContainer
	if err := e.dockerGet(ctx, "/containers/json", url.Values{"all": {"1"}}, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func (e *Executor) dockerContainers(ctx context.Context) (ops.ContainerList, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := e.rawContainers(ctx)
	if err != nil {
		return ops.ContainerList{}, err
	}
	answer := ops.ContainerList{Containers: []ops.Container{}}
	for _, c := range raw {
		if !ops.ValidContainerID(c.ID) {
			continue
		}
		if len(answer.Containers) == ops.MaxContainers {
			answer.Cut = true
			break
		}
		summary := c.summary()
		// The list itself has no restart count, and a container that keeps
		// failing is "running" at most looks.
		var detail struct{ RestartCount int }
		if e.dockerGet(ctx, "/containers/"+c.ID+"/json", nil, &detail) == nil {
			summary.Restarts = detail.RestartCount
		}
		answer.Containers = append(answer.Containers, summary)
	}
	var cut bool
	answer.Containers, cut = fit(answer.Containers, func(l []ops.Container) any { return ops.ContainerList{Containers: l, Cut: true} })
	answer.Cut = answer.Cut || cut
	return answer, nil
}

// rawDetail is what the Docker service says about one container. The
// environment and the command are not read.
type rawDetail struct {
	ID           string `json:"Id"`
	Name         string
	Created      string
	Image        string // the ID of the image
	RestartCount int
	State        struct {
		Status     string
		ExitCode   int
		Error      string
		OOMKilled  bool
		StartedAt  string
		FinishedAt string
		Health     *struct {
			Status        string
			FailingStreak int
			Log           []struct{ Output string }
		}
	}
	Config struct {
		Image  string
		Tty    bool
		Labels map[string]string
	}
	HostConfig struct {
		Privileged    bool
		NetworkMode   string
		RestartPolicy struct{ Name string }
	}
	Mounts []struct {
		Type        string
		Name        string
		Source      string
		Destination string
		RW          bool
	}
	NetworkSettings struct {
		Ports map[string][]struct {
			HostIP   string `json:"HostIp"`
			HostPort string
		}
		Networks map[string]struct{ IPAddress string }
	}
}

func (e *Executor) inspect(ctx context.Context, id string) (rawDetail, error) {
	var raw rawDetail
	err := e.dockerGet(ctx, "/containers/"+id+"/json", nil, &raw)
	return raw, err
}

// noTime is how Docker writes a time that never came.
const noTime = "0001-01-01T00:00:00Z"

func (e *Executor) dockerContainer(ctx context.Context, id string) (ops.ContainerDetail, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	raw, err := e.inspect(ctx, id)
	if err != nil {
		return ops.ContainerDetail{}, err
	}
	d := ops.ContainerDetail{
		Container: ops.Container{
			ID: raw.ID, Name: short(strings.TrimPrefix(raw.Name, "/"), 200), Image: short(raw.Config.Image, 300), ImageID: short(raw.Image, 80),
			State: short(raw.State.Status, 20), Status: short(raw.State.Status, 20),
			Project: short(raw.Config.Labels[labelProject], 100), Service: short(raw.Config.Labels[labelService], 100),
			ProjectDir: short(raw.Config.Labels[labelDir], 400), ProjectFiles: short(raw.Config.Labels[labelFiles], 1000),
			Restarts: raw.RestartCount,
		},
		ExitCode: raw.State.ExitCode, Error: short(raw.State.Error, 600), OOMKilled: raw.State.OOMKilled,
		RestartPolicy: short(raw.HostConfig.RestartPolicy.Name, 30),
		Privileged:    raw.HostConfig.Privileged, NetworkMode: short(raw.HostConfig.NetworkMode, 100),
	}
	if created, err := time.Parse(time.RFC3339Nano, raw.Created); err == nil {
		d.Created = created.Unix()
	}
	if raw.State.StartedAt != noTime {
		d.StartedAt = short(raw.State.StartedAt, 40)
	}
	if raw.State.FinishedAt != noTime {
		d.FinishedAt = short(raw.State.FinishedAt, 40)
	}
	if h := raw.State.Health; h != nil && h.Status != "none" {
		d.Health, d.FailingChecks = short(h.Status, 20), h.FailingStreak
		if len(h.Log) > 0 {
			d.HealthOutput = short(strings.TrimSpace(h.Log[len(h.Log)-1].Output), 1000)
		}
	}
	for _, m := range raw.Mounts {
		if len(d.Mounts) == 100 {
			break
		}
		source := m.Source
		if m.Type == "volume" && m.Name != "" {
			source = m.Name
		}
		d.Mounts = append(d.Mounts, ops.Mount{Type: short(m.Type, 20), Source: short(source, 400), Destination: short(m.Destination, 400), ReadOnly: !m.RW})
		// With the socket, a container can do on the host whatever Docker can.
		if base := filepath.Base(m.Source); base == "docker.sock" || base == "containerd.sock" {
			d.DockerSocket = true
		}
	}
	for name, n := range raw.NetworkSettings.Networks {
		if len(d.Attachments) < 20 {
			d.Attachments = append(d.Attachments, ops.Attachment{Network: short(name, 100), IP: short(n.IPAddress, 50)})
			d.Networks = append(d.Networks, short(name, 100))
		}
	}
	slices.SortFunc(d.Attachments, func(a, b ops.Attachment) int { return strings.Compare(a.Network, b.Network) })
	slices.Sort(d.Networks)
	for spec, bindings := range raw.NetworkSettings.Ports {
		number, kind, _ := strings.Cut(spec, "/")
		private, err := strconv.Atoi(number)
		if err != nil {
			continue
		}
		if len(bindings) == 0 {
			bindings = append(bindings, struct {
				HostIP   string `json:"HostIp"`
				HostPort string
			}{})
		}
		for _, b := range bindings {
			if len(d.Ports) == maxPorts {
				break
			}
			public, _ := strconv.Atoi(b.HostPort)
			d.Ports = append(d.Ports, ops.Port{HostIP: short(b.HostIP, 50), Public: public, Private: private, Type: short(kind, 10)})
		}
	}
	slices.SortFunc(d.Ports, func(a, b ops.Port) int {
		if a.Private != b.Private {
			return a.Private - b.Private
		}
		return strings.Compare(a.HostIP+a.Type, b.HostIP+b.Type)
	})
	return d, nil
}

// tail keeps the end of what is written to it.
type tail struct {
	buf bytes.Buffer
	max int
	cut bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf.Write(p)
	if t.buf.Len() > 2*t.max {
		t.buf.Next(t.buf.Len() - t.max)
		t.cut = true
	}
	return len(p), nil
}

// text returns the kept end, from the start of a line if anything was cut.
func (t *tail) text() (string, bool) {
	out := t.buf.Bytes()
	if len(out) > t.max {
		out, t.cut = out[len(out)-t.max:], true
	}
	if t.cut {
		if i := bytes.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return strings.ToValidUTF8(string(out), "\uFFFD"), t.cut
}

// demux copies a container's log out of the frames that Docker sends it in:
// eight bytes that say which output it is and how long, then the text.
func demux(to io.Writer, from io.Reader) error {
	r := bufio.NewReader(from)
	var head [8]byte
	for {
		if _, err := io.ReadFull(r, head[:]); err != nil {
			if err == io.EOF {
				return nil
			}
			return err
		}
		if head[0] > 2 || head[1] != 0 || head[2] != 0 || head[3] != 0 {
			return errors.New("the log is not in the form that Docker sends")
		}
		if _, err := io.CopyN(to, r, int64(binary.BigEndian.Uint32(head[4:]))); err != nil {
			return err
		}
	}
}

func (e *Executor) dockerLogs(ctx context.Context, p ops.ContainerLogRequest) (ops.ContainerLog, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	// A container with a terminal sends its log as plain text, without frames.
	raw, err := e.inspect(ctx, p.ID)
	if err != nil {
		return ops.ContainerLog{}, err
	}
	resp, err := e.dockerCall(ctx, http.MethodGet, "/containers/"+p.ID+"/logs",
		url.Values{"stdout": {"1"}, "stderr": {"1"}, "timestamps": {"1"}, "tail": {strconv.Itoa(p.Lines)}})
	if err != nil {
		var said dockerError
		if errors.As(err, &said) && said.Status == http.StatusNotImplemented {
			return ops.ContainerLog{}, errors.New("this container's log is not kept by Docker, so it cannot be read here: " + said.Message)
		}
		return ops.ContainerLog{}, err
	}
	defer resp.Body.Close()
	kept := &tail{max: maxLog}
	if raw.Config.Tty {
		_, err = io.Copy(kept, resp.Body)
	} else {
		err = demux(kept, resp.Body)
	}
	if err != nil {
		return ops.ContainerLog{}, errors.New("the log broke off while it was read")
	}
	log := ops.ContainerLog{ID: p.ID}
	log.Text, log.Cut = kept.text()
	return log, nil
}

// usedBy returns, for each key that pick finds on a container, the names of
// the containers it was found on.
func usedBy(containers []rawContainer, pick func(rawContainer) []string) map[string][]string {
	used := map[string][]string{}
	for _, c := range containers {
		for _, key := range pick(c) {
			if len(used[key]) < 50 && !slices.Contains(used[key], c.name()) {
				used[key] = append(used[key], c.name())
			}
		}
	}
	for _, names := range used {
		slices.Sort(names)
	}
	return used
}

// plainImage writes the name of an image the way Docker lists it, so that
// "docker.io/library/nginx" and "nginx:latest" are one name.
func plainImage(name string) string {
	name = strings.TrimPrefix(strings.TrimPrefix(name, "docker.io/"), "library/")
	if last := name[strings.LastIndex(name, "/")+1:]; !strings.ContainsAny(last, ":@") {
		name += ":latest"
	}
	return name
}

func (e *Executor) dockerImages(ctx context.Context) (ops.ImageList, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var raw []struct {
		ID          string `json:"Id"`
		RepoTags    []string
		RepoDigests []string
		Size        int64
		Created     int64
	}
	kept := map[string]string{}
	for image, app := range e.appManager().KeptImages() {
		kept[plainImage(image)] = app
	}
	if err := e.dockerGet(ctx, "/images/json", nil, &raw); err != nil {
		return ops.ImageList{}, err
	}
	containers, err := e.rawContainers(ctx)
	if err != nil {
		return ops.ImageList{}, err
	}
	used := usedBy(containers, func(c rawContainer) []string { return []string{c.ImageID} })
	answer := ops.ImageList{Images: []ops.Image{}}
	for _, image := range raw {
		if len(answer.Images) == ops.MaxListed {
			answer.Cut = true
			break
		}
		out := ops.Image{ID: short(image.ID, 80), Size: image.Size, Created: image.Created, UsedBy: used[image.ID]}
		for _, tag := range image.RepoTags {
			if tag != "<none>:<none>" && len(out.Tags) < 20 {
				out.Tags = append(out.Tags, short(tag, 300))
			}
		}
		// Every name counts here, also one past the twenty that are shown.
		for _, name := range append(image.RepoTags, image.RepoDigests...) {
			if app, ok := kept[plainImage(name)]; ok {
				out.KeptFor = app
			}
		}
		answer.Images = append(answer.Images, out)
	}
	var cut bool
	answer.Images, cut = fit(answer.Images, func(l []ops.Image) any { return ops.ImageList{Images: l, Cut: true} })
	answer.Cut = answer.Cut || cut
	return answer, nil
}

// dockerImagesRemove removes the chosen images that nothing uses. The list
// is read again first, so an image that a container was made from since,
// or that a restore point goes back to, stays. Nothing is forced: Docker
// itself refuses an image that is in use.
func (e *Executor) dockerImagesRemove(ctx context.Context, p ops.ImagesRemoveRequest) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	list, err := e.dockerImages(ctx)
	if err != nil {
		return failed(err)
	}
	if list.Cut {
		return failed(errors.New("this server has more images than one list holds, so which ones are unused can't be told for sure. Nothing was removed"))
	}
	known := map[string]ops.Image{}
	for _, image := range list.Images {
		known[image.ID] = image
	}
	var out bytes.Buffer
	removed, kept, freed := 0, 0, int64(0)
	for _, id := range p.IDs {
		image, ok := known[id]
		name := id[:19]
		if len(image.Tags) > 0 {
			name = image.Tags[0]
		}
		switch {
		case !ok:
			fmt.Fprintf(&out, "%s is gone already.\n", name)
			continue
		case len(image.UsedBy) > 0:
			kept++
			fmt.Fprintf(&out, "Kept %s: %s uses it now.\n", name, strings.Join(image.UsedBy, ", "))
			continue
		case image.KeptFor != "":
			kept++
			fmt.Fprintf(&out, "Kept %s: a restore point of %s goes back to it.\n", name, image.KeptFor)
			continue
		}
		// An image with names is removed name by name, which Docker does
		// without being forced. The last name takes the image with it.
		targets := image.Tags
		if len(targets) == 0 {
			targets = []string{id}
		}
		var problem error
		for _, target := range targets {
			resp, err := e.dockerCall(ctx, http.MethodDelete, "/images/"+target, nil)
			if err != nil {
				problem = err
				break
			}
			resp.Body.Close()
		}
		if problem != nil {
			kept++
			fmt.Fprintf(&out, "Kept %s: %s.\n", name, problem)
			if ctx.Err() != nil {
				break
			}
			continue
		}
		removed++
		freed += image.Size
		fmt.Fprintf(&out, "Removed %s.\n", name)
	}
	fmt.Fprintf(&out, "%d removed, %d kept. Images share parts, so up to %.1f GB was freed.\n", removed, kept, float64(freed)/(1<<30))
	if removed == 0 && kept > 0 {
		return failedWith(errors.New("none of the chosen images could be removed"), said(out.Bytes()))
	}
	return done(said(out.Bytes()))
}

func (e *Executor) dockerNetworks(ctx context.Context) (ops.NetworkList, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var raw []struct {
		ID       string `json:"Id"`
		Name     string
		Driver   string
		Internal bool
		IPAM     struct {
			Config []struct{ Subnet string }
		}
	}
	if err := e.dockerGet(ctx, "/networks", nil, &raw); err != nil {
		return ops.NetworkList{}, err
	}
	containers, err := e.rawContainers(ctx)
	if err != nil {
		return ops.NetworkList{}, err
	}
	used := usedBy(containers, func(c rawContainer) []string {
		var names []string
		for name := range c.NetworkSettings.Networks {
			names = append(names, name)
		}
		return names
	})
	answer := ops.NetworkList{Networks: []ops.Network{}}
	for _, network := range raw {
		if len(answer.Networks) == ops.MaxListed {
			answer.Cut = true
			break
		}
		out := ops.Network{ID: short(network.ID, 80), Name: short(network.Name, 200), Driver: short(network.Driver, 60),
			Internal: network.Internal, UsedBy: used[network.Name]}
		for _, config := range network.IPAM.Config {
			if config.Subnet != "" && len(out.Subnets) < 10 {
				out.Subnets = append(out.Subnets, short(config.Subnet, 60))
			}
		}
		answer.Networks = append(answer.Networks, out)
	}
	var cut bool
	answer.Networks, cut = fit(answer.Networks, func(l []ops.Network) any { return ops.NetworkList{Networks: l, Cut: true} })
	answer.Cut = answer.Cut || cut
	return answer, nil
}

func (e *Executor) dockerVolumes(ctx context.Context) (ops.VolumeList, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var raw struct {
		Volumes []struct {
			Name       string
			Driver     string
			Mountpoint string
			CreatedAt  string
		}
	}
	if err := e.dockerGet(ctx, "/volumes", nil, &raw); err != nil {
		return ops.VolumeList{}, err
	}
	containers, err := e.rawContainers(ctx)
	if err != nil {
		return ops.VolumeList{}, err
	}
	used := usedBy(containers, func(c rawContainer) []string {
		var names []string
		for _, m := range c.Mounts {
			if m.Type == "volume" && m.Name != "" {
				names = append(names, m.Name)
			}
		}
		return names
	})
	answer := ops.VolumeList{Volumes: []ops.Volume{}}
	for _, volume := range raw.Volumes {
		if len(answer.Volumes) == ops.MaxListed {
			answer.Cut = true
			break
		}
		answer.Volumes = append(answer.Volumes, ops.Volume{Name: short(volume.Name, 200), Driver: short(volume.Driver, 60),
			Mountpoint: short(volume.Mountpoint, 400), CreatedAt: short(volume.CreatedAt, 40), UsedBy: used[volume.Name]})
	}
	var cut bool
	answer.Volumes, cut = fit(answer.Volumes, func(l []ops.Volume) any { return ops.VolumeList{Volumes: l, Cut: true} })
	answer.Cut = answer.Cut || cut
	return answer, nil
}

// ---- image updates ----

// imageName returns the name that a container was made from, such as
// "nginx:1.27". The list gives the image's ID instead when the name has
// since moved to another image, so the container itself is asked then.
func (e *Executor) imageName(ctx context.Context, c rawContainer) string {
	if strings.HasPrefix(c.Image, "sha256:") || ops.ValidContainerID(c.Image) {
		if raw, err := e.inspect(ctx, c.ID); err == nil {
			return raw.Config.Image
		}
	}
	return c.Image
}

// remoteDigest asks the registry, through the Docker service, what content
// it has under a name now. Nothing is downloaded.
func (e *Executor) remoteDigest(ctx context.Context, image string) (string, error) {
	var answer struct{ Descriptor struct{ Digest string } }
	// The name is checked by ops.ValidImage, so that it stays one part of
	// the address. Its slashes belong there.
	if err := e.dockerGet(ctx, "/distribution/"+image+"/json", nil, &answer); err != nil {
		return "", err
	}
	if !ops.ValidDigest(answer.Descriptor.Digest) {
		return "", errors.New("the registry's answer could not be read")
	}
	return answer.Descriptor.Digest, nil
}

// localDigests returns what content the registries had for an image when
// this host downloaded it.
func (e *Executor) localDigests(ctx context.Context, imageID string) ([]string, error) {
	var image struct{ RepoDigests []string }
	if err := e.dockerGet(ctx, "/images/"+imageID+"/json", nil, &image); err != nil {
		return nil, err
	}
	var digests []string
	for _, entry := range image.RepoDigests {
		if _, digest, ok := strings.Cut(entry, "@"); ok {
			digests = append(digests, digest)
		}
	}
	return digests, nil
}

// checkImage compares one image of this host with its registry.
func (e *Executor) checkImage(ctx context.Context, name, imageID string) (state, detail, digest string) {
	if !ops.ValidImage(name) {
		return "unknown", "It's pinned to a digest or has an unusual name, so there's nothing to compare.", ""
	}
	local, err := e.localDigests(ctx, imageID)
	if err != nil {
		return "unknown", "The image is no longer on this server.", ""
	}
	if len(local) == 0 {
		return "unknown", "It was built on this server or loaded from a file, so it has no known registry.", ""
	}
	remote, err := e.remoteDigest(ctx, name)
	if err != nil {
		return "unknown", "Couldn't reach the registry: " + short(err.Error(), 300), ""
	}
	if slices.Contains(local, remote) {
		return "current", "", remote
	}
	return "update", "", remote
}

func (e *Executor) dockerImageCheck(ctx context.Context) (ops.ImageCheck, error) {
	// Within the time that IBRAMENU waits for an answer.
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	containers, err := e.rawContainers(ctx)
	if err != nil {
		return ops.ImageCheck{}, err
	}
	// One question to a registry for each name and image, however many
	// containers use it.
	type key struct{ name, imageID string }
	states := map[key]*ops.ImageState{}
	var order []key
	for _, c := range containers {
		k := key{e.imageName(ctx, c), c.ImageID}
		state, ok := states[k]
		if !ok {
			if len(order) == ops.MaxChecked {
				continue
			}
			state = &ops.ImageState{Image: short(k.name, 300), Containers: []string{}}
			states[k] = state
			order = append(order, k)
		}
		if len(state.Containers) < 50 {
			state.Containers = append(state.Containers, c.name())
		}
		if project := c.Labels[labelProject]; ops.ValidProject(project) && !slices.Contains(state.Projects, project) && len(state.Projects) < 50 {
			state.Projects = append(state.Projects, project)
		}
	}
	// A few at a time, so that a host with many images is not slow and a
	// registry is not flooded.
	var wg sync.WaitGroup
	turn := make(chan struct{}, 6)
	for _, k := range order {
		wg.Add(1)
		go func() {
			defer wg.Done()
			turn <- struct{}{}
			defer func() { <-turn }()
			state := states[k]
			state.State, state.Detail, state.Digest = e.checkImage(ctx, k.name, k.imageID)
		}()
	}
	wg.Wait()
	answer := ops.ImageCheck{Images: []ops.ImageState{}}
	for _, k := range order {
		answer.Images = append(answer.Images, *states[k])
	}
	slices.SortStableFunc(answer.Images, func(a, b ops.ImageState) int { return strings.Compare(a.Image, b.Image) })
	answer.Images, _ = fit(answer.Images, func(l []ops.ImageState) any { return ops.ImageCheck{Images: l} })
	return answer, nil
}

// ---- changes ----

// said is what a change to Docker printed, for the person. A restart that
// the host itself may be waiting for has nothing to do with it.
func said(out []byte) ops.Outcome {
	if len(out) > maxOutput {
		out = out[len(out)-maxOutput:]
		if i := bytes.IndexByte(out, '\n'); i >= 0 {
			out = out[i+1:]
		}
	}
	return ops.Outcome{Output: strings.ToValidUTF8(string(out), "\uFFFD")}
}

// actWords says what an action has done, for the person.
var actWords = map[string]string{ops.ActStart: "started", ops.ActStop: "stopped", ops.ActRestart: "restarted"}

// act starts, stops or restarts one container that the Docker service named.
func (e *Executor) act(ctx context.Context, id, action string) error {
	resp, err := e.dockerCall(ctx, http.MethodPost, "/containers/"+id+"/"+action, nil)
	if err != nil {
		return err
	}
	// 304 says that it was already started or stopped, which is fine.
	io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
	resp.Body.Close()
	return nil
}

// stateLine says what state a container is in now.
func (e *Executor) stateLine(ctx context.Context, id string) (line string, running bool) {
	raw, err := e.inspect(ctx, id)
	if err != nil {
		return short(id, 12) + ": couldn't read its state afterwards", false
	}
	name := short(strings.TrimPrefix(raw.Name, "/"), 200)
	line = name + " is now " + short(raw.State.Status, 20)
	if raw.State.Status == "exited" {
		line += " (exit code " + strconv.Itoa(raw.State.ExitCode) + ")"
	}
	if raw.State.Error != "" {
		line += ": " + short(raw.State.Error, 300)
	}
	return line, raw.State.Status == "running"
}

func (e *Executor) dockerContainerAct(ctx context.Context, p ops.ContainerActRequest) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	// Asked first, so that the answer names the container, and so that a
	// shortened ID that fits two containers is refused by Docker here.
	raw, err := e.inspect(ctx, p.ID)
	if err != nil {
		return failed(err)
	}
	name := short(strings.TrimPrefix(raw.Name, "/"), 200)
	if err := e.act(ctx, raw.ID, p.Action); err != nil {
		return failedWith(fmt.Errorf("%s wasn't %s: %w", name, actWords[p.Action], err), said(nil))
	}
	line, running := e.stateLine(ctx, raw.ID)
	if running == (p.Action == ops.ActStop) {
		return failedWith(fmt.Errorf("%s was asked to be %s, and %s", name, actWords[p.Action], line), said([]byte(line+"\n")))
	}
	return done(said([]byte(name + " was " + actWords[p.Action] + ". " + line + ".\n")))
}

// projectContainers returns the containers that a Compose project made,
// oldest first. Compose makes what others depend on first.
func (e *Executor) projectContainers(ctx context.Context, project string) ([]rawContainer, error) {
	filter, _ := json.Marshal(map[string][]string{"label": {labelProject + "=" + project}})
	var list []rawContainer
	if err := e.dockerGet(ctx, "/containers/json", url.Values{"all": {"1"}, "filters": {string(filter)}}, &list); err != nil {
		return nil, err
	}
	// The Docker service filtered. Checked again, because acting on a
	// container that is not part of the project must not happen.
	list = slices.DeleteFunc(list, func(c rawContainer) bool {
		return c.Labels[labelProject] != project || !ops.ValidContainerID(c.ID)
	})
	// Docker lists the newest first, and counts in whole seconds.
	slices.Reverse(list)
	slices.SortStableFunc(list, func(a, b rawContainer) int { return int(a.Created - b.Created) })
	return list, nil
}

func (e *Executor) dockerProjectAct(ctx context.Context, p ops.ProjectActRequest) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	containers, err := e.projectContainers(ctx, p.Project)
	if err != nil {
		return failed(err)
	}
	if len(containers) == 0 {
		return refused("this host has no containers of a Compose project named %s", p.Project)
	}
	// Stopping goes the other way round: what depends on others goes first.
	if p.Action == ops.ActStop {
		slices.Reverse(containers)
	}
	var out bytes.Buffer
	problems := 0
	for _, c := range containers {
		if err := e.act(ctx, c.ID, p.Action); err != nil {
			problems++
			fmt.Fprintf(&out, "%s wasn't %s: %v\n", c.name(), actWords[p.Action], err)
			continue
		}
		line, running := e.stateLine(ctx, c.ID)
		// A container that does one thing and ends is not a failure of a start.
		if p.Action == ops.ActStop && running {
			problems++
		}
		fmt.Fprintln(&out, line)
	}
	if problems > 0 {
		return failedWith(fmt.Errorf("%d of the %d containers in %s couldn't be %s", problems, len(containers), p.Project, actWords[p.Action]),
			said(out.Bytes()))
	}
	return done(said(out.Bytes()))
}

// RunDocker starts the docker program and returns everything it printed,
// errors included, because Compose reports its progress as errors. It runs
// without a shell, as RunCommand does. HOME is set so that the program
// finds root's saved sign-ins to private registries.
func RunDocker(ctx context.Context, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "docker", args...)
	cmd.Env = []string{"PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin", "HOME=/root", "LANG=C", "LC_ALL=C"}
	cmd.Dir = "/"
	cmd.WaitDelay = 5 * time.Second
	return cmd.CombinedOutput()
}

// composeArgs returns how to address a project the way it was made: with
// its own folder and files, as its containers' labels record them.
func composeArgs(project string, containers []rawContainer) ([]string, error) {
	for _, c := range containers {
		dir, files := c.Labels[labelDir], c.Labels[labelFiles]
		if dir == "" || files == "" {
			continue
		}
		if !filepath.IsAbs(dir) {
			return nil, fmt.Errorf("the project's folder %q is not a full path", short(dir, 200))
		}
		// "--ansi never" and "--progress plain": text that reads well in a page.
		args := []string{"compose", "--ansi", "never", "--progress", "plain", "--project-name", project, "--project-directory", dir}
		for _, file := range strings.Split(files, ",") {
			if !filepath.IsAbs(file) {
				return nil, fmt.Errorf("the project's file %q is not a full path", short(file, 200))
			}
			if info, err := os.Stat(file); err != nil || !info.Mode().IsRegular() {
				return nil, fmt.Errorf("the project's file %s is no longer there", short(file, 200))
			}
			args = append(args, "--file", file)
		}
		if env := c.Labels[labelEnv]; env != "" {
			for _, file := range strings.Split(env, ",") {
				if !filepath.IsAbs(file) {
					return nil, fmt.Errorf("the project's settings file %q is not a full path", short(file, 200))
				}
				args = append(args, "--env-file", file)
			}
		}
		return args, nil
	}
	return nil, errors.New("its containers do not say where the project's Compose file is")
}

func (e *Executor) runDocker(ctx context.Context, args ...string) ([]byte, error) {
	if e.RunDocker != nil {
		return e.RunDocker(ctx, args...)
	}
	return RunDocker(ctx, args...)
}

// dockerProjectUpdate downloads the images that a person approved for one
// Compose project, and lets Compose make the containers again that use them.
func (e *Executor) dockerProjectUpdate(ctx context.Context, p ops.ProjectUpdateRequest) ops.Result {
	ctx, cancel := context.WithTimeout(ctx, time.Hour)
	defer cancel()
	containers, err := e.projectContainers(ctx, p.Project)
	if err != nil {
		return failed(err)
	}
	if len(containers) == 0 {
		return refused("this host has no containers of a Compose project named %s", p.Project)
	}
	args, err := composeArgs(p.Project, containers)
	if err != nil {
		return refused("%s can't be updated from here: %v", p.Project, err)
	}
	// Only images that this project's containers use can be updated, and
	// only while the registry still has exactly what was approved. So this
	// cannot be used to bring any other image onto the host.
	services := []string{}
	for _, approved := range p.Images {
		found := false
		for _, c := range containers {
			if service := c.Labels[labelService]; e.imageName(ctx, c) == approved.Image && service != "" {
				found = true
				if !slices.Contains(services, service) {
					services = append(services, service)
				}
			}
		}
		if !found {
			return refused("no container of %s uses the image %s, so nothing was changed", p.Project, approved.Image)
		}
		now, err := e.remoteDigest(ctx, approved.Image)
		if err != nil {
			return failed(fmt.Errorf("the registry could not be asked about %s, so nothing was changed: %w", approved.Image, err))
		}
		if now != approved.Digest {
			return refused("the registry's %s has changed since it was approved, so nothing was changed. Check for updates again", approved.Image)
		}
	}
	slices.Sort(services)

	var out bytes.Buffer
	// "--" ends the options, so the name of a service cannot be taken for one.
	pull, err := e.runDocker(ctx, append(append(slices.Clone(args), "pull", "--"), services...)...)
	out.Write(pull)
	if err != nil {
		return failedWith(fmt.Errorf("the images of %s could not be downloaded, so its containers were left as they are: %w", p.Project, err),
			said(out.Bytes()))
	}
	up, err := e.runDocker(ctx, append(append(slices.Clone(args), "up", "--detach", "--"), services...)...)
	out.Write(up)
	if err != nil {
		return failedWith(fmt.Errorf("the new images of %s are downloaded, and its containers could not all be made again: %w", p.Project, err),
			said(out.Bytes()))
	}
	// Compose is content once the containers were started. Whether they
	// stay up shows a little later.
	wait := e.Settle
	if wait == 0 {
		wait = 20 * time.Second
	}
	select {
	case <-ctx.Done():
	case <-time.After(wait):
	}
	if problems := e.unwell(ctx, p.Project, services, containers); len(problems) > 0 {
		fmt.Fprintf(&out, "\nAfter %s:\n%s\n", wait, strings.Join(problems, "\n"))
		return failedWith(fmt.Errorf("%s runs the new images now, and not everything came up: %s", p.Project, strings.Join(problems, "; ")),
			said(out.Bytes()))
	}
	return done(said(out.Bytes()))
}

// unwell looks at the containers of the services that were just made
// again, and says which of them did not come up: one that keeps
// restarting, has stopped with an error, or fails its own health check.
// before are the project's containers from before the update.
func (e *Executor) unwell(ctx context.Context, project string, services []string, before []rawContainer) []string {
	now, err := e.projectContainers(ctx, project)
	if err != nil {
		return []string{"couldn't look at the containers afterwards: " + short(err.Error(), 200)}
	}
	var problems []string
	for _, c := range now {
		if !slices.Contains(services, c.Labels[labelService]) {
			continue
		}
		switch {
		case c.State == "restarting":
			problems = append(problems, c.name()+" keeps restarting")
		case c.State == "dead":
			problems = append(problems, c.name()+" is dead")
		case c.State == "exited" && !strings.HasPrefix(c.Status, "Exited (0)"):
			problems = append(problems, c.name()+" stopped with an error: "+short(c.Status, 60))
		case c.health() == "unhealthy":
			problems = append(problems, c.name()+" fails its health check")
		case c.State == "running" && !slices.ContainsFunc(before, func(old rawContainer) bool { return old.ID == c.ID }):
			// A container that crashes and is started again is "running"
			// most of the time. A new one that was already restarted is
			// in such a loop.
			var detail struct{ RestartCount int }
			if e.dockerGet(ctx, "/containers/"+c.ID+"/json", nil, &detail) == nil && detail.RestartCount > 0 {
				problems = append(problems, fmt.Sprintf("%s keeps restarting (%d times so far)", c.name(), detail.RestartCount))
			}
		}
	}
	return problems
}
