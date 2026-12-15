package config

import (
	"fmt"
	"math"
	"path/filepath"
	"sort"
	"strings"
)

// ClassifyConfig selects a provider for the classification capability.
type ClassifyConfig struct {
	DefaultProvider string                            `mapstructure:"default_provider" yaml:"default_provider,omitempty"`
	Providers       map[string]ClassifyProviderConfig `mapstructure:"providers" yaml:"providers,omitempty"`
	proxyBindings   map[string]classifyProxyBinding
	proxyDefault    proxyClassifyDefault
}

// ClassifyProviderConfig configures a classification provider.
type ClassifyProviderConfig struct {
	Type           string `mapstructure:"type" yaml:"type,omitempty"`
	APIKey         string `mapstructure:"api_key" yaml:"api_key,omitempty"`
	Model          string `mapstructure:"model" yaml:"model,omitempty"`
	BaseURL        string `mapstructure:"base_url" yaml:"base_url,omitempty"`
	TimeoutSeconds int    `mapstructure:"timeout_seconds" yaml:"timeout_seconds,omitempty"`
	// Images selects a typesafe-type provider's image wire format: "assets"
	// (the default; TypeSafe's assets map plus its images opt-in header) or
	// "inline" (an "images" array of data URLs, as Clef and compatible System
	// One servers accept). Other provider types do not use this field.
	Images string `mapstructure:"images" yaml:"images,omitempty"`
	// Headers are sent with every direct request. For type openai,
	// OpenAI-Organization/OpenAI-Project fall back to OPENAI_ORG_ID/OPENAI_PROJECT_ID.
	// Values support ${ENV}, $(), op://, file://.
	Headers map[string]string `mapstructure:"headers" yaml:"headers,omitempty"`

	proxyBinding classifyProxyBinding
}

// Classification provider types. Built-in provider names match their type.
const (
	ClassifyProviderTypeSafe   = "typesafe"
	ClassifyProviderOpenAI     = "openai"     // OpenAI Decisions API
	ClassifyProviderCloudflare = "cloudflare" // Cloudflare Workers AI (Clef)
)

// Image formats for classify.providers.<name>.images on typesafe-type providers.
const (
	ClassifyImagesAssets = "assets" // TypeSafe assets map and opt-in header
	ClassifyImagesInline = "inline" // "images" array of data URLs
)

// classifyTypeDefaults holds each provider type's built-in settings.
type classifyTypeDefaults struct {
	model          string
	baseURL        string
	timeoutSeconds int
	// keyEnv lists environment fallbacks for api_key, used only with baseURL.
	keyEnv []string
	// models lists known models beyond the default, for completion.
	models []string
}

var classifyTypes = map[string]classifyTypeDefaults{
	ClassifyProviderTypeSafe: {
		model: DefaultTypeSafeModel, baseURL: DefaultTypeSafeBaseURL, timeoutSeconds: DefaultTypeSafeTimeoutSeconds,
		keyEnv: []string{"TYPESAFE_API_KEY"},
	},
	ClassifyProviderOpenAI: {
		model: DefaultOpenAIDecisionsModel, baseURL: DefaultOpenAIDecisionsBaseURL, timeoutSeconds: DefaultOpenAIDecisionsTimeoutSeconds,
		keyEnv: []string{"OPENAI_API_KEY"},
	},
	ClassifyProviderCloudflare: {
		model: DefaultCloudflareClassifyModel, baseURL: DefaultCloudflareClassifyBaseURL, timeoutSeconds: DefaultCloudflareClassifyTimeoutSeconds,
		keyEnv: []string{"CLOUDFLARE_API_TOKEN", "CLOUDFLARE_AUTH_TOKEN"},
		models: []string{"clef-flash"},
	},
}

// ClassifyProviderTypes returns the supported provider types, sorted.
func ClassifyProviderTypes() []string {
	types := make([]string, 0, len(classifyTypes))
	for t := range classifyTypes {
		types = append(types, t)
	}
	sort.Strings(types)
	return types
}

// ProviderNames returns local, proxy-managed and built-in classifiers.
func (c ClassifyConfig) ProviderNames() []string {
	names := ClassifyProviderTypes()
	for name := range c.Providers {
		if !isBuiltinClassifyProvider(name) {
			names = append(names, name)
		}
	}
	for name := range c.proxyBindings {
		if _, local := c.Providers[name]; !local && !isBuiltinClassifyProvider(name) {
			names = append(names, name)
		}
	}
	sort.Strings(names)
	return names
}

func isBuiltinClassifyProvider(name string) bool {
	_, ok := classifyTypes[name]
	return ok
}

// ResolveProvider selects and validates a provider without resolving credentials.
func (c ClassifyConfig) ResolveProvider(name string) (ClassifyProviderConfig, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = strings.TrimSpace(c.DefaultProvider)
	}
	if name == "" {
		name = ClassifyProviderTypeSafe
	}
	p, ok := c.Providers[name]
	p.proxyBinding = c.proxyBindings[name]
	if !ok && p.proxyBinding.provider == "" && !isBuiltinClassifyProvider(name) {
		return p, fmt.Errorf("classify provider %q is not configured", name)
	}
	p.Type = strings.TrimSpace(p.Type)
	if b := p.proxyBinding; b.provider != "" {
		if p.Type != "" && p.Type != b.backend {
			return p, fmt.Errorf("proxy classification provider %q requires classify.providers.%s.type to be %q", b.provider, name, b.backend)
		}
		p.Type = b.backend
	} else if p.Type == "" && isBuiltinClassifyProvider(name) {
		p.Type = name
	}
	defaults, ok := classifyTypes[p.Type]
	if !ok {
		return p, fmt.Errorf("classify provider %q has unsupported type %q; set classify.providers.%s.type to one of %s", name, p.Type, name, strings.Join(ClassifyProviderTypes(), ", "))
	}
	p.Images = strings.TrimSpace(p.Images)
	if err := p.validateImages(name); err != nil {
		return p, err
	}
	if p.Type == ClassifyProviderTypeSafe && p.Images == "" {
		p.Images = ClassifyImagesAssets
	}
	if strings.TrimSpace(p.Model) == "" {
		p.Model = defaults.model
	}
	if strings.TrimSpace(p.BaseURL) == "" {
		p.BaseURL = defaults.baseURL
	}
	if p.TimeoutSeconds == 0 {
		p.TimeoutSeconds = defaults.timeoutSeconds
	}
	return p, nil
}

func (p ClassifyProviderConfig) typeDefaults() classifyTypeDefaults {
	if defaults, ok := classifyTypes[strings.TrimSpace(p.Type)]; ok {
		return defaults
	}
	return classifyTypes[ClassifyProviderTypeSafe]
}

// KnownModels returns the built-in models for the provider's type, default
// first.
func (p ClassifyProviderConfig) KnownModels() []string {
	defaults := p.typeDefaults()
	return append([]string{defaults.model}, defaults.models...)
}

// DefaultTimeoutSeconds returns the built-in timeout for the provider's type.
func (p ClassifyProviderConfig) DefaultTimeoutSeconds() int { return p.typeDefaults().timeoutSeconds }

// DefaultBaseURL returns the built-in endpoint for the provider's type.
func (p ClassifyProviderConfig) DefaultBaseURL() string { return p.typeDefaults().baseURL }

func (p ClassifyProviderConfig) validateImages(name string) error {
	switch {
	case p.Images == "":
		return nil
	case p.Type != ClassifyProviderTypeSafe:
		return fmt.Errorf("classify.providers.%s.images applies only to type %s; type %s always accepts images", name, ClassifyProviderTypeSafe, p.Type)
	case p.Images != ClassifyImagesAssets && p.Images != ClassifyImagesInline:
		return fmt.Errorf("classify.providers.%s.images must be %q (TypeSafe) or %q (images array), got %q", name, ClassifyImagesAssets, ClassifyImagesInline, p.Images)
	}
	return nil
}

// ClassifyKeySpecs expands the canonical provider fields for configured aliases.
// Alias fields have runtime type defaults, not persisted built-in defaults.
func ClassifyKeySpecs(names []string) []KeySpec {
	var specs []KeySpec
	for _, name := range names {
		if name == ClassifyProviderTypeSafe {
			continue
		}
		for _, spec := range ConfigKeySpecs() {
			const prefix = "classify.providers.typesafe."
			if !strings.HasPrefix(spec.Path, prefix) {
				continue
			}
			spec.Path = "classify.providers." + name + "." + strings.TrimPrefix(spec.Path, prefix)
			spec.HasDefault = false
			spec.Default = nil
			specs = append(specs, spec)
		}
	}
	return specs
}

// Validate rejects unusable live classifier thresholds, including non-finite values.
func (c LiveClassifyConfig) Validate() error {
	for _, threshold := range []struct {
		name  string
		value float64
	}{
		{"status", c.MinConfidence.Status},
		{"new_session", c.MinConfidence.NewSession},
		{"switch_session", c.MinConfidence.SwitchSession},
		{"steer_now", c.MinConfidence.SteerNow},
		{"side", c.MinConfidence.Side},
	} {
		if math.IsNaN(threshold.value) || math.IsInf(threshold.value, 0) || threshold.value < 0 || threshold.value > 1 {
			return fmt.Errorf("live.classify.min_confidence.%s must be between 0 and 1", threshold.name)
		}
	}
	return nil
}

// Validate rejects unusable Guardian confidence thresholds, including non-finite values.
func (c GuardianClassifyConfig) Validate() error {
	if math.IsNaN(c.MinConfidence) || math.IsInf(c.MinConfidence, 0) || c.MinConfidence < 0 || c.MinConfidence > 1 {
		return fmt.Errorf("guardian.classify.min_confidence must be between 0 and 1")
	}
	return nil
}

// Enabled reports whether the classify fallback selects an LLM reviewer.
func (c GuardianFallbackConfig) Enabled() bool {
	return strings.TrimSpace(c.Provider) != "" || strings.TrimSpace(c.Model) != ""
}

// Validate rejects fallback settings that cannot take effect on the configured backend.
func (c GuardianFallbackConfig) Validate(backend string) error {
	enabled := c.Enabled()
	hasLogPath := strings.TrimSpace(c.LogPath) != ""
	if hasLogPath && !enabled {
		return fmt.Errorf("guardian.fallback.log_path requires guardian.fallback.provider or guardian.fallback.model")
	}
	if (enabled || hasLogPath) && isLLMGuardianBackend(backend) {
		return fmt.Errorf("guardian.fallback requires guardian.backend: classify")
	}
	// Escalation records contain transcript evidence, so a relative path that
	// would land in the process working directory is rejected here rather than
	// silently disabling logging at runtime. A `~` prefix is expanded later.
	if logPath := strings.TrimSpace(c.LogPath); hasLogPath && !strings.EqualFold(logPath, "off") && !strings.HasPrefix(logPath, "~") && !filepath.IsAbs(logPath) {
		return fmt.Errorf("guardian.fallback.log_path must be absolute, start with ~, or be off (got %q)", logPath)
	}
	return nil
}

// isLLMGuardianBackend reports whether a Guardian backend value means the
// default LLM reviewer, i.e. anything that is not the classify backend.
func isLLMGuardianBackend(backend string) bool {
	backend = strings.TrimSpace(backend)
	return backend == "" || backend == "llm"
}

// LiveClassifyMinConfidence configures Phase 1 gates. steer_now and side are
// accepted now for stable configuration but are always mapped to steer until
// Phase 2.
type LiveClassifyMinConfidence struct {
	Status        float64 `mapstructure:"status" yaml:"status"`
	NewSession    float64 `mapstructure:"new_session" yaml:"new_session"`
	SwitchSession float64 `mapstructure:"switch_session" yaml:"switch_session"`
	SteerNow      float64 `mapstructure:"steer_now" yaml:"steer_now"`
	Side          float64 `mapstructure:"side" yaml:"side"`
}

// LiveClassifyConfig configures the low-latency live intent router.
type LiveClassifyConfig struct {
	Provider      string                    `mapstructure:"provider" yaml:"provider,omitempty"`
	LogDecisions  bool                      `mapstructure:"log_decisions" yaml:"log_decisions"`
	LogState      bool                      `mapstructure:"log_state" yaml:"log_state"`
	MinConfidence LiveClassifyMinConfidence `mapstructure:"min_confidence" yaml:"min_confidence"`
}
