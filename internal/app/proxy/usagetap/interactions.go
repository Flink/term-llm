package usagetap

import (
	"bytes"
	"encoding/json/jsontext"
	"io"
	"math"
)

const GeminiInteractions Protocol = "gemini_interactions"

const interactionBlockLimit = 256

type interactionsTap struct {
	json     interactionJSON
	trusted  bool
	finished bool
	usage    Usage
	meta     ResponseMetadata
}

func (p *interactionsTap) Feed(data []byte) {
	if !p.finished {
		p.json.feed(data)
	}
}

func (p *interactionsTap) Finish(complete bool) Usage {
	if p.finished {
		return p.usage
	}
	p.finished = true
	p.usage = emptyUsage()
	p.meta.State = "partial"
	if complete && !p.json.bad && !p.json.inString && p.json.depth == 0 {
		if u, m, ok := p.json.observe(p.trusted); ok {
			p.usage, p.meta = u, m
		}
	}
	p.json = interactionJSON{}
	return p.usage
}

func (p *interactionsTap) ResponseMetadata() *ResponseMetadata {
	if !p.finished {
		return nil
	}
	meta := p.meta
	if meta.Interaction != nil {
		interaction := *meta.Interaction
		meta.Interaction = &interaction
	}
	return &meta
}

func (s *interactionJSON) observe(trusted bool) (Usage, ResponseMetadata, bool) {
	u := emptyUsage()
	m := ResponseMetadata{State: "observed", Interaction: &InteractionMetadata{}}
	root, ok := s.object(jsonSpan{end: len(s.buf)}, "model", "service_tier", "status", "usage", "steps", "errors", "stream", "background")
	if !ok || !s.readInteractionUsage(root, &u) {
		return u, m, false
	}
	if !s.readInteractionOutputs(root["steps"], m.Interaction) {
		return u, m, false
	}
	if span, ok := root["status"]; ok {
		switch status := textValue(s.value(span)); status {
		case "in_progress", "requires_action", "completed", "failed", "cancelled", "incomplete", "requires_continuation":
			m.Status = status
		default:
			return u, m, false
		}
	}
	if !s.items(root["errors"], func(span jsonSpan) bool {
		m.Interaction.ErrorCount++
		return s.value(span)[0] == '{'
	}) {
		return u, m, false
	}
	if hasCounts(u) {
		u.Source = Reported
	}
	u.LyriaCompleted = trusted && m.Status == "completed" && knownLyriaModel(u.Model) &&
		(u.Tier == "" || u.Tier == "standard") && m.Interaction.AudioBlocks == 1 && m.Interaction.InlineAudioBytes > 0 && m.Interaction.ErrorCount == 0 &&
		s.absentOrFalse(root["stream"]) && s.absentOrFalse(root["background"])
	return u, m, true
}

func knownLyriaModel(model string) bool {
	return model == "lyria-3.5" || model == "lyria-3-pro-preview" || model == "lyria-3-clip-preview"
}

func (s *interactionJSON) readInteractionUsage(root map[string]jsonSpan, u *Usage) bool {
	identities := object{"model": s.value(root["model"]), "service_tier": s.value(root["service_tier"])}
	for key, field := range map[string]*string{"model": &u.Model, "service_tier": &u.Tier} {
		if len(identities[key]) == 0 {
			continue
		}
		label, invalid := responseIdentity(identities, key, 128)
		if invalid || label == "" {
			return false
		}
		*field = label
	}
	if s.absentOrNull(root["usage"]) {
		return true
	}
	fields, ok := s.object(root["usage"], "total_input_tokens", "total_output_tokens", "total_tokens", "total_cached_tokens", "total_thought_tokens")
	if !ok {
		return false
	}
	for key, dst := range map[string]*int64{
		"total_input_tokens": &u.Input, "total_output_tokens": &u.Output,
		"total_tokens": &u.Total, "total_cached_tokens": &u.CachedInput, "total_thought_tokens": &u.Reasoning,
	} {
		if span, ok := fields[key]; ok {
			*dst = count(object{key: s.value(span)}, key)
			if *dst < 0 {
				return false
			}
		}
	}
	return true
}

func (s *interactionJSON) readInteractionOutputs(steps jsonSpan, m *InteractionMetadata) bool {
	blocks := 0
	return s.items(steps, func(step jsonSpan) bool {
		fields, ok := s.object(step, "type", "content")
		stepType := textValue(s.value(fields["type"]))
		if !ok || stepType == "" {
			return false
		}
		if stepType != "model_output" {
			return true
		}
		return s.items(fields["content"], func(block jsonSpan) bool {
			blocks++
			return blocks <= interactionBlockLimit && s.readInteractionBlock(block, m)
		})
	})
}

func (s *interactionJSON) readInteractionBlock(block jsonSpan, m *InteractionMetadata) bool {
	fields, ok := s.object(block, "type", "data", "mime_type")
	blockType := textValue(s.value(fields["type"]))
	if !ok || blockType == "" {
		return false
	}
	switch blockType {
	case "text":
		m.TextBlocks++
	case "audio":
		// A second audio output makes one song ambiguous even if only one
		// of the blocks has nonempty inline data.
		m.AudioBlocks++
		span := fields["data"]
		if s.absentOrNull(span) {
			return true
		}
		if s.value(span)[0] != '"' {
			return false
		}
		n, elided := s.elided[int64(span.start)]
		if !elided {
			n = int64(len(textValue(s.value(span))))
		}
		if n <= 0 {
			return n == 0
		}
		if math.MaxInt64-m.InlineAudioBytes < n {
			return false
		}
		mimeType := audioMIMEType(s.value(fields["mime_type"]))
		if m.InlineAudioBytes == 0 {
			m.AudioMIMEType = mimeType
		} else if m.AudioMIMEType != mimeType {
			m.AudioMIMEType = ""
		}
		m.InlineAudioBytes += n
	}
	return true
}

func audioMIMEType(raw []byte) string {
	switch mimeType := textValue(raw); mimeType {
	case "audio/wav", "audio/mp3", "audio/aiff", "audio/aac", "audio/ogg", "audio/flac", "audio/mpeg",
		"audio/m4a", "audio/l16", "audio/opus", "audio/alaw", "audio/mulaw", "audio/webm":
		return mimeType
	default:
		return ""
	}
}

type jsonSpan struct{ start, end int }

func (s *interactionJSON) value(span jsonSpan) []byte { return s.buf[span.start:span.end] }

func (s *interactionJSON) absentOrNull(span jsonSpan) bool {
	return span.end == span.start || isJSONNull(s.value(span))
}

func (s *interactionJSON) absentOrFalse(span jsonSpan) bool {
	return span.end == span.start || bytes.Equal(s.value(span), []byte("false"))
}

// Spans point into the bounded skeleton rather than retaining Decoder views,
// which expire on the next read. ReadValue validates skipped values as well as
// projected ones, including duplicate object names.
func interactionNextValue(d *jsontext.Decoder, parent jsonSpan) (jsonSpan, bool) {
	raw, err := d.ReadValue()
	end := parent.start + int(d.InputOffset())
	return jsonSpan{start: end - len(raw), end: end}, err == nil
}

func (s *interactionJSON) object(span jsonSpan, names ...string) (map[string]jsonSpan, bool) {
	d := jsontext.NewDecoder(bytes.NewReader(s.value(span)))
	if token, err := d.ReadToken(); err != nil || token.Kind() != '{' {
		return nil, false
	}
	fields := make(map[string]jsonSpan, len(names))
	for d.PeekKind() != '}' {
		key, err := d.ReadToken()
		if err != nil || key.Kind() != '"' {
			return nil, false
		}
		name := key.String()
		v, ok := interactionNextValue(d, span)
		if !ok {
			return nil, false
		}
		for _, known := range names {
			if name == known {
				fields[known] = v
				break
			}
		}
	}
	if _, err := d.ReadToken(); err != nil {
		return nil, false
	}
	_, err := d.ReadToken()
	return fields, err == io.EOF
}

func (s *interactionJSON) items(span jsonSpan, visit func(jsonSpan) bool) bool {
	if s.absentOrNull(span) {
		return true
	}
	d := jsontext.NewDecoder(bytes.NewReader(s.value(span)))
	if token, err := d.ReadToken(); err != nil || token.Kind() != '[' {
		return false
	}
	for i := 0; d.PeekKind() != ']'; i++ {
		if i == interactionBlockLimit {
			return false
		}
		item, ok := interactionNextValue(d, span)
		if !ok || !visit(item) {
			return false
		}
	}
	_, err := d.ReadToken()
	return err == nil
}
