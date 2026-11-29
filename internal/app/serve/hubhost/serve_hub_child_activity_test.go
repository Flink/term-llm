package hubhost

import (
	"testing"

	"github.com/term-llm/term-llm/internal/hub"
)

func TestHubNodeSessionsCountsActiveChildrenOnce(t *testing.T) {
	srv := &hubServer{}
	view := srv.buildHubNodeSessionsView(hub.Node{ID: "node"}, []hubNodeSessionStatus{
		{ID: "child-only", ActiveChildren: true},
		{ID: "both", ActiveRun: true, ActiveChildren: true},
		{ID: "idle"},
	})
	if view.ActiveCount != 2 || len(view.Active) != 2 {
		t.Fatalf("active sessions = %+v", view)
	}
	if !view.Active[0].ActiveChildren || view.Active[0].ActiveRun {
		t.Fatalf("child-only activity was conflated with a parent response: %+v", view.Active[0])
	}
}
