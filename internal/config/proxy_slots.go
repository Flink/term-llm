package config

import "github.com/term-llm/term-llm/internal/proxyprofile"

func (c *Config) resolveProxySlots(file *fileSettings, defaults map[string]proxyDiscoveredDefault, served map[proxyDiscoveredDefault]proxyprofile.Profile) {
	c.Classify.proxyDefault = proxyClassifyDefault{}
	for _, slot := range []struct {
		name, key, builtin string
		selector           *string
	}{
		{"search", "search.provider", DefaultSearchProvider, &c.Search.Provider},
		{"fetch", "search.fetch_provider", DefaultSearchFetchProvider, &c.Search.FetchProvider},
		{"image", "image.provider", DefaultImageProvider, &c.Image.Provider},
		{"audio", "audio.provider", DefaultAudioProvider, &c.Audio.Provider},
		{"music", "music.provider", DefaultMusicProvider, &c.Music.Provider},
		{"classify", "classify.default_provider", ClassifyProviderTypeSafe, &c.Classify.DefaultProvider},
		{"transcription", "transcription.provider", DefaultTranscriptionProvider, &c.Transcription.Provider},
	} {
		if file != nil && file.has(slot.key) || file == nil && *slot.selector != "" && *slot.selector != slot.builtin {
			continue
		}
		route := defaults[slot.name]
		if d := served[route].DefaultSelector(route.Provider, slot.name); d != "" {
			*slot.selector = d
			if slot.name == "classify" {
				if b, ok := c.Classify.proxyBindings[d]; ok && b.provider == route.Provider && b.route == route.Route && b.endpoint != "" {
					c.Classify.proxyDefault = proxyClassifyDefault{
						selector: d,
						provider: b.provider,
						route:    b.route,
						endpoint: b.endpoint,
						token:    b.token,
					}
				}
			}
			continue
		}
		*slot.selector = slot.builtin
		if slot.name != "search" && slot.name != "fetch" {
			continue
		}
		choices := map[string]bool{}
		for _, p := range served {
			if v := p.Slots[slot.name]; v != "" {
				choices[v] = true
			}
		}
		if len(choices) == 1 {
			for v := range choices {
				*slot.selector = v
			}
		}
	}
}
