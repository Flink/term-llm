package jobs

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/term-llm/term-llm/internal/app/serve/wire"
	"github.com/term-llm/term-llm/internal/jobs"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/tools"
)

const queuedAgentNotificationExcerptRunes = 240

func sanitizeJobsV2LLMNotifyOriginForRequest(r *http.Request, raw json.RawMessage) json.RawMessage {
	var cfg LLMConfig
	if err := json.Unmarshal(raw, &cfg); err != nil {
		return raw
	}
	if !cfg.NotifyWhenDone && cfg.NotifyOrigin == nil {
		return raw
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		return raw
	}
	delete(obj, "notify_origin")
	if cfg.NotifyWhenDone {
		if origin := trustedQueueAgentNotifyOriginFromRequest(r); origin != nil {
			if data, err := json.Marshal(origin); err == nil {
				obj["notify_origin"] = data
			}
		}
	}
	data, err := json.Marshal(obj)
	if err != nil {
		return raw
	}
	return data
}

func trustedQueueAgentNotifyOriginFromRequest(r *http.Request) *NotifyOrigin {
	// Notify targets are trusted only from same-host runtime calls created by
	// queue_agent. Authenticated remote callers may request notify_when_done, but
	// they must not be able to choose an arbitrary session or Telegram chat.
	if r == nil || !wire.IsLoopbackRemoteAddr(r.RemoteAddr) {
		return nil
	}
	origin := strings.TrimSpace(r.Header.Get(tools.QueueAgentNotifyOriginHeader))
	switch origin {
	case tools.QueueAgentOriginWeb:
		sessionID := strings.TrimSpace(r.Header.Get(tools.QueueAgentNotifySessionIDHeader))
		if sessionID == "" {
			return nil
		}
		return &NotifyOrigin{Origin: origin, SessionID: sessionID}
	case tools.QueueAgentOriginTelegram:
		chatID, err := strconv.ParseInt(strings.TrimSpace(r.Header.Get(tools.QueueAgentNotifyTelegramChatIDHeader)), 10, 64)
		if err != nil || chatID == 0 {
			return nil
		}
		return &NotifyOrigin{Origin: origin, TelegramChatID: chatID}
	default:
		return nil
	}
}

func formatQueuedAgentDoneNotification(jobID, agentName string, status RunStatus, result RunResult, exitReason, errText string) string {
	jobID = strings.TrimSpace(jobID)
	if jobID == "" {
		jobID = "unknown"
	}
	agentName = strings.TrimSpace(agentName)
	if agentName == "" {
		agentName = "agent"
	}
	base := fmt.Sprintf("Queued job %s (%s) %s", jobID, agentName, strings.TrimSpace(string(status)))
	if detail := queuedAgentNotificationExcerpt(result, exitReason, errText); detail != "" {
		return base + ": " + detail
	}
	return base
}

func queuedAgentNotificationExcerpt(result RunResult, exitReason, errText string) string {
	candidates := []string{errText}
	if strings.TrimSpace(exitReason) != "" && strings.TrimSpace(exitReason) != jobs.ExitReasonNatural {
		candidates = append(candidates, exitReason)
	}
	candidates = append(candidates, result.Response, result.Stdout, result.Stderr, result.Thinking)
	for _, candidate := range candidates {
		if excerpt := compactNotificationExcerpt(candidate, queuedAgentNotificationExcerptRunes); excerpt != "" {
			return excerpt
		}
	}
	return ""
}

func compactNotificationExcerpt(text string, limit int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	kept := make([]string, 0, len(lines))
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(strings.ToUpper(line), "STATUS:") {
			continue
		}
		kept = append(kept, line)
	}
	text = strings.Join(kept, " ")
	text = strings.Join(strings.Fields(text), " ")
	if limit <= 0 || utf8.RuneCountInString(text) <= limit {
		return text
	}
	runes := []rune(text)
	if limit <= 1 {
		return string(runes[:limit])
	}
	return strings.TrimSpace(string(runes[:limit-1])) + "…"
}

// NotifyRunDone delivers a queued agent completion notice through host.
func NotifyRunDone(ctx context.Context, host Host, run Run, job Job, status RunStatus, result RunResult, exitReason string, truncated bool, errText string) error {
	_ = truncated
	if job.RunnerType != RunnerLLM {
		return nil
	}
	var cfg LLMConfig
	if err := json.Unmarshal(job.RunnerConfig, &cfg); err != nil {
		return nil
	}
	if !cfg.NotifyWhenDone {
		return nil
	}
	origin := cfg.NotifyOrigin
	if origin == nil {
		return nil
	}
	message := formatQueuedAgentDoneNotification(job.ID, cfg.AgentName, status, result, exitReason, errText)
	switch strings.TrimSpace(origin.Origin) {
	case tools.QueueAgentOriginWeb:
		// The excerpt above is truncated, so tell the model where the full
		// result is. The card shows this exact text.
		message += "\nFull result: call wait_for_jobs with run_ids [\"" + run.ID + "\"]."
		return host.NotifyQueuedAgentWeb(ctx, run.ID, origin.SessionID, message, core.JobNotificationProvenance{
			JobID: job.ID, RunID: run.ID, Agent: strings.TrimSpace(cfg.AgentName), Status: strings.TrimSpace(string(status)),
		})
	case tools.QueueAgentOriginTelegram:
		return host.NotifyQueuedAgentTelegram(ctx, origin.TelegramChatID, message)
	default:
		return nil
	}
}
