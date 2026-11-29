package hubhost

import (
	"path"
	"strings"
	"testing"

	"github.com/term-llm/term-llm/internal/serveui"
)

func uiBuildAsset(t *testing.T, name string) string {
	t.Helper()
	ext := path.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	for _, file := range serveui.ChatAssetManifest().Files {
		if strings.HasPrefix(file, stem+"-") && strings.HasSuffix(file, ext) && len(strings.TrimSuffix(strings.TrimPrefix(file, stem+"-"), ext)) == 8 {
			return file
		}
	}
	t.Fatalf("missing logical build asset %s", name)
	return ""
}

const requestSessionIDHeader = "X-Term-LLM-Session-ID"
