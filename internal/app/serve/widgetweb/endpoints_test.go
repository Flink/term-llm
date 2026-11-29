package widgetweb

import (
	"github.com/term-llm/term-llm/internal/widgets"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWidgetIndexUsesProxyPortableLinks(t *testing.T) {
	dir := t.TempDir()
	widgetDir := filepath.Join(dir, "example")
	if err := os.Mkdir(widgetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	manifest := "title: Example\nmount: example\ncommand: [\"echo\", \"$PORT\"]\n"
	if err := os.WriteFile(filepath.Join(widgetDir, "widget.yaml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	manager := widgets.NewManager(dir, "/ui")
	defer manager.Close()
	srv := &Endpoints{Manager: manager}

	rec := httptest.NewRecorder()
	srv.HandleIndex(rec, httptest.NewRequest(http.MethodGet, "/widgets", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body=%q", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if !strings.Contains(body, `href="widgets/example/"`) {
		t.Fatalf("index missing relative widget link: %s", body)
	}
	if strings.Contains(body, `href="/ui/widgets/example/"`) {
		t.Fatalf("index baked in node-local base path: %s", body)
	}
	if err := manager.SetDisabled("example", true); err != nil {
		t.Fatal(err)
	}
	rec = httptest.NewRecorder()
	srv.HandleIndex(rec, httptest.NewRequest(http.MethodGet, "/widgets", nil))
	body = rec.Body.String()
	if !strings.Contains(body, "<td>disabled</td>") || strings.Contains(body, `href="widgets/example/"`) {
		t.Fatalf("disabled widget should be listed without a launch link: %s", body)
	}
}
