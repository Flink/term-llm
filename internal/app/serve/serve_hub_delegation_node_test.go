package serve

import (
	"context"
	"encoding/json"
	"testing"

	servejobs "github.com/term-llm/term-llm/internal/app/serve/jobs"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/tools"
)

func TestJobsV2LLMRunnerHubDelegationContext(t *testing.T) {
	got := "unset"
	runner := servejobs.NewLLMRunner(func(ctx context.Context, cfg servejobs.LLMConfig, onEvent func(core.Event)) (servejobs.LLMExecResult, error) {
		got = tools.HubDelegationIDFromContext(ctx)
		return servejobs.LLMExecResult{}, nil
	}, jobsLLMHost{})
	job := jobsV2Job{
		RunnerConfig: json.RawMessage(`{"agent_name":"developer","instructions":"x","cwd":"/tmp"}`),
		Labels:       json.RawMessage(`{"hub_delegation":{"id":"dlg_label"}}`),
	}
	if _, err := runner.Run(context.Background(), job, nil); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got != "dlg_label" {
		t.Fatalf("delegation id in tool context = %q, want dlg_label", got)
	}

	job.Labels = nil
	if _, err := runner.Run(context.Background(), job, nil); err != nil {
		t.Fatalf("Run without labels: %v", err)
	}
	if got != "" {
		t.Fatalf("delegation id without labels = %q, want empty", got)
	}
}
