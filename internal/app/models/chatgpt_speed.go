package models

import (
	"fmt"
	"strings"

	"github.com/term-llm/term-llm/internal/llm"
	"github.com/term-llm/term-llm/internal/llm/core"
	"github.com/term-llm/term-llm/internal/terminaltext"
)

func chatGPTSpeedSummary(tiers []core.ModelServiceTier) (summary, detail string) {
	if len(tiers) == 0 {
		return "", ""
	}
	var names, descriptions []string
	for _, tier := range tiers {
		name := strings.ToLower(terminaltext.SanitizeSingleLine(tier.Name))
		names = append(names, name)
		if desc := strings.TrimSpace(terminaltext.SanitizeSingleLine(tier.Description)); (len(tiers) > 1 || tier.ID != llm.ServiceTierFast) && desc != "" {
			descriptions = append(descriptions, name+": "+desc)
		}
	}
	return " (speed: " + strings.Join(names, ", ") + ")", strings.Join(descriptions, " · ")
}

func printChatGPTSpeed(model core.ModelInfo) {
	speed, detail := chatGPTSpeedSummary(llm.ModelSpeedTiers(model))
	fmt.Println(speed)
	if detail != "" {
		fmt.Printf("    %s\n", detail)
	}
	if detail := chatGPTContextReserveSummary(model); detail != "" {
		fmt.Printf("    %s\n", detail)
	}
}

func printChatGPTSpeedExamples(provider string, models []core.ModelInfo) {
	var e chatGPTSpeedExamples
	for _, model := range models {
		e.add(model)
	}
	e.print(provider)
}

type chatGPTSpeedExamples struct{ fast, ultrafast, fastOnly string }

func (e *chatGPTSpeedExamples) add(model core.ModelInfo) {
	fast := llm.ModelSupportsFast(model)
	ultrafast := core.ModelSupportsSpeedTier(model, llm.ServiceTierUltrafast)
	if fast && e.fast == "" {
		e.fast = model.ID
	}
	if ultrafast && e.ultrafast == "" {
		e.ultrafast = model.ID
	}
	if fast && !ultrafast && e.fastOnly == "" {
		e.fastOnly = model.ID
	}
}

func (e chatGPTSpeedExamples) print(provider string) {
	switch {
	case e.ultrafast != "" && e.fast != "":
		fmt.Println("      service_tier: fast            # or ultrafast; unsupported models fall back to the next tier down")
	case e.ultrafast != "":
		fmt.Println("      service_tier: ultrafast       # unsupported models fall back to the next tier down")
	default:
		fmt.Println("      service_tier: fast            # unsupported models fall back to standard")
	}
	var examples []string
	if e.ultrafast != "" {
		examples = append(examples, "--provider "+provider+":"+e.ultrafast+"-ultrafast")
	}
	if e.fastOnly != "" {
		e.fast = e.fastOnly
	}
	if e.fast != "" {
		examples = append(examples, "--provider "+provider+":"+e.fast+"-fast")
	}
	if len(examples) != 0 {
		fmt.Printf("\nOr pick a speed per run with a suffix: %s\n", strings.Join(examples, ", "))
	} else {
		fmt.Println("\nOr pick a speed per run with a -fast suffix when the model supports it.")
	}
}
