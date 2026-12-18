package uploadstore

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"

	"github.com/term-llm/term-llm/internal/llm/core"
)

// PartsJSONForStorage serializes transcript parts with storage-safe media.
func PartsJSONForStorage(parts []core.Part, stripImageBase64 bool) (string, error) {
	parts, err := audioPartsForStorage(parts)
	if err != nil {
		return "", err
	}
	if stripImageBase64 {
		parts = partsForStorage(parts)
	}
	data, err := json.Marshal(parts)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

func partsForStorage(parts []core.Part) []core.Part {
	var out []core.Part
	for i, part := range parts {
		switch {
		case part.Type == core.PartImage && hasImageBytes(part.ImageData) && IsUploadPath(part.ImagePath):
			image := *part.ImageData
			image.Base64 = ""
			part.ImageData = &image
		case part.Type == core.PartToolResult && part.ToolResult != nil:
			result := toolImagesForStorage(part.ToolResult)
			if result == part.ToolResult {
				continue
			}
			part.ToolResult = result
		default:
			continue
		}
		if out == nil {
			out = slices.Clone(parts)
		}
		out[i] = part
	}
	if out == nil {
		return parts
	}
	return out
}

func hasImageBytes(data *core.ToolImageData) bool {
	return data != nil && strings.TrimSpace(data.Base64) != ""
}

func toolImagesForStorage(result *core.ToolResult) *core.ToolResult {
	out := result
	for i, item := range result.ContentParts {
		if item.Type != core.ToolContentPartImageData {
			continue
		}
		// Hydration re-encodes the upload. Preserve inline spellings (e.g.
		// wrapped Base64) that would not survive that round trip exactly.
		raw, ok := decodeImageData(item.ImageData)
		if !ok || base64.StdEncoding.EncodeToString(raw) != item.ImageData.Base64 {
			continue
		}
		path, ok := verifiedImagePath(strings.TrimSpace(item.ImagePath), item.ImageData.MediaType, raw)
		if !ok {
			continue
		}
		if out == result {
			clone := *result
			clone.ContentParts = core.CloneToolContentParts(result.ContentParts)
			out = &clone
		}
		out.ContentParts[i].ImagePath = path
		out.ContentParts[i].ImageData.Base64 = ""
	}
	return out
}
