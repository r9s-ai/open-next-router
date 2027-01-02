package store

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/models"
	"github.com/r9s-ai/open-next-router/pkg/config"
	"gopkg.in/yaml.v3"
)

// loadConfigIfExists returns nil, nil when path is empty; otherwise it returns a non-nil config on success.
func loadConfigIfExists(path string) (*config.Config, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, nil
	}
	if _, err := os.Stat(p); err != nil {
		return nil, err
	}
	return config.Load(p)
}

// loadOrInitKeysDoc returns a non-nil YAML document on success.
func loadOrInitKeysDoc(path string) (*yaml.Node, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, errors.New("missing keys path")
	}
	b, err := os.ReadFile(p) // #nosec G304 -- admin tool reads user-provided file.
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return initEmptyKeysDoc(), nil
		}
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		return initEmptyKeysDoc(), nil
	}
	ensureProvidersMap(&doc)
	return &doc, nil
}

// loadOrInitModelsDoc returns a non-nil YAML document on success.
func loadOrInitModelsDoc(path string) (*yaml.Node, error) {
	p := strings.TrimSpace(path)
	if p == "" {
		return nil, errors.New("missing models path")
	}
	b, err := os.ReadFile(p) // #nosec G304 -- admin tool reads user-provided file.
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return initEmptyModelsDoc(), nil
		}
		return nil, err
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	if doc.Kind == 0 {
		return initEmptyModelsDoc(), nil
	}
	ensureModelsMap(&doc)
	return &doc, nil
}

// initEmptyKeysDoc returns a non-nil empty keys document.
func initEmptyKeysDoc() *yaml.Node {
	doc := &yaml.Node{Kind: yaml.DocumentNode}
	m := &yaml.Node{Kind: yaml.MappingNode}
	doc.Content = []*yaml.Node{m}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "providers", Tag: "!!str"},
		&yaml.Node{Kind: yaml.MappingNode},
	)
	return doc
}

// initEmptyModelsDoc returns a non-nil empty models document.
func initEmptyModelsDoc() *yaml.Node {
	doc := &yaml.Node{Kind: yaml.DocumentNode}
	m := &yaml.Node{Kind: yaml.MappingNode}
	doc.Content = []*yaml.Node{m}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: "models", Tag: "!!str"},
		&yaml.Node{Kind: yaml.MappingNode},
	)
	return doc
}

// ensureProvidersMap guarantees that doc contains a "providers" mapping node at the root level.
// Creates the mapping when absent. doc may be nil (no-op).
func ensureProvidersMap(doc *yaml.Node) {
	if doc == nil {
		return
	}
	if doc.Kind != yaml.DocumentNode {
		return
	}
	if len(doc.Content) == 0 || doc.Content[0] == nil {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return
	}
	if _, ok := mappingGet(root, "providers"); ok {
		return
	}
	mappingSet(root, "providers", &yaml.Node{Kind: yaml.MappingNode})
}

// ensureModelsMap guarantees that doc contains a "models" mapping node at the root level.
// Creates the mapping when absent. doc may be nil (no-op).
func ensureModelsMap(doc *yaml.Node) {
	if doc == nil {
		return
	}
	if doc.Kind != yaml.DocumentNode {
		return
	}
	if len(doc.Content) == 0 || doc.Content[0] == nil {
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode}}
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return
	}
	if _, ok := mappingGet(root, "models"); ok {
		return
	}
	mappingSet(root, "models", &yaml.Node{Kind: yaml.MappingNode})
}

// encodeYAML serialises doc to YAML bytes using 2-space indentation. doc must be non-nil.
func encodeYAML(doc *yaml.Node) ([]byte, error) {
	var sb strings.Builder
	enc := yaml.NewEncoder(&sb)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		_ = enc.Close()
		return nil, err
	}
	_ = enc.Close()
	return []byte(sb.String()), nil
}

// writeAtomic writes data to path atomically via a .tmp file rename.
// When backup is true a timestamped backup copy is created if path already exists.
// path is TrimSpace'd; returns an error when empty.
func writeAtomic(path string, data []byte, backup bool) error {
	p := strings.TrimSpace(path)
	if p == "" {
		return errors.New("missing path")
	}
	dir := filepath.Dir(p)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return err
	}

	if backup {
		if _, err := os.Stat(p); err == nil {
			ts := time.Now().Format("20060102-150405")
			bpath := p + ".bak." + ts
			if err := copyFile(p, bpath); err != nil {
				return err
			}
		}
	}

	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

// copyFile copies the file at src to dst, syncing the destination before returning.
// src and dst must be non-empty readable/writable paths.
func copyFile(src, dst string) error {
	in, err := os.Open(src) // #nosec G304 -- admin tool reads user-provided file.
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	// #nosec G304 -- destination path is controlled by admin command inputs.
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	defer func() { _ = out.Close() }()
	if _, err := io.Copy(out, in); err != nil {
		return err
	}
	return out.Sync()
}

// YAML helpers (order-preserving)

// mappingGet looks up key in the YAML mapping node m and returns the associated value node.
// Returns (nil, false) when m is nil, not a mapping, or key is absent.
func mappingGet(m *yaml.Node, key string) (*yaml.Node, bool) {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil, false
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		v := m.Content[i+1]
		if k != nil && k.Value == key {
			return v, true
		}
	}
	return nil, false
}

// mappingSet upserts key → val in the YAML mapping node m, preserving existing order.
// No-op when m is nil or not a mapping. val may be nil.
func mappingSet(m *yaml.Node, key string, val *yaml.Node) {
	if m == nil || m.Kind != yaml.MappingNode {
		return
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		k := m.Content[i]
		if k != nil && k.Value == key {
			m.Content[i+1] = val
			return
		}
	}
	m.Content = append(m.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Value: key, Tag: "!!str"},
		val,
	)
}

// providersMap returns (and lazily creates) the "providers" mapping node within doc.
// doc must be a non-nil DocumentNode containing a root mapping. Returns an error when
// the document structure is invalid or "providers" exists but is not a mapping.
func providersMap(doc *yaml.Node) (*yaml.Node, error) {
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0] == nil {
		return nil, errors.New("invalid yaml doc")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("root is not mapping")
	}
	pn, ok := mappingGet(root, "providers")
	if !ok || pn == nil {
		pn = &yaml.Node{Kind: yaml.MappingNode}
		mappingSet(root, "providers", pn)
	}
	if pn.Kind != yaml.MappingNode {
		return nil, errors.New("providers is not mapping")
	}
	return pn, nil
}

// modelsMap returns (and lazily creates) the "models" mapping node within doc.
// doc must be a non-nil DocumentNode containing a root mapping. Returns an error when
// the document structure is invalid or "models" exists but is not a mapping.
func modelsMap(doc *yaml.Node) (*yaml.Node, error) {
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0] == nil {
		return nil, errors.New("invalid yaml doc")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("root is not mapping")
	}
	mn, ok := mappingGet(root, "models")
	if !ok || mn == nil {
		mn = &yaml.Node{Kind: yaml.MappingNode}
		mappingSet(root, "models", mn)
	}
	if mn.Kind != yaml.MappingNode {
		return nil, errors.New("models is not mapping")
	}
	return mn, nil
}

// accessKeysSeq returns (and lazily creates) the "access_keys" sequence node within doc.
// doc must be a non-nil DocumentNode containing a root mapping. Returns an error when
// the document structure is invalid or "access_keys" exists but is not a sequence.
func accessKeysSeq(doc *yaml.Node) (*yaml.Node, error) {
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0] == nil {
		return nil, errors.New("invalid yaml doc")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return nil, errors.New("root is not mapping")
	}
	kn, ok := mappingGet(root, "access_keys")
	if !ok || kn == nil {
		kn = &yaml.Node{Kind: yaml.SequenceNode}
		mappingSet(root, "access_keys", kn)
	}
	if kn.Kind != yaml.SequenceNode {
		return nil, errors.New("access_keys is not sequence")
	}
	return kn, nil
}

// validateKeysDoc validates the structure of a keys YAML document:
// the root must be a mapping with a "providers" mapping and an optional "access_keys" sequence.
// doc must be non-nil.
func validateKeysDoc(doc *yaml.Node) error {
	if _, err := providersMap(doc); err != nil {
		return err
	}
	if doc == nil || doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0] == nil {
		return errors.New("invalid yaml doc")
	}
	root := doc.Content[0]
	if root.Kind != yaml.MappingNode {
		return errors.New("root is not mapping")
	}
	if akn, ok := mappingGet(root, "access_keys"); ok && akn != nil && akn.Kind != yaml.SequenceNode {
		return errors.New("access_keys is not sequence")
	}
	return nil
}

// validateModelsDoc validates the structure of a models YAML document by round-tripping it
// through the models.File type. doc must be non-nil.
func validateModelsDoc(doc *yaml.Node) error {
	if _, err := modelsMap(doc); err != nil {
		return err
	}
	b, err := encodeYAML(doc)
	if err != nil {
		return err
	}
	var f models.File
	if err := yaml.Unmarshal(b, &f); err != nil {
		return err
	}
	return nil
}
