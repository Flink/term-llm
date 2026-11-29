package setup

import (
	"bytes"
	"errors"
	"io"
	"strings"

	"gopkg.in/yaml.v3"
)

var errUnsupportedConfig = errors.New("config structure is outside setup's edit scope")

// patchConfig edits YAML nodes instead of serializing the runtime config, which
// would flatten defaults and drop unknown settings. Ambiguous or shared nodes
// at either edited mapping level are not rewritten.
func patchConfig(data []byte, req applyRequest) ([]byte, bool, error) {
	doc, root, err := setupDocument(data)
	if err != nil {
		return nil, false, err
	}
	rootKeys, err := mappingKeys(root)
	if err != nil {
		return nil, false, err
	}
	if rootKeys["proxy"] != nil {
		return nil, false, errUnsupportedConfig
	}
	changed := req.Mode == "create"
	if changed {
		appendSetting(root, "provider_discovery", stringNode("config"))
	}
	if len(req.Providers) > 0 {
		added, err := addProviders(root, rootKeys["providers"], req.Providers)
		if err != nil {
			return nil, false, err
		}
		changed = changed || added
	}
	if req.DefaultProvider != nil {
		updated, err := editDefault(root, rootKeys["default_provider"], *req.DefaultProvider)
		if err != nil {
			return nil, false, err
		}
		changed = changed || updated
	}
	if !changed {
		return data, false, nil
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(doc); err != nil {
		return nil, false, err
	}
	return out.Bytes(), true, enc.Close()
}

func setupDocument(data []byte) (*yaml.Node, *yaml.Node, error) {
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err := dec.Decode(&doc); err != nil && err != io.EOF {
		return nil, nil, err
	}
	if err := dec.Decode(new(yaml.Node)); err != io.EOF {
		return nil, nil, errUnsupportedConfig
	}
	if len(doc.Content) == 0 {
		doc.Kind = yaml.DocumentNode
		doc.Content = []*yaml.Node{{Kind: yaml.MappingNode, Tag: "!!map"}}
	}
	return &doc, doc.Content[0], nil
}

func mappingKeys(node *yaml.Node) (map[string]*yaml.Node, error) {
	if node.Kind != yaml.MappingNode || node.Tag != "!!map" || node.Anchor != "" {
		return nil, errUnsupportedConfig
	}
	keys := make(map[string]*yaml.Node)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		name := strings.ToLower(key.Value)
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || keys[name] != nil {
			return nil, errUnsupportedConfig
		}
		keys[name] = node.Content[i+1]
	}
	return keys, nil
}

func addProviders(root, providers *yaml.Node, ids []string) (bool, error) {
	if providers == nil {
		providers = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
		appendSetting(root, "providers", providers)
	} else if isPlainNull(providers) {
		providers.Kind, providers.Tag, providers.Value = yaml.MappingNode, "!!map", ""
	}
	keys, err := mappingKeys(providers)
	if err != nil {
		return false, err
	}
	changed := false
	for _, id := range ids {
		existing := keys[id]
		switch {
		case existing == nil:
			appendSetting(providers, id, &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map", Style: yaml.FlowStyle})
			changed = true
		case isPlainNull(existing):
			existing.Kind, existing.Tag, existing.Value, existing.Style = yaml.MappingNode, "!!map", "", yaml.FlowStyle
			changed = true
		case existing.Kind != yaml.MappingNode && existing.Kind != yaml.AliasNode:
			return false, errUnsupportedConfig
		}
	}
	return changed, nil
}

func isPlainNull(node *yaml.Node) bool {
	return node.Kind == yaml.ScalarNode && node.Tag == "!!null" && node.Anchor == ""
}

func editDefault(root, current *yaml.Node, id string) (bool, error) {
	if current == nil {
		appendSetting(root, "default_provider", stringNode(id))
		return true, nil
	}
	if current.Kind != yaml.ScalarNode || current.Anchor != "" {
		return false, errUnsupportedConfig
	}
	if current.Tag == "!!str" && current.Value == id {
		return false, nil
	}
	current.Tag, current.Value = "!!str", id
	return true, nil
}

func appendSetting(mapping *yaml.Node, key string, value *yaml.Node) {
	mapping.Content = append(mapping.Content, stringNode(key), value)
}

func stringNode(value string) *yaml.Node {
	return &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
}
