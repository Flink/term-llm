package run

import (
	"context"
	"fmt"

	codemodetool "github.com/term-llm/term-llm/internal/codemode/tool"
	"github.com/term-llm/term-llm/internal/llm/engine"
	"github.com/term-llm/term-llm/internal/mcp"
	"github.com/term-llm/term-llm/internal/runtimeoutput"
	"github.com/term-llm/term-llm/internal/skills"
	"github.com/term-llm/term-llm/internal/tools"
)

// ApplySkillRuntime installs a host-resolved isolated child's tools, temporary
// policy and immutable module admission. Dependencies never grant tools.
func ApplySkillRuntime(eng *engine.Engine, manager *tools.ToolManager, skill *SkillRunMetadata) error {
	if skill == nil {
		return nil
	}
	if len(skill.ToolDefs) > 0 {
		if manager == nil {
			return fmt.Errorf("isolated skill %q declares tools, but child agent has no local tool registry", skill.Name)
		}
		if err := manager.Registry.RegisterSkillTools(skill.ToolDefs, skill.SourcePath); err != nil {
			return fmt.Errorf("register isolated skill %q tools: %w", skill.Name, err)
		}
		for _, definition := range skill.ToolDefs {
			if tool, ok := manager.Registry.Get(definition.Name); ok {
				eng.AddDynamicTool(tool)
			}
		}
	}
	if skill.AllowedToolsPresent {
		eng.SetAllowedToolsFilter(skill.AllowedTools)
	}
	if skill.CodeModeSkill != nil {
		return codemodetool.IgnoreUnavailable(tools.AdmitSkillCodeModule(eng, manager, &skills.Activation{Skill: skill.CodeModeSkill, BaseDir: skill.SourcePath}))
	}
	return nil
}

// NewSkillRunMetadata snapshots the skill for a child without inheriting parent connections.
func NewSkillRunMetadata(activation *skills.Activation) *SkillRunMetadata {
	return &SkillRunMetadata{
		CodeModeSkill:       activation.Skill,
		Name:                activation.Skill.Name,
		Source:              activation.Skill.Source.SourceName(),
		SourcePath:          activation.BaseDir,
		RawArguments:        activation.RawArgs,
		AllowedTools:        append([]string(nil), activation.AllowedTools...),
		AllowedToolsPresent: activation.AllowedToolsPresent,
		MCP:                 append([]string(nil), activation.MCP...),
		ToolDefs:            append([]skills.SkillToolDef(nil), activation.ToolDefs...),
		Resources:           append([]string(nil), activation.Resources...),
	}
}

// BindSkillMCP runs after skill registration and before prompt injection.
func BindSkillMCP(ctx context.Context, eng *engine.Engine, setup *skills.Setup, load mcp.SkillLoader) {
	if eng == nil || setup == nil {
		return
	}
	registered, _ := eng.Tools().Get(tools.ActivateSkillToolName)
	if tool, ok := registered.(*tools.ActivateSkillTool); ok {
		tool.SetSkillMCPLoader(load)
	}
	setup.LoadPreloadedMCP(func(names []string) string { return load.Notes(ctx, names) })
}

// RegisterSkillToolWithEngine registers activate_skill on the engine when skills are available.
// This is independent of local tool manager setup so skills work in both agent-only and tools modes.
func RegisterSkillToolWithEngine(engine *engine.Engine, toolMgr *tools.ToolManager, skillsSetup *skills.Setup) {
	if skillsSetup == nil || skillsSetup.Registry == nil {
		return
	}

	var skillTool *tools.ActivateSkillTool
	if toolMgr != nil {
		skillTool = toolMgr.Registry.RegisterSkillTool(skillsSetup.Registry)
	} else {
		skillTool = tools.NewActivateSkillTool(skillsSetup.Registry, nil)
	}
	if skillTool == nil {
		return
	}

	// Model activation loads instructions and may add skill-declared tools, but it
	// must not narrow the parent session's tool policy. Direct and isolated skill
	// invocations apply their scoped allowed-tools restrictions in their own
	// runtime paths, where the filter has a defined lifetime and is restored.
	if toolMgr != nil {
		skillTool.SetOnToolsActivated(func(defs []skills.SkillToolDef, skillDir string) {
			if err := tools.RegisterSkillScriptTools(engine, toolMgr, defs, skillDir); err != nil {
				runtimeoutput.Printf("warning: skill tools registration failed: %v\n", err)
			}
		})
	}
	skillTool.SetOnCodeModuleActivated(func(activation *skills.Activation) error {
		return tools.AdmitSkillCodeModule(engine, toolMgr, activation)
	})
	engine.Tools().Register(skillTool)

	// Register search_skills whenever the skills system is available. This avoids
	// eager startup discovery just to determine whether the prompt metadata will
	// overflow, while still letting the model search the catalog on demand.
	searchTool := tools.NewSearchSkillsTool(skillsSetup.Registry)
	engine.Tools().Register(searchTool)
	if err := tools.PreloadSkillCapabilities(engine, toolMgr, skillsSetup); err != nil {
		runtimeoutput.Printf("warning: skills preloading failed: %v\n", err)
	}
}
