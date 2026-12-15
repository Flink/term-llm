package proxyprofile

import (
	"fmt"
	"reflect"
)

const (
	ClientConfigScopeProvider = "provider"
	ClientConfigScopeModel    = "model"
)

// ClientConfigSchemaCatalog describes every editable client config field, its
// validation bounds, limits, and eligible provider types.
type ClientConfigSchemaCatalog struct {
	Fields            []ClientConfigFieldSchema `json:"fields"`
	Limits            ClientConfigSchemaLimits  `json:"limits"`
	EffortSuggestions []string                  `json:"effort_suggestions"`
	ProviderTypes     []string                  `json:"provider_types"`
	OwnLoopTypes      []string                  `json:"own_loop_types"`
}

// ClientConfigSchemaLimits reports structural collection caps enforced by Validate.
type ClientConfigSchemaLimits struct {
	Models           int `json:"models"`
	ReasoningEfforts int `json:"reasoning_efforts"`
	Headers          int `json:"headers"`
}

// ClientConfigFieldSchema describes a single leaf field in provider or model scope.
type ClientConfigFieldSchema struct {
	Path      string   `json:"path"`
	Scope     string   `json:"scope"`
	Kind      string   `json:"kind"`
	Category  string   `json:"category"`
	Primary   bool     `json:"primary,omitempty"`
	ProxyOnly bool     `json:"proxy_only,omitempty"`
	Tristate  bool     `json:"tristate,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	Values    []string `json:"values,omitempty"`
}

type schemaFieldKey struct {
	scope string
	path  string
}

type schemaFieldMeta struct {
	category  string
	primary   bool
	proxyOnly bool
	min       *float64
	max       *float64
	values    []string
}

func numBound(v float64) *float64 {
	return &v
}

var clientEffortSuggestions = []string{
	"none",
	"minimal",
	"low",
	"medium",
	"high",
	"xhigh",
	"max",
}

// clientSchemaMetadata supplies UI/validation metadata for every leaf field of
// ClientProviderConfig (excluding the repeatable models slice) and
// ClientModelEntry. Field kinds and tri-state behaviour are derived by
// reflecting over the Go structs rather than repeated here.
var clientSchemaMetadata = map[schemaFieldKey]schemaFieldMeta{
	// Provider defaults (primary)
	{ClientConfigScopeProvider, "type"}:              {category: "Provider defaults", primary: true},
	{ClientConfigScopeProvider, "model"}:             {category: "Provider defaults", primary: true},
	{ClientConfigScopeProvider, "context_window"}:    {category: "Provider defaults", primary: true, min: numBound(0)},
	{ClientConfigScopeProvider, "max_output_tokens"}: {category: "Provider defaults", primary: true, min: numBound(0)},

	// Models & routing
	{ClientConfigScopeProvider, "fast_model"}:     {category: "Models & routing"},
	{ClientConfigScopeProvider, "fast_provider"}:  {category: "Models & routing"},
	{ClientConfigScopeProvider, "service_tier"}:   {category: "Models & routing"},
	{ClientConfigScopeProvider, "allowed_models"}: {category: "Models & routing"},
	{ClientConfigScopeProvider, "vision_via"}:     {category: "Models & routing"},
	{ClientConfigScopeProvider, "region"}:         {category: "Models & routing"},
	{ClientConfigScopeProvider, "model_map"}:      {category: "Models & routing"},

	// Reasoning
	{ClientConfigScopeProvider, "reasoning"}:           {category: "Reasoning", values: []string{"auto", "enabled", "disabled"}},
	{ClientConfigScopeProvider, "thinking_summaries"}:  {category: "Reasoning"},
	{ClientConfigScopeProvider, "vllm_thinking_param"}: {category: "Reasoning"},
	{ClientConfigScopeProvider, "parse_reasoning"}:     {category: "Reasoning"},
	{ClientConfigScopeProvider, "include_reasoning"}:   {category: "Reasoning"},
	{ClientConfigScopeProvider, "thinking_param"}:      {category: "Reasoning"},

	// Streaming & requests
	{ClientConfigScopeProvider, "use_websocket"}:               {category: "Streaming & requests"},
	{ClientConfigScopeProvider, "use_previous_response_id"}:    {category: "Streaming & requests"},
	{ClientConfigScopeProvider, "request_encrypted_reasoning"}: {category: "Streaming & requests"},
	{ClientConfigScopeProvider, "use_native_search"}:           {category: "Streaming & requests"},
	{ClientConfigScopeProvider, "no_stream_options"}:           {category: "Streaming & requests"},
	{ClientConfigScopeProvider, "app_url"}:                     {category: "Streaming & requests"},
	{ClientConfigScopeProvider, "app_title"}:                   {category: "Streaming & requests"},

	// Responses
	{ClientConfigScopeProvider, "responses.reasoning_mode"}:                       {category: "Responses"},
	{ClientConfigScopeProvider, "responses.reasoning_context"}:                    {category: "Responses"},
	{ClientConfigScopeProvider, "responses.multi_agent.enabled"}:                  {category: "Responses"},
	{ClientConfigScopeProvider, "responses.multi_agent.max_concurrent_subagents"}: {category: "Responses", min: numBound(0)},
	{ClientConfigScopeProvider, "responses.programmatic_tool_calling.enabled"}:    {category: "Responses"},
	{ClientConfigScopeProvider, "responses.programmatic_tool_calling.tools"}:      {category: "Responses"},
	{ClientConfigScopeProvider, "responses.prompt_cache.mode"}:                    {category: "Responses"},
	{ClientConfigScopeProvider, "responses.prompt_cache.ttl"}:                     {category: "Responses"},

	// File uploads
	{ClientConfigScopeProvider, "file_upload.native_mime_types"}:     {category: "File uploads"},
	{ClientConfigScopeProvider, "file_upload.max_native_bytes"}:      {category: "File uploads", min: numBound(0)},
	{ClientConfigScopeProvider, "file_upload.text_embed_mime_types"}: {category: "File uploads"},
	{ClientConfigScopeProvider, "file_upload.max_text_embed_bytes"}:  {category: "File uploads", min: numBound(0)},

	// Sampling & local models
	{ClientConfigScopeProvider, "think"}:            {category: "Sampling & local models"},
	{ClientConfigScopeProvider, "think_level"}:      {category: "Sampling & local models"},
	{ClientConfigScopeProvider, "top_k"}:            {category: "Sampling & local models", min: numBound(0)},
	{ClientConfigScopeProvider, "min_p"}:            {category: "Sampling & local models", min: numBound(0), max: numBound(1)},
	{ClientConfigScopeProvider, "presence_penalty"}: {category: "Sampling & local models"},
	{ClientConfigScopeProvider, "num_ctx"}:          {category: "Sampling & local models", min: numBound(0)},
	{ClientConfigScopeProvider, "num_predict"}:      {category: "Sampling & local models", min: numBound(-1)},

	// Proxy-only upstream headers (primary)
	{ClientConfigScopeProvider, "headers"}: {category: "Upstream headers", primary: true, proxyOnly: true},

	// Provider stall guard (primary)
	{ClientConfigScopeProvider, "stall_guard.enabled"}:    {category: "Stall guard", primary: true},
	{ClientConfigScopeProvider, "stall_guard.shadow"}:     {category: "Stall guard", primary: true},
	{ClientConfigScopeProvider, "stall_guard.threshold"}:  {category: "Stall guard", primary: true, min: numBound(MinStallGuardThreshold), max: numBound(MaxStallGuardThreshold)},
	{ClientConfigScopeProvider, "stall_guard.max_nudges"}: {category: "Stall guard", primary: true, min: numBound(MinStallGuardNudges), max: numBound(MaxStallGuardNudges)},

	// Model primary fields
	{ClientConfigScopeModel, "id"}:                       {category: "Model", primary: true},
	{ClientConfigScopeModel, "alias"}:                    {category: "Model", primary: true},
	{ClientConfigScopeModel, "reasoning_efforts"}:        {category: "Model", primary: true},
	{ClientConfigScopeModel, "default_reasoning_effort"}: {category: "Model", primary: true},

	// Model overrides (generic controls)
	{ClientConfigScopeModel, "context_window"}:    {category: "Model overrides", min: numBound(0)},
	{ClientConfigScopeModel, "max_output_tokens"}: {category: "Model overrides", min: numBound(0)},
	{ClientConfigScopeModel, "parse_reasoning"}:   {category: "Model overrides"},
	{ClientConfigScopeModel, "include_reasoning"}: {category: "Model overrides"},
	{ClientConfigScopeModel, "thinking_param"}:    {category: "Model overrides"},
	{ClientConfigScopeModel, "vision_via"}:        {category: "Model overrides"},

	// Model stall guard (primary)
	{ClientConfigScopeModel, "stall_guard.enabled"}:    {category: "Stall guard", primary: true},
	{ClientConfigScopeModel, "stall_guard.shadow"}:     {category: "Stall guard", primary: true},
	{ClientConfigScopeModel, "stall_guard.threshold"}:  {category: "Stall guard", primary: true, min: numBound(MinStallGuardThreshold), max: numBound(MaxStallGuardThreshold)},
	{ClientConfigScopeModel, "stall_guard.max_nudges"}: {category: "Stall guard", primary: true, min: numBound(MinStallGuardNudges), max: numBound(MaxStallGuardNudges)},
}

// ClientConfigSchema returns the reflection-derived field catalog for the
// credential proxy's client config editor.
func ClientConfigSchema() ClientConfigSchemaCatalog {
	providerTypes := advertisableProviderTypes()
	ownLoopTypes := ownLoopProviderTypes()

	var fields []ClientConfigFieldSchema
	fields = appendStructSchemaFields(fields, reflect.TypeFor[ClientProviderConfig](), ClientConfigScopeProvider, "", providerTypes)
	fields = appendStructSchemaFields(fields, reflect.TypeFor[ClientModelEntry](), ClientConfigScopeModel, "", providerTypes)

	return ClientConfigSchemaCatalog{
		Fields: fields,
		Limits: ClientConfigSchemaLimits{
			Models:           maxClientProviderModels,
			ReasoningEfforts: maxClientModelReasoningEfforts,
			Headers:          maxClientProviderHeaders,
		},
		EffortSuggestions: append([]string(nil), clientEffortSuggestions...),
		ProviderTypes:     providerTypes,
		OwnLoopTypes:      ownLoopTypes,
	}
}

func advertisableProviderTypes() []string {
	var out []string
	seen := make(map[string]bool)
	for _, p := range All() {
		if p.Provider == "" || p.Gate != "" {
			continue
		}
		name := string(p.Provider)
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func ownLoopProviderTypes() []string {
	var out []string
	seen := make(map[string]bool)
	for _, p := range All() {
		if p.Provider == "" || p.Gate != "" || p.CLIRootEnv == "" {
			continue
		}
		name := string(p.Provider)
		if seen[name] {
			continue
		}
		seen[name] = true
		out = append(out, name)
	}
	return out
}

func appendStructSchemaFields(out []ClientConfigFieldSchema, t reflect.Type, scope, prefix string, providerTypes []string) []ClientConfigFieldSchema {
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name := jsonTagName(f)
		if name == "" {
			continue
		}
		if scope == ClientConfigScopeProvider && prefix == "" && name == "models" {
			// Models is surfaced as a repeatable group via scope="model".
			continue
		}
		path := joinSchemaPath(prefix, name)
		ft := f.Type
		isPtr := ft.Kind() == reflect.Pointer
		if isPtr {
			ft = ft.Elem()
		}
		if ft.Kind() == reflect.Struct {
			out = appendStructSchemaFields(out, ft, scope, path, providerTypes)
			continue
		}
		kind, tristate := schemaFieldKind(ft, isPtr)
		meta, ok := clientSchemaMetadata[schemaFieldKey{scope: scope, path: path}]
		if !ok {
			panic(fmt.Sprintf("proxyprofile: missing client schema metadata for %s.%s", scope, path))
		}
		entry := ClientConfigFieldSchema{
			Path:      path,
			Scope:     scope,
			Kind:      kind,
			Category:  meta.category,
			Primary:   meta.primary,
			ProxyOnly: meta.proxyOnly,
			Tristate:  tristate,
			Min:       cloneFloatPtr(meta.min),
			Max:       cloneFloatPtr(meta.max),
		}
		if scope == ClientConfigScopeProvider && path == "type" {
			entry.Kind = "enum"
			entry.Values = append([]string(nil), providerTypes...)
		} else if len(meta.values) > 0 {
			entry.Kind = "enum"
			entry.Values = append([]string(nil), meta.values...)
		}
		out = append(out, entry)
	}
	return out
}

func schemaFieldKind(t reflect.Type, isPtr bool) (kind string, tristate bool) {
	switch t.Kind() {
	case reflect.String:
		return "string", false
	case reflect.Bool:
		return "bool", isPtr
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "int", false
	case reflect.Float32, reflect.Float64:
		return "number", false
	case reflect.Slice:
		if t.Elem().Kind() == reflect.String {
			return "string_list", false
		}
	case reflect.Map:
		if t.Key().Kind() == reflect.String && t.Elem().Kind() == reflect.String {
			return "string_map", false
		}
	}
	panic(fmt.Sprintf("proxyprofile: unsupported client config field type %s", t))
}

func cloneFloatPtr(v *float64) *float64 {
	if v == nil {
		return nil
	}
	cp := *v
	return &cp
}
