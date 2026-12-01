package requestmeta

import (
	"bytes"
	"encoding/json"
	"encoding/json/jsontext"
	"io"
)

func (s *settings) responsesServiceTier() string {
	return s.enum("service_tier", "auto", "default", "standard", "flex", "priority", "fast", "ultrafast", "scale")
}

// WebSocketCreate observes only response.create, retaining no prompt data.
// Skipped messages may contain a create but cannot provide trusted request metadata.
func WebSocketCreate(data []byte) (meta *Metadata, skipped, valid bool) {
	if len(data) > MaxBytes || !boundedDepth(data) {
		return nil, true, true
	}
	d := jsontext.NewDecoder(bytes.NewReader(data))
	s := settings{values: make(map[string]json.RawMessage), protocol: "responses_ws"}
	if s.object(d, "", false) != nil {
		return nil, false, false
	}
	if _, err := d.ReadToken(); err != io.EOF {
		return nil, false, false
	}
	var typ string
	if json.Unmarshal(s.values["type"], &typ) != nil || typ == "" {
		return nil, false, false
	}
	if typ != "response.create" {
		return nil, false, true
	}
	m := &Metadata{State: "observed", Protocol: "responses", ServiceTier: s.responsesServiceTier()}
	if s.bad {
		m.State = "invalid"
	}
	return m, false, true
}
