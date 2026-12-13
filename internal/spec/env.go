package spec

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strconv"
	"strings"

	"github.com/hafio/go-deploy-utility/containerart/workload"
	"github.com/hafio/go-deploy-utility/envblock"
	"gopkg.in/yaml.v3"
)

// Env is the fully parsed env.yaml: the shared connector defaults (embedded)
// plus the optional per-target deploy sections and the workflow-discovery
// config. It replaces the old split of defaults.yaml + kubernetes.yaml.
type Env struct {
	Defaults              // connections, tls, logging.level, management, security, leaderElection, solaceDefaults
	Workflows  *Workflows // discovery config (never nil after ParseEnv)
	Image      *Image     // the one image every platform deploys
	Timezone   string     // the container TZ every platform sets
	Kubernetes *Kubernetes
	Docker     *Docker
	Podman     *Podman

	// JavaOptions is the top-level javaOptions: block, nil when absent: extra
	// JVM options every platform sets through the environment.
	JavaOptions *JavaOptions

	// ExtraHosts is the top-level extraHosts: list: static host entries every
	// platform adds to the container's /etc/hosts. Nil when absent.
	ExtraHosts []ExtraHost
}

// ExtraHost is one extraHosts: entry, the module's own block: one address and
// the names that resolve to it, in the shape of a Kubernetes hostAliases item.
// IP is an IP literal, or HostGateway on docker and podman, which resolve it to
// the host.
type ExtraHost = envblock.ExtraHost

// HostGateway is the special extraHosts ip that docker and podman resolve to
// the host's address. Kubernetes has no such value: validate refuses it there,
// and every other command leaves the entry out of the manifest.
const HostGateway = workload.HostGateway

// Workflows drives which files in a folder are treated as workflows.
type Workflows struct {
	Dir         string // relative (to env.yaml) or absolute; default "."
	FilePattern string // only leading/middle/trailing '*' wildcard; default "*"
}

// rawEnv inlines the rawDefaults field set and adds the deploy sections. Only
// the top-level keys are camelCase; a key inside a block keeps the spelling of
// what it lands in.
type rawEnv struct {
	rawDefaults `yaml:",inline"`
	Workflows   *rawWorkflows `yaml:"workflows"`
	Image       *Image        `yaml:"image"`
	Timezone    string        `yaml:"timezone"`
	JavaOptions *JavaOptions  `yaml:"javaOptions"`
	ExtraHosts  []ExtraHost   `yaml:"extraHosts"`
	Kubernetes  *Kubernetes   `yaml:"kubernetes"`
	Docker      *Docker       `yaml:"docker"`
	Podman      *Podman       `yaml:"podman"`
}

type rawWorkflows struct {
	Dir         string `yaml:"dir"`
	FilePattern string `yaml:"file_pattern"`
}

// decodeEnv decodes env.yaml into v strictly: a key no struct names is an
// error, so a misspelled or retired key fails the load instead of being
// dropped in silence. An empty document, or one holding only comments, decodes
// to the zero value. Strictness stops at a custom unmarshaler, which checks
// its own keys (rawTLS, CertSources, JavaOptions); a solace: or mq: block
// keeps every key it does not name as a connector property, by design.
func decodeEnv(data []byte, v any) error {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	if err := dec.Decode(v); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	return nil
}

// unknownFieldRE is yaml.v3's line for a key the strict decode found no field
// for. It names the Go type the key was decoded into, which means nothing to
// an operator, so envDecodeError rewrites it.
var unknownFieldRE = regexp.MustCompile(`line (\d+): field (\S+) not found in type \S+`)

// typeErrorRE is yaml.v3's line for a value of the wrong kind: the line, the
// value's YAML tag and the Go type it was decoded into. It names a Go type and
// echoes the start of the value, so envDecodeError rewrites every one by its
// key (typeErrorText).
var typeErrorRE = regexp.MustCompile("line (\\d+): cannot unmarshal !!(\\w+)(?: `(?s:.*?)`)? into (\\S+)")

// blockKeys are the keys this release turned from one string into a block, each
// with the block's keys: an old one-string value fails the decode as a type
// error, which envDecodeError words as the change.
var blockKeys = []struct {
	path []string
	keys string
}{
	{[]string{"kubernetes", "libs", "download", "image"}, "registry, name and tag"},
}

// envDecodeError words a decode failure for the operator: each unknown key is
// named as a key, and the remedy follows once. A transform key at the top level
// or directly under a connection -- found by its line in data -- is told where
// a transform belongs instead (MisplacedTransformText), the same words validate
// gives one inside a solace:, mq: or session block. A key of blockKeys still
// written as one string is told it is a block now, and any other value of the
// wrong kind is named by its key and the kind the key takes (typeErrorText) --
// never by a Go type and never echoing the value.
func envDecodeError(err error, data []byte) error {
	msg := err.Error()
	if !unknownFieldRE.MatchString(msg) && !typeErrorRE.MatchString(msg) {
		return fmt.Errorf("env.yaml: %v", err)
	}
	var doc yaml.Node
	_ = yaml.Unmarshal(data, &doc) // it parsed for the typed decode that failed
	msg = typeErrorRE.ReplaceAllStringFunc(msg, func(m string) string {
		sub := typeErrorRE.FindStringSubmatch(m)
		line := sub[1]
		if text := blockKeyAt(&doc, line); text != "" {
			return "line " + line + ": " + text
		}
		return "line " + line + ": " + typeErrorText(&doc, line, "!!"+sub[2], sub[3])
	})
	transforms := misplacedEnvTransforms(&doc)
	unknown := false
	msg = unknownFieldRE.ReplaceAllStringFunc(msg, func(m string) string {
		sub := unknownFieldRE.FindStringSubmatch(m)
		line, key := sub[1], sub[2]
		if p := strictTransformAt(transforms, line, key); p != "" {
			return "line " + line + ": " + MisplacedTransformText(p)
		}
		unknown = true
		return "line " + line + ": the key " + key + " is not one this tool reads here"
	})
	if !unknown {
		return fmt.Errorf("env.yaml: %s", msg)
	}
	return fmt.Errorf("env.yaml: %s\n  A key this tool does not read is refused: check its spelling and its place "+
		"against docs/configuration.md; a key renamed or removed in this release is listed in docs/migration.md", msg)
}

// typeErrorText words a value of the wrong kind: the key path it is written
// under (keyAtLine) and the kind of value that key takes, from the Go type the
// decoder named (into), which itself is never shown, nor is the value.
func typeErrorText(doc *yaml.Node, line, tag, into string) string {
	key := "the value"
	if n, err := strconv.Atoi(line); err == nil {
		if p := keyAtLine(doc, n, tag); p != "" {
			key = p
		}
	}
	return key + " takes " + kindOfType(into)
}

// kindOfType is the kind of YAML value a Go type decodes from, in the
// operator's words: a list for a slice, a block for a map or a struct, a number,
// true or false, or text.
func kindOfType(into string) string {
	t := strings.TrimLeft(into, "*")
	switch {
	case strings.HasPrefix(t, "[]"):
		return "a list"
	case strings.HasPrefix(t, "map["):
		return "a block"
	case t == "bool":
		return "true or false"
	case t == "string":
		return "text"
	case strings.HasPrefix(t, "int"), strings.HasPrefix(t, "uint"), strings.HasPrefix(t, "float"):
		return "a number"
	default:
		return "a block"
	}
}

// keyAtLine returns the key path of the value written on line with the YAML tag
// tag -- kubernetes.service.ports[0].port, as the module's messages write a list
// entry -- the deepest when several start on that line, or "" when none does.
// An alias is matched by the value it names, and not followed further; a <<
// merge key adds no part to the path.
func keyAtLine(doc *yaml.Node, line int, tag string) string {
	best, depth := "", -1
	var walk func(n *yaml.Node, path string, d int)
	walk = func(n *yaml.Node, path string, d int) {
		if n == nil {
			return
		}
		v := deref(n)
		if v != nil && path != "" && v.Line == line && v.ShortTag() == tag && d > depth {
			best, depth = path, d
		}
		if n.Kind == yaml.AliasNode {
			return
		}
		switch n.Kind {
		case yaml.MappingNode:
			for i := 0; i+1 < len(n.Content); i += 2 {
				p := path
				if k := n.Content[i].Value; k != "<<" {
					if p != "" {
						p += "."
					}
					p += k
				}
				walk(n.Content[i+1], p, d+1)
			}
		case yaml.SequenceNode:
			for i, item := range n.Content {
				walk(item, path+"["+strconv.Itoa(i)+"]", d+1)
			}
		}
	}
	walk(documentMapping(doc), "", 0)
	return best
}

// blockKeyAt returns the message for a key of blockKeys written as one scalar
// on line, or "" when none is written there.
func blockKeyAt(doc *yaml.Node, line string) string {
	for _, b := range blockKeys {
		m := documentMapping(doc)
		for _, k := range b.path[:len(b.path)-1] {
			m = mappingChild(m, k)
		}
		if v := scalarChild(m, b.path[len(b.path)-1]); v != nil && strconv.Itoa(v.Line) == line {
			return strings.Join(b.path, ".") + " is a block in this release, with the keys " + b.keys +
				", each on a line of its own under it: docs/migration.md shows the old one-string form and the new"
		}
	}
	return ""
}

// scalarChild returns the scalar value of key in mapping m, or nil when m is
// not a mapping, the key is absent, or its value is not a scalar.
func scalarChild(m *yaml.Node, key string) *yaml.Node {
	m = deref(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for _, kv := range flattenBlock(m) {
		if kv.key.Value == key {
			if v := deref(kv.value); v != nil && v.Kind == yaml.ScalarNode {
				return v
			}
			return nil
		}
	}
	return nil
}

// strictTransformAt returns the path of the transform key the strict decode
// refused on line as key, or "" when the key on that line is not one.
func strictTransformAt(transforms []transformKey, line, key string) string {
	for _, t := range transforms {
		if t.strict && strconv.Itoa(t.line) == line && (t.path == key || strings.HasSuffix(t.path, "."+key)) {
			return t.path
		}
	}
	return ""
}

// ParseEnv decodes env.yaml strictly into an Env and fills every section's
// defaults, the ones the module's check expects filled before it runs. An
// empty/absent file yields a zero Env with default discovery (dir ".", "*").
// The ~ step on the path keys is LoadEnv's.
func ParseEnv(data []byte) (*Env, error) {
	var raw rawEnv
	if err := decodeEnv(data, &raw); err != nil {
		return nil, envDecodeError(err, data)
	}
	e := &Env{
		Defaults:    *defaultsFromRaw(raw.rawDefaults),
		Workflows:   workflowsFromRaw(raw.Workflows),
		Image:       raw.Image,
		Timezone:    raw.Timezone,
		JavaOptions: raw.JavaOptions,
		ExtraHosts:  raw.ExtraHosts,
	}
	e.Defaults.MisplacedTransforms = envTransforms(data)
	if raw.Kubernetes != nil {
		applyKubeDefaults(raw.Kubernetes)
		e.Kubernetes = raw.Kubernetes
	}
	if raw.Docker != nil {
		applyDockerDefaults(raw.Docker)
		e.Docker = raw.Docker
	}
	if raw.Podman != nil {
		applyPodmanDefaults(raw.Podman)
		e.Podman = raw.Podman
	}
	return e, nil
}

// LoadEnv is the load every command goes through: ParseEnv, then the leading
// ~ of each path key expanded with the home directory home returns
// (ExpandPaths). The module's check and the tool's own rules follow in
// validate.Run.
func LoadEnv(data []byte, home func() (string, error)) (*Env, error) {
	e, err := ParseEnv(data)
	if err != nil {
		return nil, err
	}
	if err := e.ExpandPaths(home); err != nil {
		return nil, err
	}
	return e, nil
}

// workflowsFromRaw always returns a non-nil config so callers have a dir and
// pattern to scan with even when the section is omitted.
func workflowsFromRaw(r *rawWorkflows) *Workflows {
	w := &Workflows{Dir: ".", FilePattern: "*"}
	if r != nil {
		if r.Dir != "" {
			w.Dir = r.Dir
		}
		if r.FilePattern != "" {
			w.FilePattern = r.FilePattern
		}
	}
	return w
}
