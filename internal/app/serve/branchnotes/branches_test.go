package branchnotes

import (
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/session"
	"testing"
)

func TestWebBranchTreePointsIncludeEveryVisibleUserMessage(t *testing.T) {
	message := func(id int64, sequence int, value core.Message) session.Message {
		result := *session.NewMessage("source", value, sequence)
		result.ID = id
		return result
	}
	messages := []session.Message{
		message(10, 0, core.UserText("first request")),
		message(20, 1, core.AssistantText("first answer")),
		message(30, 2, core.ToolResultMessage("call-1", "read_file", "done", nil)),
		message(40, 3, core.UserText("second request")),
		message(50, 4, core.UserText("consecutive correction")),
		message(60, 5, core.AssistantText("second answer")),
		message(70, 6, core.UserText("third request")),
		message(80, 7, core.UserText("hidden compaction duplicate")),
	}
	messages[len(messages)-1].CompactionTail = true

	points := BranchTreePoints(messages, 0)
	if len(points) != 4 {
		t.Fatalf("branch points = %#v, want one for each of 4 visible user messages", points)
	}
	wantIDs := []int64{10, 40, 50, 70}
	wantAnchors := []int64{0, 20, 20, 60}
	for i, point := range points {
		if point.MessageID != wantIDs[i] || point.AnchorMessageID != wantAnchors[i] || point.Role != string(core.RoleUser) || point.Prefill == "" {
			t.Fatalf("branch point %d = %#v, want message %d anchored at %d", i, point, wantIDs[i], wantAnchors[i])
		}
	}
}

func TestActiveWebBranchSafetyAcceptsPublishedCompletedToolBoundary(t *testing.T) {
	const responseID = "resp-moving-boundary"
	messages := []session.Message{
		{ID: 1, Sequence: 0, Role: core.RoleUser},
		{ID: 2, Sequence: 1, Role: core.RoleAssistant, ResponseID: responseID},
		{ID: 3, Sequence: 2, Role: core.RoleTool, ResponseID: responseID},
		{ID: 4, Sequence: 3, Role: core.RoleAssistant, ResponseID: responseID},
	}
	published := ActiveRun{ResponseID: responseID, AnchorRowID: 3}
	if status := ActiveAnchorSafety(messages, published, 3); status != AnchorSafe {
		t.Fatalf("published tool boundary status = %v, want safe", status)
	}
	if status := ActiveAnchorSafety(messages, published, 4); status != AnchorUnstable {
		t.Fatalf("partial row status = %v, want unstable", status)
	}
	messages = append(messages, session.Message{ID: 5, Sequence: 4, Role: core.RoleSystem})
	if status := ActiveAnchorSafety(messages, published, 5); status != AnchorInvalid {
		t.Fatalf("system row status = %v, want invalid", status)
	}
	pruned := PruneActiveBranchOutput(messages, responseID, 3)
	if len(pruned) != 3 || pruned[len(pruned)-1].ID != 3 {
		t.Fatalf("active prefix = %#v", pruned)
	}
}
