package serve

import (
	"slices"
	"strings"

	"github.com/term-llm/term-llm/internal/agents"
	runpkg "github.com/term-llm/term-llm/internal/run"
	"github.com/term-llm/term-llm/internal/tools"
)

const delegatedUserQuestions = "Put any questions for the user in your final result for the parent to handle."

// applyRunnerChildPolicy uses host-supplied provenance, not depth: a directly
// invoked skill is also a subagent, but it may still ask the user questions.
func applyRunnerChildPolicy(settings *SessionSettings, req runpkg.Request) string {
	prompt := settings.SystemPrompt
	if suffix := strings.TrimSpace(req.SystemSuffix); suffix != "" {
		prompt = strings.TrimSpace(prompt) + "\n\n" + suffix
	}
	if req.IsSubagent && req.ChildKind == runpkg.ChildRunSpawnAgent {
		settings.ExcludeTools = append(settings.ExcludeTools, tools.AskUserToolName)
		prompt = strings.TrimSpace(prompt + "\n\n" + delegatedUserQuestions)
	}
	return appendChildSkillSystemContext(prompt, req.ChildSkill)
}

func runnerHasAgentOutputTool(agent *agents.Agent, platform string, excludeTools []string) bool {
	return agent != nil && agent.OutputTool.IsConfigured() && platform != runpkg.PlatformChat &&
		!slices.Contains(excludeTools, agent.OutputTool.Name)
}
