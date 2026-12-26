package api

import (
	"context"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/more-than-code/bot-control-plane/api/internal/agentws"
	"github.com/more-than-code/bot-control-plane/api/internal/audit"
	"github.com/more-than-code/bot-control-plane/api/internal/authz"
	"github.com/more-than-code/bot-control-plane/api/internal/catalog"
	"github.com/more-than-code/bot-control-plane/api/internal/store"
)

// The host check (api-v1 v1.87, docs/spec-host-check.md section 4): one
// report of what is on a host outside the catalog, what Docker holds that
// no container uses, and which facts deserve a look. It only reads, and
// nothing is stored. The connections of a port are in host_check_watch.go.

const (
	hostCheckMaxItems  = 500
	hostCheckMaxString = 200
	// hostCheckNewFor is how long a found program or port counts as new.
	hostCheckNewFor  = 7 * 24 * time.Hour
	msgHostCheckBusy = "A check is already running on this host; try again shortly."
)

const (
	checkOutside  = "outside_catalog"
	checkPrograms = "programs"
	checkDocker   = "docker"
)

// Notes. The first five mark a row worth a look (spec 4.3 and 5.3), the next
// two say why a stopped container is expected (spec 4.2), and the last that
// Deploybot will not remove the container (spec 6, api-v1 v1.89).
const (
	noteNotInCatalog   = "entry_not_in_catalog"
	noteNewListener    = "new_listener"
	noteOutsideStopped = "outside_catalog_stopped"
	noteNoConnection   = "no_connection_seen"
	notePublicListener = "public_listener_outside_catalog"
	noteKeptRollback   = "kept_for_rollback"
	noteJob            = "job"
	noteNotDeploybots  = "not_created_by_deploybot"
)

// unnamedPortRe is the name the agent gives a listening port whose program
// it cannot name.
var unnamedPortRe = regexp.MustCompile(`^port-[0-9]+(-[0-9]+)?$`)

type hostCheckEntry struct {
	ProjectID uuid.UUID `json:"project_id"`
	Name      string    `json:"name"`
	Exists    bool      `json:"exists"`
}

type hostCheckItem struct {
	Section     string          `json:"section"`
	Kind        string          `json:"kind"`
	Name        string          `json:"name"`
	Ports       []int           `json:"ports"`
	User        *string         `json:"user"`
	State       *string         `json:"state"`
	FirstSeenAt *time.Time      `json:"first_seen_at"`
	StartedAt   *time.Time      `json:"started_at"`
	CPUUsage    *float64        `json:"cpu_usage"`
	MemoryRSS   *int64          `json:"memory_rss"`
	Size        *int64          `json:"size"`
	Notes       []string        `json:"notes"`
	WorthALook  bool            `json:"worth_a_look"`
	Entry       *hostCheckEntry `json:"entry"`
	// ListensOn and Connections (api-v1 v1.88) are null for a row without a
	// port; ListensOn also when the agent did not say.
	ListensOn   *string               `json:"listens_on"`
	Connections *hostCheckConnections `json:"connections"`
	// Image (api-v1 v1.89) is null for a row that is not an image, and for an
	// image known from Docker usage only.
	Image *hostCheckImage `json:"image"`
}

// hostCheckImage is what a person needs to choose an image to delete.
type hostCheckImage struct {
	ID       string     `json:"id"`
	Refs     []string   `json:"refs"`
	Created  *time.Time `json:"created"`
	Pullable bool       `json:"pullable"`
}

// hostCheckCleanup says whether images can be deleted on this host (on, off
// or agent_too_old) and whether the report lists them all: Error is why the
// list is missing, More that the host has further ones.
type hostCheckCleanup struct {
	State string  `json:"state"`
	More  bool    `json:"more"`
	Error *string `json:"error"`
}

type hostCheckDocker struct {
	ImagesUnused      int64 `json:"images_unused"`
	Reclaimable       int64 `json:"reclaimable"`
	ContainersStopped int64 `json:"containers_stopped"`
}

type hostCheckView struct {
	At        string          `json:"at"`
	SampledAt *time.Time      `json:"sampled_at"`
	Items     []hostCheckItem `json:"items"`
	// Docker is a hostCheckDocker, or {"error": code} when it is missing.
	Docker       any              `json:"docker"`
	ImageCleanup hostCheckCleanup `json:"image_cleanup"`
}

// handleHostCheck is POST /v1/hosts/{id}/check.
func (s *Server) handleHostCheck(w http.ResponseWriter, r *http.Request) {
	p, host, ok := s.fetchHost(w, r)
	if !ok {
		return
	}
	if _, ok := s.gateHost(w, r, p, host, authz.CapHostAdmin, nil, nil, audit.ActionHostCheck); !ok {
		return
	}
	if host.RevokedAt != nil {
		writeCode(w, "not_found", "not found")
		return
	}
	refuse := func(status int, code, msg string) {
		row := hostAuditRow(host, nil, audit.ActionHostCheck)
		row.Decision = audit.DecisionDenied
		row.Result, row.ErrorCode = &code, &code
		row.Detail = map[string]any{"host": host.Name}
		s.auditOK(r.Context(), p, row)
		write(w, status, code, msg, nil)
	}
	if s.hostStatus(host) != "online" {
		refuse(statusFor("host_offline"), "host_offline", phrase("unavailable"))
		return
	}
	if s.Hub == nil {
		writeCode(w, "error", "internal error")
		return
	}
	if _, running := s.hostCheckRuns.LoadOrStore(host.ID, struct{}{}); running {
		refuse(http.StatusConflict, "busy", msgHostCheckBusy)
		return
	}
	defer s.hostCheckRuns.Delete(host.ID)

	view, err := s.hostCheck(r.Context(), p.User.ID, host)
	if err != nil {
		s.fail(w, err)
		return
	}
	marked := 0
	for _, it := range view.Items {
		if it.WorthALook {
			marked++
		}
	}
	done := "succeeded"
	row := hostAuditRow(host, nil, audit.ActionHostCheck)
	row.Decision, row.Result = audit.DecisionAllowed, &done
	row.Detail = map[string]any{"host": host.Name, "items": len(view.Items), "worth_a_look": marked}
	// The caller may have left during the wait: the audit row is still written.
	s.auditOK(context.WithoutCancel(r.Context()), p, row)
	writeOK(w, http.StatusOK, view)
}

// hostCheck reads the four sources and builds the report. A missing Docker
// answer is part of the report, not a failure. The reads outlive a caller
// who leaves during the Docker wait, so the check is still audited.
func (s *Server) hostCheck(ctx context.Context, userID uuid.UUID, host store.Host) (hostCheckView, error) {
	cleanup := hostCheckCleanup{State: cleanupState(host)}
	var images *agentws.UnusedImageList
	var wait sync.WaitGroup
	if cleanup.State != cleanupOld {
		wait.Go(func() { images = s.hostCheckImages(ctx, host, &cleanup) })
	}
	docker, dockerCode := s.hostCheckDockerUsage(ctx, host)
	wait.Wait()
	ctx = context.WithoutCancel(ctx)
	now := s.now()
	services, err := s.Store.ListServices(ctx, host.ID, nil, now)
	if err != nil {
		return hostCheckView{}, err
	}
	sampled, processes, err := s.Store.LatestProcesses(ctx, host.ID, now.Add(-processSampleMaxAge), "cpu", 200)
	if err != nil {
		return hostCheckView{}, err
	}
	names, err := s.containerNames(ctx, host, userID)
	if err != nil {
		return hostCheckView{}, err
	}
	watch, err := s.portWatch(ctx, host, now)
	if err != nil {
		return hostCheckView{}, err
	}
	c := hostCheckBuilder{now: now, names: names, watch: watch, states: map[string]string{}, listed: map[string]bool{}, usage: processUsage(processes)}
	if docker != nil {
		for _, ct := range docker.Containers {
			c.states[ct.Name] = containerRunState(ct.State)
		}
	}
	for _, svc := range services {
		// Gone rows are records, not things on the host, and the edge is
		// Deploybot's own container.
		if svc.Source != "discovered" || svc.GoneAt != nil || isEdgeService(svc) {
			continue
		}
		if svc.Kind == "container" {
			c.outsideContainer(svc)
			continue
		}
		c.program(svc)
	}
	view := hostCheckView{At: now.UTC().Format(time.RFC3339), SampledAt: sampled, ImageCleanup: cleanup}
	switch {
	case images != nil:
		c.unusedImages(images.Images)
	case docker != nil:
		c.dockerImages(docker.Images)
	}
	if docker == nil {
		view.Docker = map[string]string{"error": dockerCode}
	} else {
		c.stoppedContainers(docker.Containers)
		images, containers := docker.Totals.Images, docker.Totals.Containers
		view.Docker = hostCheckDocker{
			ImagesUnused:      max(images.Count-images.Active, 0),
			Reclaimable:       images.Reclaimable,
			ContainersStopped: max(containers.Count-containers.Active, 0),
		}
	}
	view.Items = c.sorted()
	return view, nil
}

// hostCheckImages is the host's whole list of images no container uses, or
// nil with the reason in cleanup.
func (s *Server) hostCheckImages(ctx context.Context, host store.Host, cleanup *hostCheckCleanup) *agentws.UnusedImageList {
	list, err := s.unusedImages(ctx, host)
	if err != nil {
		_, code, _ := dockerUsageFailure(err)
		cleanup.Error = &code
		return nil
	}
	cleanup.More = list.More
	return &list
}

// hostCheckDockerUsage is the live Docker summary, or nil and the code that
// says why it is missing.
func (s *Server) hostCheckDockerUsage(ctx context.Context, host store.Host) (*agentws.DockerUsageSummary, string) {
	if dockerUsageAgentOld(host.AgentVersion) {
		return nil, "agent_too_old"
	}
	sum, started, err := s.dockerUsageOnce(ctx, host)
	if !started {
		return nil, "busy"
	}
	if err != nil {
		_, code, _ := dockerUsageFailure(err)
		return nil, code
	}
	return &sum, ""
}

type hostCheckBuilder struct {
	now    time.Time
	names  *containerNames
	watch  portWatch
	states map[string]string
	usage  map[uuid.UUID]serviceUsage
	// listed holds the containers already in the report, so Docker's list
	// does not repeat them.
	listed map[string]bool
	items  []hostCheckItem
}

func (c *hostCheckBuilder) add(it hostCheckItem) {
	it.Name = clipText(it.Name, hostCheckMaxString)
	if it.User != nil {
		user := clipText(*it.User, hostCheckMaxString)
		it.User = &user
	}
	if it.Ports == nil {
		it.Ports = []int{}
	}
	if it.Notes == nil {
		it.Notes = []string{}
	}
	for _, n := range it.Notes {
		switch n {
		case noteNotInCatalog, noteNewListener, noteOutsideStopped, noteNoConnection, notePublicListener:
			it.WorthALook = true
		}
	}
	c.items = append(c.items, it)
}

// outsideContainer lists a container no catalog entry made.
func (c *hostCheckBuilder) outsideContainer(svc store.Service) {
	name := svc.Name
	if svc.ContainerName != nil && *svc.ContainerName != "" {
		name = *svc.ContainerName
	}
	c.listed[name] = true
	first := svc.FirstSeenAt
	it := hostCheckItem{Section: checkOutside, Kind: "container", Name: name, Ports: svc.Ports, User: svc.OwnerUser, FirstSeenAt: &first}
	if st := c.states[name]; st != "" {
		it.State = &st
	}
	it.Entry = c.names.labelled(svc)
	switch {
	case it.Entry != nil && !it.Entry.Exists:
		it.Notes = append(it.Notes, noteNotInCatalog)
	case it.Entry == nil && it.State != nil && *it.State == "stopped":
		it.Notes = append(it.Notes, noteOutsideStopped)
	}
	// The agent names a container without Deploybot's labels after itself.
	if svc.Name == name {
		it.Notes = append(it.Notes, noteNotDeploybots)
	}
	it.ListensOn, it.Connections, _ = c.watch.of("container", svc.Ports)
	c.add(it)
}

// program lists a program or a listening port Deploybot did not deploy.
func (c *hostCheckBuilder) program(svc store.Service) {
	first := svc.FirstSeenAt
	it := hostCheckItem{Section: checkPrograms, Kind: "program", Name: svc.Name, Ports: svc.Ports, User: svc.OwnerUser, FirstSeenAt: &first}
	if svc.Kind == "process" && unnamedPortRe.MatchString(svc.Name) {
		it.Kind = "port"
	}
	if svc.DisplayName != nil && *svc.DisplayName != "" {
		it.Name = *svc.DisplayName
	}
	if u, ok := c.usage[svc.ID]; ok {
		it.StartedAt, it.CPUUsage, it.MemoryRSS = u.startedAt, &u.cpu, &u.rss
	}
	if c.now.Sub(first) < hostCheckNewFor {
		it.Notes = append(it.Notes, noteNewListener)
	}
	var notes []string
	it.ListensOn, it.Connections, notes = c.watch.of(it.Kind, svc.Ports)
	it.Notes = append(it.Notes, notes...)
	c.add(it)
}

// unusedImages lists the images the host says no container was created from.
func (c *hostCheckBuilder) unusedImages(images []agentws.UnusedImage) {
	for _, im := range images {
		name := strings.TrimPrefix(im.ID, "sha256:")[:12]
		if len(im.Refs) > 0 {
			name = im.Refs[0]
		}
		c.add(hostCheckItem{Section: checkDocker, Kind: "image", Name: name, Size: im.Size,
			Image: &hostCheckImage{ID: im.ID, Refs: im.Refs, Created: im.Created, Pullable: im.Pullable}})
	}
}

// dockerImages lists the images no container uses among Docker usage's ten
// largest, for a host that did not send its whole list.
func (c *hostCheckBuilder) dockerImages(images []agentws.DockerUsageImage) {
	for _, im := range images {
		if im.Containers > 0 {
			continue
		}
		name := im.Ref
		if name == "" || name == "<none>" {
			name = im.ID
		}
		c.add(hostCheckItem{Section: checkDocker, Kind: "image", Name: name, Size: im.Size})
	}
}

// stoppedContainers lists the stopped containers not listed yet among Docker
// usage's ten largest.
func (c *hostCheckBuilder) stoppedContainers(containers []agentws.DockerUsageContainer) {
	for _, ct := range containers {
		if ct.Name == "" || ct.Name == edgeContainer || strings.Contains(ct.Name, "-"+store.BackupEntryPrefix) || c.listed[ct.Name] || containerRunState(ct.State) != "stopped" {
			continue
		}
		stopped := "stopped"
		it := hostCheckItem{Section: checkDocker, Kind: "container", Name: ct.Name, State: &stopped, Size: ct.Size}
		entry, note := c.names.live(ct.Name)
		it.Entry = entry
		if note != "" {
			it.Notes = []string{note}
		}
		c.add(it)
	}
}

// sorted is the report's order: rows worth a look first, so the cap never
// drops one for a plain row, then by section and name. Docker's rows keep
// Docker usage's order, largest first.
func (c *hostCheckBuilder) sorted() []hostCheckItem {
	rank := map[string]int{checkOutside: 0, checkPrograms: 1, checkDocker: 2}
	sort.SliceStable(c.items, func(i, j int) bool {
		a, b := c.items[i], c.items[j]
		if a.WorthALook != b.WorthALook {
			return a.WorthALook
		}
		if a.Section != b.Section {
			return rank[a.Section] < rank[b.Section]
		}
		return a.Section != checkDocker && a.Name < b.Name
	})
	if c.items == nil {
		return []hostCheckItem{}
	}
	return c.items[:min(len(c.items), hostCheckMaxItems)]
}

// containerRunState is Docker's container state as the report says it, ""
// for a state it does not know. A paused container still holds its process.
func containerRunState(state string) string {
	switch state {
	case "running", "restarting", "paused":
		return "running"
	case "exited", "created", "dead", "removing":
		return "stopped"
	}
	return ""
}

type serviceUsage struct {
	startedAt *time.Time
	cpu       float64
	rss       int64
}

// processUsage adds up each service's sampled processes: the oldest start,
// and the sum of CPU and resident memory.
func processUsage(items []store.ProcessItem) map[uuid.UUID]serviceUsage {
	out := map[uuid.UUID]serviceUsage{}
	for _, p := range items {
		if p.ServiceID == nil {
			continue
		}
		u := out[*p.ServiceID]
		if p.StartedAt != nil && (u.startedAt == nil || p.StartedAt.Before(*u.startedAt)) {
			u.startedAt = p.StartedAt
		}
		u.cpu += p.CPUUsage
		u.rss += p.MemoryRSS
		out[*p.ServiceID] = u
	}
	return out
}

// containerNames reads a container name as Deploybot's own
// <project slug>-<entry>, or <project slug>-<entry>-prev for the previous
// copy, for the projects of one org.
type containerNames struct {
	// projects is longest slug first, so "a-b" is tried before "a".
	projects []store.Project
	// entries is by project, then entry name. True means a job.
	entries map[uuid.UUID]map[string]bool
}

func (s *Server) containerNames(ctx context.Context, host store.Host, userID uuid.UUID) (*containerNames, error) {
	projects, err := s.Store.ListOrgProjects(ctx, host.OrgID, userID)
	if err != nil {
		return nil, err
	}
	sort.SliceStable(projects, func(i, j int) bool { return len(projects[i].Slug) > len(projects[j].Slug) })
	n := &containerNames{projects: projects, entries: map[uuid.UUID]map[string]bool{}}
	for _, p := range projects {
		list, err := s.Store.ListCatalogEntries(ctx, p.ID)
		if err != nil {
			return nil, err
		}
		jobs := map[string]bool{}
		for _, e := range list {
			jobs[e.Name] = false
			if e.Kind != "image" {
				continue
			}
			if img, err := catalog.ParseStored(e.ImageRaw); err == nil {
				jobs[e.Name] = img.Kind == "job"
			}
		}
		n.entries[p.ID] = jobs
	}
	return n, nil
}

// labelled is the entry a container's Deploybot labels name, or nil without
// them. The agent names a labelled container's row after its entry and every
// other container's row after the container itself, so a row called "console"
// for the container "shop-console-prev" is proof of the labels. The row's
// project is no help: only a row a catalog entry once owned keeps it.
func (n *containerNames) labelled(svc store.Service) *hostCheckEntry {
	if svc.ContainerName == nil {
		return nil
	}
	base := strings.TrimSuffix(*svc.ContainerName, "-prev")
	for _, p := range n.projects {
		own := p.Slug + "-" + svc.Name
		if *svc.ContainerName == own || base == own {
			_, exists := n.entries[p.ID][svc.Name]
			return &hostCheckEntry{ProjectID: p.ID, Name: svc.Name, Exists: exists}
		}
	}
	return nil
}

// live reads a container the agent did not report as a service by its name:
// it is a catalog entry's own container or its previous copy when an entry of
// that name exists. A name that fits no entry proves nothing and gets nil.
func (n *containerNames) live(container string) (*hostCheckEntry, string) {
	base, prev := strings.CutSuffix(container, "-prev")
	for _, p := range n.projects {
		entry, ok := strings.CutPrefix(base, p.Slug+"-")
		if !ok {
			continue
		}
		job, exists := n.entries[p.ID][entry]
		if !exists {
			continue
		}
		note := ""
		switch {
		case job:
			note = noteJob
		case prev:
			note = noteKeptRollback
		}
		return &hostCheckEntry{ProjectID: p.ID, Name: entry, Exists: true}, note
	}
	return nil, ""
}
