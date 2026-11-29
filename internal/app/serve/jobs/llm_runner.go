package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/term-llm/term-llm/internal/app/runtime"
	"github.com/term-llm/term-llm/internal/app/runtime/progressive"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/tools"
)

type LLMExecResult struct {
	Progressive *progressive.RunResult
}

type LLMExecutor func(ctx context.Context, cfg LLMConfig, onEvent func(core.Event)) (LLMExecResult, error)

// RunnerHost supplies the hub-owned interpretation of trusted job labels.
type RunnerHost interface {
	JobSessionName(Job) string
	JobDelegationID(json.RawMessage) string
}

// LLMRunner translates model events into durable jobs progress and results.
type LLMRunner struct {
	exec LLMExecutor
	host RunnerHost
}

func NewLLMRunner(exec LLMExecutor, host RunnerHost) *LLMRunner {
	return &LLMRunner{exec: exec, host: host}
}

func (r *LLMRunner) Run(ctx context.Context, job Job, pw ProgressWriter) (RunResult, error) {
	if r.exec == nil {
		return RunResult{}, fmt.Errorf("llm runner is not configured")
	}
	var cfg LLMConfig
	if err := json.Unmarshal(job.RunnerConfig, &cfg); err != nil {
		return RunResult{}, fmt.Errorf("invalid llm runner config: %w", err)
	}
	if strings.TrimSpace(cfg.AgentName) == "" {
		return RunResult{}, fmt.Errorf("llm runner agent_name is required")
	}
	if strings.TrimSpace(cfg.Instructions) == "" {
		return RunResult{}, fmt.Errorf("llm runner instructions is required")
	}
	// cwd is mandatory: an llm job must declare where its file/shell tools are
	// rooted rather than silently inheriting the jobs server's working directory.
	if strings.TrimSpace(cfg.Cwd) == "" {
		return RunResult{}, fmt.Errorf("llm runner cwd is required")
	}
	cfg.SessionID = cfg.EffectiveSessionID()
	if strings.TrimSpace(cfg.SessionName) == "" {
		cfg.SessionName = r.host.JobSessionName(job)
	}
	progressiveOpts := progressive.AskOptions{
		Enabled:      cfg.Progressive,
		Timeout:      time.Duration(job.TimeoutSeconds) * time.Second,
		StopWhen:     progressive.StopWhen(strings.TrimSpace(cfg.StopWhen)),
		ContinueWith: cfg.ContinueWith,
	}
	if err := progressive.ValidateAskOptions(&progressiveOpts); err != nil {
		return RunResult{}, err
	}
	// Write resolved defaults back so the exec closure can use cfg directly.
	cfg.StopWhen = string(progressiveOpts.StopWhen)
	cfg.ContinueWith = progressiveOpts.ContinueWith
	res := RunResult{SessionID: cfg.SessionID}
	// Delegated hub jobs carry their delegation id as a hub-written label;
	// surface it on the context so hub_delegate chains depth/loop tracking
	// without trusting the model to pass parent_delegation_id.
	if delegationID := r.host.JobDelegationID(job.Labels); delegationID != "" {
		ctx = tools.WithHubDelegationID(ctx, delegationID)
	}
	var output runtime.RunnerOutput
	progressTracker := progressive.NewTracker()
	execResult, err := r.exec(ctx, cfg, func(ev core.Event) {
		if ev.Type != core.EventTextDelta || !cfg.Progressive {
			output.Event(ev)
		}
		switch ev.Type {
		case core.EventToolCall:
			if ev.Tool != nil && cfg.Progressive && progressive.IsProgressTool(ev.Tool.Name) {
				progressTracker.ObserveToolCall(strings.TrimSpace(ev.Tool.ID), strings.TrimSpace(ev.Tool.Name), ev.Tool.Arguments)
			}
		case core.EventUsage:
			if ev.Use != nil {
				res.InputTokens += ev.Use.InputTokens
				res.OutputTokens += ev.Use.OutputTokens
				res.TurnCount++
				// Flush accumulated response to DB after each turn so callers can see partial output.
				if pw != nil {
					if !cfg.Progressive {
						pw("response_flush", output.Response(), nil)
					}
					pw("turn_complete", fmt.Sprintf("turn %d complete (%d in, %d out tokens)", res.TurnCount, ev.Use.InputTokens, ev.Use.OutputTokens), map[string]any{
						"turn":          res.TurnCount,
						"input_tokens":  ev.Use.InputTokens,
						"output_tokens": ev.Use.OutputTokens,
					})
				}
			}
		case core.EventToolExecStart:
			if cfg.Progressive && progressive.IsProgressTool(ev.ToolName) {
				return
			}
			if pw != nil {
				info := ev.ToolInfo
				if info == "" {
					info = ev.ToolName
				}
				pw("tool_start", fmt.Sprintf("→ %s: %s", ev.ToolName, info), map[string]any{
					"tool": ev.ToolName,
					"info": info,
					"id":   ev.ToolCallID,
				})
			}
		case core.EventToolExecEnd:
			if cfg.Progressive && progressive.IsProgressTool(ev.ToolName) {
				if commit := progressTracker.CommitToolCall(strings.TrimSpace(ev.ToolCallID), strings.TrimSpace(ev.ToolName), ev.ToolSuccess); commit != nil && pw != nil {
					message := commit.Message
					if message == "" {
						message = "progress updated"
					}
					envelope := progressive.BuildRunResult(cfg.SessionID, "", commit.Final, commit, output.Response())
					pw("progress_update", message, envelope)
				}
				return
			}
			if pw != nil {
				status := "ok"
				if !ev.ToolSuccess {
					status = "failed"
				}
				pw("tool_end", fmt.Sprintf("← %s (%s)", ev.ToolName, status), map[string]any{
					"tool":    ev.ToolName,
					"success": ev.ToolSuccess,
					"id":      ev.ToolCallID,
				})
			}
		case core.EventPhase:
			if pw != nil && ev.Text != "" {
				pw("phase", ev.Text, map[string]any{"text": ev.Text})
			}
		}
	})
	res.Thinking = output.Thinking()
	if !cfg.Progressive {
		res.Response = output.Response()
	}
	if execResult.Progressive != nil {
		if strings.TrimSpace(execResult.Progressive.SessionID) == "" {
			execResult.Progressive.SessionID = cfg.SessionID
		}
		res.ExitReason = execResult.Progressive.ExitReason
		res.Response = progressive.OutputText(*execResult.Progressive)
	}
	return res, err
}
