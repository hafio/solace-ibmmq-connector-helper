package spec

import (
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// TransformKey is where a workflow's transforms are read: the top level of a
// workflow file. The block -- source-payload:/target-payload: content types and
// an expressions: list of SpEL expressions -- is passed through verbatim to that
// workflow's solace.connector.workflows.<N>.transform, the connector's current
// transform section. It has to live in the workflow file rather than env.yaml
// because the tool numbers the workflows (by sorted file name), so only the
// file knows which <N> it becomes.
const TransformKey = "transform"

// TransformHeadersKey is the connector's earlier, header-only transform
// section, deprecated by Solace since connector 2.9.0 but still read. It is
// read in the same place as TransformKey and passed through the same way, to
// solace.connector.workflows.<N>.transform-headers, where the connector
// evaluates each transform-headers.expressions.<header> as a SpEL expression.
// The connector cannot use the two sections together.
const TransformHeadersKey = "transform-headers"

// The connector's legacy payload transform section, spelled both ways in
// Solace's documentation. The tool has never carried it -- payload transforms
// are written in a transform: block -- so either spelling is always misplaced.
const (
	TransformPayloadKey  = "transform-payload"
	TransformPayloadsKey = "transform-payloads"
)

// transformPrefix is what every spelling of a transform key starts with. A key
// beginning with it anywhere other than the two right places is almost
// certainly a transform the author meant to apply -- transform-header:,
// transform-payload:, or a transform block nested under a side. A workflow file
// decodes without KnownFields, and env.yaml's solace:, mq: and session blocks
// keep the keys they do not read as connector properties, so without this scan
// it would be dropped in silence and the connector would start without it.
const transformPrefix = "transform"

// misplacedWorkflowTransforms lists every transform-looking key in a workflow
// file except a top-level transform: or transform-headers:, as dotted paths, at
// each level a misplaced one plausibly lands: the top level, each side, the
// side's solace:/mq: block, and that block's consumer:/producer: tuning.
func misplacedWorkflowTransforms(doc *yaml.Node) []string {
	top := documentMapping(doc)
	if top == nil {
		return nil
	}
	var out []string
	out = appendTransformKeys(out, top, "", TransformKey, TransformHeadersKey)
	for _, side := range []string{"source", "target"} {
		s := mappingChild(top, side)
		out = appendTransformKeys(out, s, side+".")
		for _, system := range []string{SystemSolace, SystemMQ} {
			b := mappingChild(s, system)
			out = appendTransformKeys(out, b, side+"."+system+".")
			for _, tuning := range []string{"consumer", "producer"} {
				out = appendTransformKeys(out, mappingChild(b, tuning), side+"."+system+"."+tuning+".")
			}
		}
	}
	return out
}

// transformKey is one transform-looking key: its dotted path, the line it is
// written on, and whether the strict decode refuses it (no struct has a field
// where it is written) rather than keeping it as a connector property.
type transformKey struct {
	path   string
	line   int
	strict bool
}

// misplacedEnvTransforms is misplacedWorkflowTransforms for env.yaml, where no
// transform key belongs at all: the top level, each connection with its
// solace:/mq: block, and the inline leaderElection session. A key at the top
// level or directly under a connection is refused by the strict decode, whose
// error then carries the misplaced-transform text in place of the unknown-key
// one (envDecodeError, by the key's line); one inside a solace:, mq: or session
// block is kept as a connector property by the decode, so validate refuses it
// (Defaults.MisplacedTransforms).
func misplacedEnvTransforms(doc *yaml.Node) []transformKey {
	top := documentMapping(doc)
	if top == nil {
		return nil
	}
	out := strictKeys(appendTransformKeyLines(nil, top, ""))
	if conns := mappingChild(top, "connections"); conns != nil {
		for i := 0; i+1 < len(conns.Content); i += 2 {
			name, c := conns.Content[i].Value, deref(conns.Content[i+1])
			if c == nil || c.Kind != yaml.MappingNode {
				continue
			}
			prefix := "connections." + name + "."
			out = append(out, strictKeys(appendTransformKeyLines(nil, c, prefix))...)
			for _, system := range []string{SystemSolace, SystemMQ} {
				out = appendTransformKeyLines(out, mappingChild(c, system), prefix+system+".")
			}
		}
	}
	// The inline management session is a connection block too, read through the
	// same struct as a side, so a transform under it would vanish the same way.
	return appendTransformKeyLines(out, mappingChild(mappingChild(top, "leaderElection"), "session"), "leaderElection.session.")
}

// strictKeys marks keys as refused by the strict decode.
func strictKeys(keys []transformKey) []transformKey {
	for i := range keys {
		keys[i].strict = true
	}
	return keys
}

// MisplacedTransformText is the one message for a transform key written in
// env.yaml, where no transform is read, path being where it is written:
// validate gives it for a solace:, mq: or session block, and the strict decode
// for the top level and a connection.
func MisplacedTransformText(path string) string {
	return path + " is not read here: a transform belongs to one workflow, so write transform: (or the deprecated " +
		"transform-headers:) at the top level of each workflow file it applies to"
}

// appendTransformKeys appends prefix+key for every key of mapping m that
// starts with transformPrefix, other than the allowed ones (see
// appendTransformKeyLines).
func appendTransformKeys(out []string, m *yaml.Node, prefix string, allowed ...string) []string {
	for _, k := range appendTransformKeyLines(nil, m, prefix, allowed...) {
		out = append(out, k.path)
	}
	return out
}

// appendTransformKeyLines appends prefix+key, with the key's line, for every
// key of mapping m that starts with transformPrefix, other than the allowed
// ones -- a key merged in with << or reached through an alias included, since
// the typed decode reads those the same way. A nil or non-mapping m has none.
func appendTransformKeyLines(out []transformKey, m *yaml.Node, prefix string, allowed ...string) []transformKey {
	m = deref(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return out
	}
	for _, kv := range flattenBlock(m) {
		if k := kv.key.Value; strings.HasPrefix(k, transformPrefix) && !slices.Contains(allowed, k) {
			out = append(out, transformKey{path: prefix + k, line: kv.key.Line})
		}
	}
	return out
}

// documentMapping returns the top-level mapping of a decoded document, or nil
// when the document is empty or is not a mapping.
func documentMapping(doc *yaml.Node) *yaml.Node {
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 {
		return nil
	}
	if top := doc.Content[0]; top.Kind == yaml.MappingNode {
		return top
	}
	return nil
}

// mappingChild returns the mapping value of key in m, or nil when m is not a
// mapping, the key is absent, or its value is not a mapping. An alias is
// followed and a << merge expanded, as the typed decode does.
func mappingChild(m *yaml.Node, key string) *yaml.Node {
	m = deref(m)
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for _, kv := range flattenBlock(m) {
		if kv.key.Value == key {
			if kv.value != nil && kv.value.Kind == yaml.MappingNode {
				return kv.value
			}
			return nil
		}
	}
	return nil
}
