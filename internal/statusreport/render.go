package statusreport

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/hafio/go-deploy-utility/output"

	"github.com/solacecommunity/hafio-solace/connectors/ibmmq/solmq-conn/internal/validate"
)

// View selects which halves of the report are rendered: the engine's view of
// the containers, the connector's view of itself, or both. It mirrors the
// status verb's target word, so the CLI passes the operator's choice straight
// through rather than deciding here what a word means.
type View int

const (
	// ViewContainer renders the engine-level tables only.
	ViewContainer View = iota
	// ViewApplication renders the per-instance application blocks only.
	ViewApplication
	// ViewAll renders the container tables, then the application blocks.
	ViewAll
)

// NodeKind says what one Node of a built report is, and so which sink method the caller
// prints it with.
type NodeKind int

const (
	// NodeSection is a heading (Sink.Section) over its Nodes, which print on the same sink.
	NodeSection NodeKind = iota
	// NodeGroup is the heading of a nested set of rows (Sink.Group); its Nodes print on the
	// sink Group returns.
	NodeGroup
	// NodeRow is one key and value row at Level (Sink.KVRowAt). The rows that are siblings
	// share one key width.
	NodeRow
	// NodeTable is a header and tagged rows (Sink.TaggedTable).
	NodeTable
	// NodeNote is a sentence at Level (OK, Warn, Skip, Fail or Info), whose text is data.
	NodeNote
	// NodeLine is text printed as it is (Sink.Line), for the raw health document.
	NodeLine
)

// Node is one part of a built report, plain data with no printing. The caller walks the
// tree and prints each node by its Kind; the package itself writes nothing, so the same
// build serves stdout, a watch frame, a nil sink that only counts for --output json, and a
// test. Level is the verdict of a row or a note; output.LevelNone is a value that was only
// read, which carries no tag.
type Node struct {
	Kind  NodeKind
	Level output.Level

	// Title heads a NodeSection or a NodeGroup.
	Title string
	// Key and Value are a NodeRow's.
	Key, Value string
	// Header and Rows are a NodeTable's.
	Header []string
	Rows   []output.Row
	// Text is a NodeNote's sentence or a NodeLine's line.
	Text string
	// Nodes are the children of a NodeSection or a NodeGroup.
	Nodes []Node
}

// Build turns the report into the nodes the caller prints: one section for the engine's
// view, one per instance for the connector's, then the run-level notes. The level of every
// row follows one rule, the one solace-util reports Kubernetes by: ok is the expected
// steady state, warn is "exists, not there yet", fail is "needs intervention", and a value
// that was only read has no tag (output.LevelNone). The caller counts the tagged rows, and
// a fail row is what makes status exit 1.
func Build(r Report, view View, level Level) []Node {
	var out []Node
	if view != ViewApplication {
		out = append(out, containerSection(r, level)...)
	}
	if view != ViewContainer {
		out = append(out, applicationSections(r, level)...)
	}
	// Run-level notes last: they are about the collection, not about any one
	// instance, and an operator reads them after the facts they qualify.
	for _, n := range r.Notes {
		out = append(out, note(output.LevelWarn, n))
	}
	return out
}

// note is a sentence row. The "status:" lead-in the in-container script puts on its own
// notes is dropped: the tag says what it said.
func note(l output.Level, text string) Node {
	text = strings.TrimSpace(strings.TrimPrefix(text, prefixNote))
	return Node{Kind: NodeNote, Level: l, Text: text}
}

// row is a key and value row at level l.
func row(l output.Level, key, value string) Node {
	return Node{Kind: NodeRow, Level: l, Key: key, Value: value}
}

// rows turns a builder's pairs into untagged rows, the facts that are only read.
func rows(pairs [][2]string) []Node {
	out := make([]Node, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, row(output.LevelNone, p[0], p[1]))
	}
	return out
}

// ---- levels ------------------------------------------------------------------

// waitingNotYet are the reasons a waiting container gives while it is on its way up. Any
// other reason (CrashLoopBackOff, ImagePullBackOff, CreateContainerConfigError, ...) is an
// error that needs a person.
var waitingNotYet = map[string]bool{
	"":                  true,
	"ContainerCreating": true,
	"PodInitializing":   true,
	"Pending":           true,
}

// containerLevel is the verdict on one instance's engine facts. A container that is not
// running, is restarting, is stuck waiting with an error, or fails its own health check
// needs intervention; one that is starting, paused, not ready yet or has restarted while
// serving is only not there yet.
func containerLevel(kube bool, c *Container) output.Level {
	switch c.State {
	case StateRunning:
		switch {
		case !kube && c.Health == "unhealthy":
			return output.LevelFail
		case !kube && c.Health == "starting", kube && c.Ready == "no", c.Restarts != nil && *c.Restarts > 0:
			return output.LevelWarn
		}
		return output.LevelOK
	case StateWaiting:
		if waitingNotYet[c.Reason] {
			return output.LevelWarn
		}
		return output.LevelFail
	case StatePaused:
		return output.LevelWarn
	}
	// exited, restarting (a crash loop) and unknown
	return output.LevelFail
}

// workloadLevel is the verdict on the deployment row: none of its replicas ready needs
// intervention, fewer than wanted is not there yet.
func workloadLevel(w *Workload) output.Level {
	switch {
	case w.Desired > 0 && w.Ready == 0:
		return output.LevelFail
	case w.Ready < w.Desired:
		return output.LevelWarn
	}
	return output.LevelOK
}

// healthLevel is the verdict on a health status: UP is as expected, DOWN needs a person,
// any other word is not a verdict yet.
func healthLevel(status string) output.Level {
	switch {
	case IsUp(status):
		return output.LevelOK
	case strings.EqualFold(strings.TrimSpace(status), "DOWN"):
		return output.LevelFail
	}
	return output.LevelWarn
}

// partLevel is the verdict on one dependency of a healthy instance (a binder, a health
// component): UP is as expected and anything else is a warning, since an instance whose
// whole health is DOWN is already a fail row of its own, and a workflow that depends on a
// binder is judged by its own row.
func partLevel(status string) output.Level {
	if IsUp(status) {
		return output.LevelOK
	}
	return output.LevelWarn
}

// workflowLevel is the verdict on one workflow: a running workflow that is not connected
// needs intervention, one that is not running is a warning.
func workflowLevel(w Workflow) output.Level {
	switch {
	case w.State != "running":
		return output.LevelWarn
	case len(w.Degraded) > 0:
		return output.LevelFail
	}
	return output.LevelOK
}

// ---- container view ----------------------------------------------------------

// Column headings. Kubernetes reports readiness (its own probe verdict) where
// docker and podman report a healthcheck verdict, so the two platforms differ
// by one column rather than sharing a column that means different things.
const (
	colPodOrContainer = "NAME"
	colState          = "STATE"
	colReady          = "READY"
	colHealth         = "HEALTH"
	colRestarts       = "RESTARTS"
	colAge            = "AGE"
	colNode           = "NODE"
	colImage          = "IMAGE"
)

// containerSection is the engine's view: the table with a verdict per instance, the
// workload rows, and under the details level one group per instance. It is nil when no
// instance has engine facts.
func containerSection(r Report, level Level) []Node {
	if len(r.Instances) == 0 {
		return nil
	}
	kube := r.Platform == validate.PlatformKubernetes
	head := []string{colPodOrContainer, colState}
	if kube {
		head = append(head, colReady)
	} else {
		head = append(head, colHealth)
	}
	head = append(head, colRestarts, colAge)
	if level == LevelDetails && kube {
		head = append(head, colNode)
	}
	head = append(head, colImage)

	// The namespace has to appear somewhere: in the banner when every instance
	// shares one, or in a column of its own when they differ, which is what a
	// cluster-wide --all produces.
	sharedNS, multiNS := namespaceScope(r)
	if multiNS {
		head = append([]string{"NAMESPACE"}, head...)
	}
	var body []output.Row
	for _, inst := range r.Instances {
		c := inst.Container
		if c == nil {
			// The engine half was not collected for this instance (a query that
			// failed); its application block still reports, and the note above says
			// why, so the row is left out rather than filled with dashes.
			continue
		}
		cells := make([]string, 0, len(head))
		if multiNS {
			cells = append(cells, inst.Namespace)
		}
		cells = append(cells, inst.Name, stateCell(c))
		if kube {
			cells = append(cells, c.Ready)
		} else {
			cells = append(cells, c.Health)
		}
		cells = append(cells, restartsCell(c), c.Age)
		if level == LevelDetails && kube {
			cells = append(cells, c.Node)
		}
		cells = append(cells, c.Image)
		body = append(body, output.Row{Level: containerLevel(kube, c), Cells: cells})
	}
	if len(body) == 0 {
		return nil
	}

	nodes := []Node{{Kind: NodeTable, Header: head, Rows: body}}
	nodes = append(nodes, workloadRows(r.Workload)...)
	if level == LevelDetails {
		for _, inst := range r.Instances {
			if d := containerDetail(inst); d != nil {
				nodes = append(nodes, *d)
			}
		}
	}
	return []Node{{Kind: NodeSection, Title: Title(r.Platform, sharedNS, r.Group), Nodes: nodes}}
}

// namespaceScope decides where the namespace is reported: the one every
// instance shares, or per row when they differ. The instances are the source
// rather than the run's resolved namespace, so an explicit --pod against a pod
// whose namespace was never configured still says where that pod is.
func namespaceScope(r Report) (shared string, perRow bool) {
	seen := ""
	for _, i := range r.Instances {
		if i.Namespace == "" {
			continue
		}
		if seen == "" {
			seen = i.Namespace
			continue
		}
		if seen != i.Namespace {
			return "", true
		}
	}
	if seen == "" {
		return r.Namespace, false
	}
	return seen, false
}

// stateCell is the state column: the normalised state, qualified by the
// engine's own reason when it has one, or by the exit code when that is all
// there is. The qualifier is what turns "waiting" into something actionable.
func stateCell(c *Container) string {
	switch {
	case c.Reason != "":
		return c.State + " (" + c.Reason + ")"
	case c.ExitCode != nil && c.State != StateRunning:
		return c.State + " (" + ExitCodeText(c.ExitCode) + ")"
	default:
		return c.State
	}
}

// workloadRows are the deployment, with its verdict, and the service, which is only read.
func workloadRows(w *Workload) []Node {
	if w == nil {
		return nil
	}
	var out []Node
	if w.Deployment != "" {
		out = append(out, row(workloadLevel(w), "deployment", fmt.Sprintf("%s  %d/%d ready, %d up-to-date, %d available",
			w.Deployment, w.Ready, w.Desired, w.UpToDate, w.Available)))
	}
	if w.Service != "" {
		svc := w.Service
		if len(w.ServicePorts) > 0 {
			svc += "  " + strings.Join(w.ServicePorts, ", ")
		}
		out = append(out, row(output.LevelNone, "service", svc))
	}
	return out
}

// restartsUnknown is what a restart count that was not reported reads as: the table cell
// says unknown, the detail row all of this.
const restartsUnknown = "(unknown: systemd did not report NRestarts)"

// restartsCell is the RESTARTS cell: the count, or unknown when none was reported.
func restartsCell(c *Container) string {
	if c.Restarts == nil {
		return "unknown"
	}
	return strconv.Itoa(*c.Restarts)
}

// containerDetail is the per-instance group the details level adds under the table: the
// facts that do not fit a column, each dropped when it was not collected. An instance with
// nothing extra to say has no group at all.
func containerDetail(inst Instance) *Node {
	c := inst.Container
	if c == nil {
		return nil
	}
	var b kvBuilder
	b.add("digest", c.Digest)
	b.add("started", c.StartedAt)
	switch {
	case c.Restarts == nil:
		b.add("restarts", restartsUnknown)
	case c.RestartSource != "":
		b.add("restarts", strconv.Itoa(*c.Restarts)+" (from "+c.RestartSource+")")
	}
	b.add("cpu", resourceLine(c.CPU))
	b.add("memory", resourceLine(c.Memory))
	nodes := rows(b.pairs)
	if c.ImageExpected != "" {
		// Only ever set when it differs from what is running, so the wording can
		// state the mismatch outright rather than leaving the reader to compare.
		nodes = append(nodes, row(output.LevelWarn, "image-expected",
			c.ImageExpected+"  (env.yaml -- this instance is not running the configured image)"))
	}
	if len(c.Components) > 0 {
		ct := make([]output.Row, 0, len(c.Components))
		for _, comp := range c.Components {
			ct = append(ct, output.Row{Level: output.LevelNone, Cells: []string{comp.Kind, comp.Name, comp.Status, comp.Detail}})
		}
		nodes = append(nodes, Node{Kind: NodeGroup, Title: "components", Nodes: []Node{
			{Kind: NodeTable, Header: []string{"KIND", "NAME", "STATUS", "MOUNT"}, Rows: ct},
		}})
	}
	if len(nodes) == 0 {
		return nil
	}
	return &Node{Kind: NodeGroup, Title: inst.Name, Nodes: nodes}
}

// ---- application view --------------------------------------------------------

func applicationSections(r Report, level Level) []Node {
	var out []Node
	for _, inst := range r.Instances {
		if inst.Application == nil && inst.Error == "" {
			continue
		}
		out = append(out, Node{
			Kind:  NodeSection,
			Title: Title(r.Platform, inst.Namespace, groupOf(r, inst), inst.Name),
			Nodes: applicationNodes(inst, level),
		})
	}
	return out
}

// groupOf is the name between the namespace and the instance in a banner: the
// instance's own group when it has one (docker reads the compose project back
// off the container itself), else the run's (the kubernetes deployment every
// discovered pod belongs to).
func groupOf(r Report, inst Instance) string {
	if inst.Group != "" {
		return inst.Group
	}
	return r.Group
}

func applicationNodes(inst Instance, level Level) []Node {
	var nodes []Node
	app := inst.Application
	if app != nil {
		// The leader-election state is an answer, not a verdict: a standby is as healthy
		// as the active instance, so it carries no tag.
		var b kvBuilder
		b.add("leader-election mode", app.LeaderElectionMode)
		b.add("leader-election state", app.LeaderElectionState)
		nodes = append(nodes, rows(b.pairs)...)
		if app.Health != "" {
			nodes = append(nodes, row(healthLevel(app.Health), "health", app.Health))
		}
		// The raw document is the only explanation an older script gives. Once
		// its binders are read into the connections block, which names the
		// failing one and its error, the document is detail.
		// A document printed in full below makes the one-line copy redundant.
		var d kvBuilder
		if app.HealthDocument == nil && (level == LevelDetails || len(app.Connections) == 0) {
			d.add("health-detail", app.HealthDetail)
		}
		if level == LevelDetails {
			d.add("uptime", app.Uptime)
			d.add("version", app.Version)
			d.add("java", app.Java)
			d.add("config", app.Config)
			d.add("heap", resourceLine(app.Heap))
		}
		nodes = append(nodes, rows(d.pairs)...)
		nodes = append(nodes, connectionsGroup(app.Connections, level)...)
		if level == LevelDetails && len(app.HealthComponents) > 0 {
			g := Node{Kind: NodeGroup, Title: "health components"}
			for _, hc := range app.HealthComponents {
				g.Nodes = append(g.Nodes, row(partLevel(hc.Status), hc.Name, hc.Status))
			}
			nodes = append(nodes, g)
		}
		nodes = append(nodes, workflowsGroup(app.Workflows)...)
		nodes = append(nodes, healthDocument(app.HealthDocument)...)
		for _, n := range app.Notes {
			nodes = append(nodes, note(output.LevelWarn, n))
		}
	}
	if inst.Error != "" {
		// The failure is a row under this instance's own heading, with the
		// container facts above it, rather than a bare line on stderr with nothing
		// to explain it. An install the operator declined is a skip: it was a
		// choice, and the report says what it lacks.
		l := output.LevelFail
		if inst.Skipped {
			l = output.LevelSkip
		}
		nodes = append(nodes, note(l, inst.Error))
	}
	return nodes
}

// workflowsGroup is one row per workflow, keyed by its id, with the binders and bindings
// that are not UP after its state.
func workflowsGroup(wfs []Workflow) []Node {
	if len(wfs) == 0 {
		return nil
	}
	g := Node{Kind: NodeGroup, Title: "workflows"}
	for _, w := range wfs {
		val := w.State
		if len(w.Degraded) > 0 {
			parts := make([]string, 0, len(w.Degraded))
			for _, d := range w.Degraded {
				parts = append(parts, d.Name+": "+d.Status)
			}
			val += " (" + strings.Join(parts, ", ") + ")"
		}
		g.Nodes = append(g.Nodes, row(workflowLevel(w), w.ID, val))
	}
	return []Node{g}
}

// healthDocument prints the health document in full, indented as JSON
// under its own header, so status --raw shows exactly what the instance
// answered. A document that cannot be indented is printed as it came. These are
// lines of the document, not rows of the report, so they go through Line and keep
// their indent.
func healthDocument(doc json.RawMessage) []Node {
	if len(doc) == 0 {
		return nil
	}
	var buf bytes.Buffer
	text := string(doc)
	if json.Indent(&buf, doc, "", "  ") == nil {
		text = buf.String()
	}
	out := []Node{{Kind: NodeLine, Text: "       health document"}}
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		out = append(out, Node{Kind: NodeLine, Text: "         " + l})
	}
	return out
}

// connectionsGroup is one row per binder: its status and the first line of its error. At
// the basic level the group appears only when a binder is not UP and lists only those, so
// its presence is the finding and a healthy report is unchanged; the details level lists
// every binder.
func connectionsGroup(conns []Connection, level Level) []Node {
	var g Node
	for _, c := range conns {
		if c.Status == "" || (level != LevelDetails && IsUp(c.Status)) {
			continue
		}
		val := c.Status
		if c.Error != "" {
			val += "  " + c.Error
		}
		g.Nodes = append(g.Nodes, row(partLevel(c.Status), c.Name, val))
	}
	if len(g.Nodes) == 0 {
		return nil
	}
	g.Kind, g.Title = NodeGroup, "connections"
	return []Node{g}
}

// ---- json --------------------------------------------------------------------

// JSON renders the report as the --output json document: the same model the
// tables are built from, so the two can never disagree. Indented and newline
// terminated, because it is read by people as often as by programs.
//
// Notes and warnings never travel in here beyond Report.Notes -- everything
// else the run has to say goes to stderr, so stdout stays a single parseable
// document.
func JSON(r Report) (string, error) {
	r.SchemaVersion = SchemaVersion
	if r.Instances == nil {
		// An empty run is an empty list, not null: a consumer can iterate it
		// without a nil check.
		r.Instances = []Instance{}
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return "", fmt.Errorf("rendering the status report as json: %w", err)
	}
	return string(b) + "\n", nil
}
