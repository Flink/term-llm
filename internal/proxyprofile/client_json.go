package proxyprofile

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"strings"
)

const maxClientProviderJSONDepth = 32

// ParseClientProviderJSON strictly decodes and validates a single provider's
// client config JSON object. It requires a single JSON object (distinguishing
// empty {} from missing/null input), exact allowlisted field names (no case
// folding), no duplicate keys at any level, no trailing data, the same
// semantic Validate checks as YAML, and a 64 KiB cap on the canonical YAML.
func ParseClientProviderJSON(data []byte) (ClientProviderConfig, error) {
	var cfg ClientProviderConfig
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return cfg, fmt.Errorf("provider config JSON must be an object")
	}
	if err := validateClientProviderJSONStructure(trimmed); err != nil {
		return cfg, err
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&cfg); err != nil {
		return cfg, fmt.Errorf("invalid provider config JSON: %w", err)
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return cfg, fmt.Errorf("unexpected trailing data in provider config JSON")
	}
	if err := cfg.Validate(); err != nil {
		return cfg, err
	}
	rendered, err := MarshalClientProviderYAML(cfg)
	if err != nil {
		return cfg, err
	}
	if len(rendered) > MaxClientProviderYAMLBytes {
		return cfg, fmt.Errorf("provider config YAML exceeds 64 KiB")
	}
	return cfg, nil
}

func validateClientProviderJSONStructure(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid provider config JSON: %w", err)
	}
	if tok != json.Delim('{') {
		return fmt.Errorf("provider config JSON must be an object")
	}
	if err := validateJSONStructBody(dec, reflect.TypeFor[ClientProviderConfig](), "", 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return fmt.Errorf("unexpected trailing data in provider config JSON")
	}
	return nil
}

func validateJSONStructBody(dec *json.Decoder, target reflect.Type, path string, depth int) error {
	if depth > maxClientProviderJSONDepth {
		return fmt.Errorf("provider config JSON exceeds maximum nesting depth")
	}
	allowed := structJSONFieldTypes(target)
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid provider config JSON: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return fmt.Errorf("invalid provider config JSON: expected object key")
		}
		fullPath := joinSchemaPath(path, key)
		if seen[key] {
			return fmt.Errorf("duplicate JSON key %q", fullPath)
		}
		seen[key] = true
		if depth == 0 && forbiddenLocalProviderFields[key] {
			return fieldErr(key, "field %q is not allowed in proxy provider config (secrets, endpoints, env, and enablement are managed by the proxy route)", key)
		}
		fieldType, ok := allowed[key]
		if !ok {
			return fmt.Errorf("unknown field %q", fullPath)
		}
		if err := validateJSONValue(dec, fieldType, fullPath, depth+1); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid provider config JSON: %w", err)
	}
	if tok != json.Delim('}') {
		return fmt.Errorf("invalid provider config JSON: expected closing brace")
	}
	return nil
}

func validateJSONValue(dec *json.Decoder, target reflect.Type, path string, depth int) error {
	if depth > maxClientProviderJSONDepth {
		return fmt.Errorf("provider config JSON exceeds maximum nesting depth")
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid provider config JSON: %w", err)
	}
	elem := target
	if elem.Kind() == reflect.Pointer {
		elem = elem.Elem()
	}
	if elem == reflect.TypeFor[ClientModelEntry]() {
		return validateJSONModelEntry(dec, tok, path, depth)
	}
	if tok == nil {
		return nil
	}
	switch elem.Kind() {
	case reflect.Struct:
		if tok != json.Delim('{') {
			return fmt.Errorf("field %q must be an object", path)
		}
		return validateJSONStructBody(dec, elem, path, depth)
	case reflect.Slice:
		if tok != json.Delim('[') {
			return fmt.Errorf("field %q must be an array", path)
		}
		return validateJSONSliceBody(dec, elem.Elem(), path, depth)
	case reflect.Map:
		if tok != json.Delim('{') {
			return fmt.Errorf("field %q must be an object", path)
		}
		return validateJSONMapBody(dec, elem.Elem(), path, depth)
	default:
		if tok == json.Delim('{') || tok == json.Delim('[') {
			return fmt.Errorf("invalid value for field %q", path)
		}
		return nil
	}
}

func validateJSONModelEntry(dec *json.Decoder, tok json.Token, path string, depth int) error {
	switch tok.(type) {
	case string:
		return nil
	case json.Delim:
		if tok == json.Delim('{') {
			return validateJSONStructBody(dec, reflect.TypeFor[ClientModelEntry](), path, depth)
		}
	}
	return fmt.Errorf("model entry must be a string or object")
}

func validateJSONSliceBody(dec *json.Decoder, elemType reflect.Type, path string, depth int) error {
	for i := 0; dec.More(); i++ {
		elemPath := fmt.Sprintf("%s[%d]", path, i)
		if err := validateJSONValue(dec, elemType, elemPath, depth+1); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid provider config JSON: %w", err)
	}
	if tok != json.Delim(']') {
		return fmt.Errorf("invalid provider config JSON: expected closing bracket")
	}
	return nil
}

func validateJSONMapBody(dec *json.Decoder, elemType reflect.Type, path string, depth int) error {
	seen := make(map[string]bool)
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return fmt.Errorf("invalid provider config JSON: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return fmt.Errorf("invalid provider config JSON: expected object key")
		}
		entryPath := joinSchemaPath(path, key)
		if seen[key] {
			return fmt.Errorf("duplicate JSON key %q", entryPath)
		}
		seen[key] = true
		if err := validateJSONValue(dec, elemType, entryPath, depth+1); err != nil {
			return err
		}
	}
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid provider config JSON: %w", err)
	}
	if tok != json.Delim('}') {
		return fmt.Errorf("invalid provider config JSON: expected closing brace")
	}
	return nil
}

func structJSONFieldTypes(t reflect.Type) map[string]reflect.Type {
	out := make(map[string]reflect.Type, t.NumField())
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := jsonTagName(f)
		if name == "" {
			continue
		}
		out[name] = f.Type
	}
	return out
}

func jsonTagName(f reflect.StructField) string {
	tag := f.Tag.Get("json")
	if tag == "" || tag == "-" {
		return ""
	}
	name, _, _ := strings.Cut(tag, ",")
	if name == "" || name == "-" {
		return ""
	}
	return name
}

func joinSchemaPath(prefix, key string) string {
	if prefix == "" {
		return key
	}
	return prefix + "." + key
}
