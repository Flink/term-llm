package widgetweb

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/widgets"
)

// HandleIndex serves a simple HTML index page listing all widgets.
func (s *Endpoints) HandleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/widgets" && r.URL.Path != "/widgets/" {
		http.NotFound(w, r)
		return
	}
	s.Manager.ServeIndex(w)
}

// HandleProxy proxies requests to the appropriate widget process.
// Path: /widgets/<mount>/...
func (s *Endpoints) HandleProxy(host Host, w http.ResponseWriter, r *http.Request) {
	// Strip leading /widgets/ to get "mount/rest..."
	rest := strings.TrimPrefix(r.URL.Path, "/widgets/")
	if rest == "" {
		// /widgets/ with no mount - redirect to index
		http.Redirect(w, r, host.WidgetsBasePath()+"/widgets", http.StatusTemporaryRedirect)
		return
	}

	parts := strings.SplitN(rest, "/", 2)
	mount := parts[0]
	if mount == "" {
		http.NotFound(w, r)
		return
	}

	// /widgets/<mount> (no trailing slash) → redirect so relative asset URLs work.
	if len(parts) == 1 {
		http.Redirect(w, r, host.WidgetsBasePath()+"/widgets/"+mount+"/", http.StatusTemporaryRedirect)
		return
	}

	// Build the widget-relative path: "/" + everything after "mount/"
	widgetPath := "/" + parts[1]

	// Rewrite request path to the widget-relative path before proxying.
	r2 := r.Clone(r.Context())
	r2.URL.Path = widgetPath
	if r2.URL.RawPath != "" {
		rawRest := strings.TrimPrefix(r.URL.RawPath, "/widgets/"+mount)
		if rawRest == "" || rawRest == "/" {
			rawRest = "/"
		} else if !strings.HasPrefix(rawRest, "/") {
			rawRest = "/" + rawRest
		}
		r2.URL.RawPath = rawRest
	}

	s.Manager.Proxy(mount, w, r2)
}

// HandleReload handles POST /admin/widgets/reload.
func (s *Endpoints) HandleReload(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	errs := s.Manager.Reload()
	type result struct {
		OK     bool     `json:"ok"`
		Errors []string `json:"errors,omitempty"`
	}
	res := result{OK: len(errs) == 0}
	for _, e := range errs {
		res.Errors = append(res.Errors, e.Error())
	}
	wire.WriteJSON(w, http.StatusOK, res)
}

// Endpoints owns widget HTTP operations around a process manager.
type Endpoints struct{ Manager *widgets.Manager }

// Host supplies the externally visible base path for proxy redirects.
type Host interface{ WidgetsBasePath() string }

type StatusResponse struct {
	Widgets    []widgets.WidgetStatus `json:"widgets"`
	LoadErrors []string               `json:"load_errors,omitempty"`
}

func (s *Endpoints) Status() StatusResponse {
	resp := StatusResponse{Widgets: make([]widgets.WidgetStatus, 0)}
	if s.Manager == nil {
		return resp
	}
	resp.Widgets = s.Manager.Status()
	for _, err := range s.Manager.LoadErrors() {
		resp.LoadErrors = append(resp.LoadErrors, err.Error())
	}
	return resp
}

// HandleStatus handles GET /admin/widgets/status.
func (s *Endpoints) HandleStatus(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	wire.WriteJSON(w, http.StatusOK, s.Status())
}

// HandleStop handles POST /admin/widgets/stop.
func (s *Endpoints) HandleStop(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	s.Manager.StopAll()
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprint(w, `{"ok":true}`)
}

// HandleAction handles POST /admin/widgets/<mount>/stop, /disable
// and /enable.
func (s *Endpoints) HandleAction(w http.ResponseWriter, r *http.Request) {
	mount, action, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/admin/widgets/"), "/")
	if mount == "" || (action != "stop" && action != "enable" && action != "disable") {
		http.NotFound(w, r)
		return
	}
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	var err error
	if action == "stop" {
		err = s.Manager.StopMount(mount)
	} else {
		err = s.Manager.SetDisabled(mount, action == "disable")
	}
	var warning string
	var stopErr *widgets.DisableStopError
	switch {
	case err == nil:
	case errors.As(err, &stopErr):
		warning = stopErr.Error()
	case errors.Is(err, widgets.ErrNotFound):
		http.Error(w, err.Error(), http.StatusNotFound)
		return
	default:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	wire.WriteJSON(w, http.StatusOK, struct {
		StatusResponse
		OK      bool   `json:"ok"`
		Warning string `json:"warning,omitempty"`
	}{StatusResponse: s.Status(), OK: true, Warning: warning})
}
