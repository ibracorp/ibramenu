package hosts

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/ibracorp/ibramenu/platform/internal/agent/ops"
)

// Actions that change Docker on a Linux server.
const (
	DockerStart          = "docker-start"
	DockerStop           = "docker-stop"
	DockerRestart        = "docker-restart"
	DockerProjectStart   = "docker-project-start"
	DockerProjectStop    = "docker-project-stop"
	DockerProjectRestart = "docker-project-restart"
	DockerProjectUpdate  = "docker-project-update"
	DockerImagesRemove   = "docker-images-remove"
)

func init() {
	for action, words := range map[string]string{
		DockerStart: "start container", DockerStop: "stop container", DockerRestart: "restart container",
		DockerProjectStart: "start Compose project", DockerProjectStop: "stop Compose project", DockerProjectRestart: "restart Compose project",
		DockerProjectUpdate: "update images of Compose project", DockerImagesRemove: "remove unused images",
	} {
		actionWords[action] = words
	}
}

// These errors are written for the person.
var (
	errContainer = Refused{"That isn't a valid container ID."}
	errAction    = Refused{"Choose start, stop or restart."}
	errProject   = Refused{"That isn't a valid Compose project name."}
	errImages    = Refused{"Choose at least one image from the update check."}
	errUnused    = Refused{"Choose at least one image from the list of unused ones."}
)

// DockerView is what a Linux server's Docker service runs.
type DockerView struct {
	Facts ops.DockerFacts `json:"facts"`
	// Containers is empty when Docker is not installed or does not answer.
	Containers []ops.Container `json:"containers"`
	// Cut is true if the server has more containers than are listed.
	Cut bool `json:"cut,omitempty"`
}

// clean makes text from a server safe to save and show.
func clean(text string, max int) string { return cleanLine(text, max) }

func cleanList(list []string, max int) []string {
	out := []string{}
	for _, text := range list {
		if text = clean(text, max); text != "" && len(out) < 50 {
			out = append(out, text)
		}
	}
	return out
}

var (
	containerStates = []string{"running", "exited", "created", "paused", "restarting", "removing", "dead"}
	healthStates    = []string{"healthy", "unhealthy", "starting"}
)

// cleanContainer keeps what IBRAMENU knows of a container, in its own form.
// It reports false for one that could not be asked about again.
func cleanContainer(c ops.Container) (ops.Container, bool) {
	if !ops.ValidContainerID(c.ID) {
		return ops.Container{}, false
	}
	out := ops.Container{
		ID: c.ID, Name: clean(c.Name, 200), Image: clean(c.Image, 300), ImageID: clean(c.ImageID, 80),
		State: clean(c.State, 20), Status: clean(c.Status, 100), Created: c.Created, Restarts: max(c.Restarts, 0),
		ProjectDir: clean(c.ProjectDir, 400), ProjectFiles: clean(c.ProjectFiles, 1000), Service: clean(c.Service, 100),
		Networks: cleanList(c.Networks, 100),
	}
	if out.Name == "" {
		out.Name = c.ID[:12]
	}
	if !slices.Contains(containerStates, out.State) {
		out.State = "unknown"
	}
	if slices.Contains(healthStates, c.Health) {
		out.Health = c.Health
	}
	// Only a name that could be sent back for an action counts as a project.
	if ops.ValidProject(c.Project) {
		out.Project = c.Project
	}
	for _, port := range c.Ports {
		if len(out.Ports) == 30 || port.Private < 1 || port.Private > 65535 || port.Public < 0 || port.Public > 65535 {
			continue
		}
		port.HostIP, port.Type = clean(port.HostIP, 50), clean(port.Type, 10)
		out.Ports = append(out.Ports, port)
	}
	return out, true
}

// Docker asks a server what its Docker service runs.
func (s *Service) Docker(ctx context.Context, id int64) (DockerView, error) {
	view := DockerView{Containers: []ops.Container{}}
	if err := s.askFor(ctx, id, ops.DockerInfo, nil, &view.Facts); err != nil {
		return DockerView{}, err
	}
	f := &view.Facts
	f.Version, f.StorageDriver, f.RootDir, f.Compose = clean(f.Version, 60), clean(f.StorageDriver, 60), clean(f.RootDir, 300), clean(f.Compose, 40)
	if !f.Installed || !f.Running {
		return view, nil
	}
	var answer ops.ContainerList
	if err := s.askFor(ctx, id, ops.DockerContainers, nil, &answer); err != nil {
		return DockerView{}, err
	}
	view.Cut = answer.Cut
	for _, c := range answer.Containers {
		if c, ok := cleanContainer(c); ok && len(view.Containers) < ops.MaxContainers {
			view.Containers = append(view.Containers, c)
		}
	}
	// Projects first and by name, then the containers without one.
	slices.SortStableFunc(view.Containers, func(a, b ops.Container) int {
		if (a.Project == "") != (b.Project == "") {
			if a.Project == "" {
				return 1
			}
			return -1
		}
		if a.Project != b.Project {
			return strings.Compare(a.Project, b.Project)
		}
		return strings.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name))
	})
	return view, nil
}

// DockerContainer asks a server about one container in detail.
func (s *Service) DockerContainer(ctx context.Context, id int64, container string) (ops.ContainerDetail, error) {
	request := ops.ContainerRequest{ID: container}
	if request.Validate() != nil {
		return ops.ContainerDetail{}, errContainer
	}
	var d ops.ContainerDetail
	if err := s.askFor(ctx, id, ops.DockerContainer, request, &d); err != nil {
		return ops.ContainerDetail{}, err
	}
	summary, ok := cleanContainer(d.Container)
	if !ok {
		return ops.ContainerDetail{}, Refused{"Couldn't read the agent's response."}
	}
	out := ops.ContainerDetail{
		Container: summary, ExitCode: d.ExitCode, Error: clean(d.Error, 600), OOMKilled: d.OOMKilled,
		StartedAt: clean(d.StartedAt, 40), FinishedAt: clean(d.FinishedAt, 40), RestartPolicy: clean(d.RestartPolicy, 30),
		FailingChecks: d.FailingChecks, HealthOutput: cleanOutput(d.HealthOutput, 1000), Privileged: d.Privileged, DockerSocket: d.DockerSocket,
		NetworkMode: clean(d.NetworkMode, 100),
	}
	for _, m := range d.Mounts {
		if len(out.Mounts) < 100 {
			out.Mounts = append(out.Mounts, ops.Mount{Type: clean(m.Type, 20), Source: clean(m.Source, 400), Destination: clean(m.Destination, 400), ReadOnly: m.ReadOnly})
		}
	}
	for _, a := range d.Attachments {
		if len(out.Attachments) < 20 {
			out.Attachments = append(out.Attachments, ops.Attachment{Network: clean(a.Network, 100), IP: clean(a.IP, 50)})
		}
	}
	return out, nil
}

// DockerLog asks a server for the latest log lines of one container.
func (s *Service) DockerLog(ctx context.Context, id int64, container string, lines int) (ops.ContainerLog, error) {
	request := ops.ContainerLogRequest{ID: container, Lines: min(max(lines, 1), ops.MaxLogLines)}
	if request.Validate() != nil {
		return ops.ContainerLog{}, errContainer
	}
	var answer ops.ContainerLog
	if err := s.askFor(ctx, id, ops.DockerLogs, request, &answer); err != nil {
		return ops.ContainerLog{}, err
	}
	// Keeps line breaks and tabs, and drops what a terminal would act on,
	// such as the colours that many programs print.
	text := cleanOutput(answer.Text, 256<<10)
	return ops.ContainerLog{ID: container, Text: text, Cut: answer.Cut || len(answer.Text) > 256<<10}, nil
}

// DockerImages asks a server which images it keeps, the largest first.
func (s *Service) DockerImages(ctx context.Context, id int64) (ops.ImageList, error) {
	var answer ops.ImageList
	if err := s.askFor(ctx, id, ops.DockerImages, nil, &answer); err != nil {
		return ops.ImageList{}, err
	}
	list := ops.ImageList{Images: []ops.Image{}, Cut: answer.Cut}
	for _, image := range answer.Images {
		if len(list.Images) == ops.MaxListed {
			break
		}
		list.Images = append(list.Images, ops.Image{ID: clean(image.ID, 80), Tags: cleanList(image.Tags, 300), Size: max(image.Size, 0),
			Created: image.Created, UsedBy: cleanList(image.UsedBy, 200), KeptFor: clean(image.KeptFor, 100)})
	}
	slices.SortStableFunc(list.Images, func(a, b ops.Image) int {
		switch {
		case a.Size > b.Size:
			return -1
		case a.Size < b.Size:
			return 1
		}
		return 0
	})
	return list, nil
}

// DockerImagesRemove asks a server to remove these images, which a person
// chose from the list of those that nothing uses. The agent looks again and
// removes only what is still unused. Containers and volumes are never touched.
func (s *Service) DockerImagesRemove(ctx context.Context, id int64, user string, ids []string) (Job, error) {
	request := ops.ImagesRemoveRequest{IDs: ids}
	if request.Validate() != nil {
		return Job{}, errUnused
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	subject := fmt.Sprintf("%d unused images", len(ids))
	if len(ids) == 1 {
		subject = "1 unused image"
	}
	return s.start(ctx, id, user, DockerImagesRemove, subject, ops.Request{Op: ops.DockerImagesRemove, Params: raw})
}

// DockerNetworks asks a server for its Docker networks, by name.
func (s *Service) DockerNetworks(ctx context.Context, id int64) (ops.NetworkList, error) {
	var answer ops.NetworkList
	if err := s.askFor(ctx, id, ops.DockerNetworks, nil, &answer); err != nil {
		return ops.NetworkList{}, err
	}
	list := ops.NetworkList{Networks: []ops.Network{}, Cut: answer.Cut}
	for _, n := range answer.Networks {
		if len(list.Networks) == ops.MaxListed {
			break
		}
		list.Networks = append(list.Networks, ops.Network{ID: clean(n.ID, 80), Name: clean(n.Name, 200), Driver: clean(n.Driver, 60),
			Internal: n.Internal, Subnets: cleanList(n.Subnets, 60), UsedBy: cleanList(n.UsedBy, 200)})
	}
	slices.SortStableFunc(list.Networks, func(a, b ops.Network) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// DockerVolumes asks a server for its Docker volumes, by name.
func (s *Service) DockerVolumes(ctx context.Context, id int64) (ops.VolumeList, error) {
	var answer ops.VolumeList
	if err := s.askFor(ctx, id, ops.DockerVolumes, nil, &answer); err != nil {
		return ops.VolumeList{}, err
	}
	list := ops.VolumeList{Volumes: []ops.Volume{}, Cut: answer.Cut}
	for _, v := range answer.Volumes {
		if len(list.Volumes) == ops.MaxListed {
			break
		}
		list.Volumes = append(list.Volumes, ops.Volume{Name: clean(v.Name, 200), Driver: clean(v.Driver, 60), Mountpoint: clean(v.Mountpoint, 400),
			CreatedAt: clean(v.CreatedAt, 40), UsedBy: cleanList(v.UsedBy, 200)})
	}
	slices.SortStableFunc(list.Volumes, func(a, b ops.Volume) int { return strings.Compare(a.Name, b.Name) })
	return list, nil
}

// DockerImageCheck asks a server to compare the images of its containers
// with their registries. Nothing is downloaded or changed. Images with an
// update come first.
func (s *Service) DockerImageCheck(ctx context.Context, id int64) (ops.ImageCheck, error) {
	var answer ops.ImageCheck
	if err := s.askFor(ctx, id, ops.DockerImageCheck, nil, &answer); err != nil {
		return ops.ImageCheck{}, err
	}
	check := ops.ImageCheck{Images: []ops.ImageState{}}
	for _, image := range answer.Images {
		if len(check.Images) == ops.MaxChecked {
			break
		}
		out := ops.ImageState{Image: clean(image.Image, 300), State: image.State, Detail: clean(image.Detail, 400),
			Containers: cleanList(image.Containers, 200), Projects: []string{}}
		for _, project := range image.Projects {
			if ops.ValidProject(project) && len(out.Projects) < 50 {
				out.Projects = append(out.Projects, project)
			}
		}
		// Only what could be sent back for an update counts as one.
		switch {
		case image.State == "update" && ops.ValidImage(image.Image) && ops.ValidDigest(image.Digest):
			out.Digest = image.Digest
		case image.State == "current":
		default:
			out.State = "unknown"
			if out.Detail == "" {
				out.Detail = "Couldn't read the agent's response."
			}
		}
		check.Images = append(check.Images, out)
	}
	rank := map[string]int{"update": 0, "unknown": 1, "current": 2}
	slices.SortStableFunc(check.Images, func(a, b ops.ImageState) int { return rank[a.State] - rank[b.State] })
	return check, nil
}

// DockerContainerAct asks a server to start, stop or restart one container.
func (s *Service) DockerContainerAct(ctx context.Context, id int64, user, container, action string) (Job, error) {
	request := ops.ContainerActRequest{ID: container, Action: action}
	if !ops.ValidContainerID(container) {
		return Job{}, errContainer
	}
	if request.Validate() != nil {
		return Job{}, errAction
	}
	// The server says what the container is called, so that the record of
	// the change names it. What a browser sends is not taken for it.
	detail, err := s.DockerContainer(ctx, id, container)
	if err != nil {
		return Job{}, err
	}
	// The whole ID, so that the change cannot land on another container
	// whose ID starts the same.
	request.ID = detail.ID
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	return s.start(ctx, id, user, "docker-"+action, detail.Name, ops.Request{Op: ops.DockerContainerAct, Params: raw})
}

// DockerProjectAct asks a server to start, stop or restart every container
// of one Compose project.
func (s *Service) DockerProjectAct(ctx context.Context, id int64, user, project, action string) (Job, error) {
	request := ops.ProjectActRequest{Project: project, Action: action}
	if !ops.ValidProject(project) {
		return Job{}, errProject
	}
	if request.Validate() != nil {
		return Job{}, errAction
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	return s.start(ctx, id, user, "docker-project-"+action, project, ops.Request{Op: ops.DockerProjectAct, Params: raw})
}

// DockerProjectUpdate asks a server to download exactly these images, which
// a person approved, and to make the project's containers again from them.
// The agent changes nothing if a registry has something else by then.
func (s *Service) DockerProjectUpdate(ctx context.Context, id int64, user, project string, images []ops.ApprovedImage) (Job, error) {
	if !ops.ValidProject(project) {
		return Job{}, errProject
	}
	request := ops.ProjectUpdateRequest{Project: project, Images: images}
	if request.Validate() != nil {
		return Job{}, errImages
	}
	raw, err := json.Marshal(request)
	if err != nil {
		return Job{}, err
	}
	subject := fmt.Sprintf("%s: %d images", project, len(images))
	if len(images) == 1 {
		subject = project + ": " + images[0].Image
	}
	return s.start(ctx, id, user, DockerProjectUpdate, subject, ops.Request{Op: ops.DockerProjectUpdate, Params: raw})
}
