package store

import (
	"fmt"
	"os"
	"strings"

	"github.com/r9s-ai/open-next-router/onr-core/pkg/keystore"
	"github.com/r9s-ai/open-next-router/pkg/config"
	"gopkg.in/yaml.v3"
)

// LoadConfigIfExists returns nil, nil when path is empty; otherwise it returns a non-nil config on success.
func LoadConfigIfExists(path string) (*config.Config, error) { return loadConfigIfExists(path) }

// LoadOrInitKeysDoc returns a non-nil YAML document on success.
func LoadOrInitKeysDoc(path string) (*yaml.Node, error) { return loadOrInitKeysDoc(path) }

// LoadOrInitModelsDoc returns a non-nil YAML document on success.
func LoadOrInitModelsDoc(path string) (*yaml.Node, error) { return loadOrInitModelsDoc(path) }

// EncodeYAML serialises doc to YAML bytes using 2-space indentation. doc must be non-nil.
func EncodeYAML(doc *yaml.Node) ([]byte, error) { return encodeYAML(doc) }

// WriteAtomic writes data to path atomically via a .tmp file rename.
// When backup is true a timestamped backup copy is created if path already exists.
// path is TrimSpace'd; returns an error when empty.
func WriteAtomic(path string, data []byte, backup bool) error {
	return writeAtomic(path, data, backup)
}

// ResolveDataPaths resolves the keys and models file paths from the explicit overrides or
// the config (cfg may be nil). keysPath and modelsPath are TrimSpace'd; when empty each
// falls back to the cfg value or "./keys.yaml" / "./models.yaml" respectively.
func ResolveDataPaths(cfg *config.Config, keysPath, modelsPath string) (string, string) {
	kp := strings.TrimSpace(keysPath)
	mp := strings.TrimSpace(modelsPath)
	if kp == "" {
		if cfg != nil && strings.TrimSpace(cfg.Keys.File) != "" {
			kp = strings.TrimSpace(cfg.Keys.File)
		} else {
			kp = "./keys.yaml"
		}
	}
	if mp == "" {
		if cfg != nil && strings.TrimSpace(cfg.Models.File) != "" {
			mp = strings.TrimSpace(cfg.Models.File)
		} else {
			mp = "./models.yaml"
		}
	}
	return kp, mp
}

// ResolveMasterKey returns the master API key from cfg.Auth.APIKey when non-empty,
// otherwise falls back to the ONR_API_KEY environment variable. cfg may be nil.
// The returned value is TrimSpace'd.
func ResolveMasterKey(cfg *config.Config) string {
	if cfg != nil && strings.TrimSpace(cfg.Auth.APIKey) != "" {
		return strings.TrimSpace(cfg.Auth.APIKey)
	}
	return strings.TrimSpace(os.Getenv("ONR_API_KEY"))
}

func ValidateKeysDoc(doc *yaml.Node) error   { return validateKeysDoc(doc) }
func ValidateModelsDoc(doc *yaml.Node) error { return validateModelsDoc(doc) }

// EncryptKeysDocValues encrypts all plain-text "value" fields in the providers and
// access_keys sections of doc using keystore.Encrypt. Already-encrypted values (prefix "ENC[")
// are skipped. Returns the count of newly encrypted fields. doc must be non-nil.
func EncryptKeysDocValues(doc *yaml.Node) (int, error) {
	changed := 0
	pm, err := providersMap(doc)
	if err != nil {
		return 0, err
	}
	for i := 0; i+1 < len(pm.Content); i += 2 {
		providerNode := pm.Content[i+1]
		if providerNode == nil || providerNode.Kind != yaml.MappingNode {
			continue
		}
		keysNode, ok := mappingGet(providerNode, "keys")
		if !ok || keysNode == nil || keysNode.Kind != yaml.SequenceNode {
			continue
		}
		for _, it := range keysNode.Content {
			c, err := encryptValueFieldIfNeeded(it)
			if err != nil {
				return 0, err
			}
			changed += c
		}
	}

	aks, err := accessKeysSeq(doc)
	if err != nil {
		return 0, err
	}
	for _, it := range aks.Content {
		c, err := encryptValueFieldIfNeeded(it)
		if err != nil {
			return 0, err
		}
		changed += c
	}
	return changed, nil
}

// encryptValueFieldIfNeeded encrypts the "value" scalar field of item when it is a non-empty
// plain-text value (not already prefixed with "ENC["). Returns (1, nil) when encrypted,
// (0, nil) when skipped. item may be nil (returns 0, nil).
func encryptValueFieldIfNeeded(item *yaml.Node) (int, error) {
	if item == nil || item.Kind != yaml.MappingNode {
		return 0, nil
	}
	v, ok := mappingGet(item, "value")
	if !ok || v == nil {
		return 0, nil
	}
	raw := strings.TrimSpace(v.Value)
	if raw == "" || strings.HasPrefix(raw, "ENC[") {
		return 0, nil
	}
	enc, err := keystore.Encrypt(raw)
	if err != nil {
		return 0, fmt.Errorf("encrypt value failed: %w", err)
	}
	v.Kind = yaml.ScalarNode
	v.Tag = "!!str"
	v.Value = enc
	return 1, nil
}
