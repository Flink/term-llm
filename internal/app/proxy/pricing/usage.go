package pricing

import "github.com/term-llm/term-llm/internal/app/proxy/usagetap"

// InputFromUsage normalizes response-only evidence using protocol-specific token accounting.
func InputFromUsage(in MoneyInput, observed usagetap.ObservedUsage) MoneyInput {
	u := observed.Usage
	in.Model = u.Model
	in.Tier = u.Tier
	if u.Ambiguous {
		in.Model = ""
	}
	in.UsageState = string(u.Source)
	in.InputTokens = u.Input
	in.OutputTokens = u.Output
	in.CacheReadTokens = u.CachedInput
	in.CacheWriteTokens = u.CacheWrite
	// Missing cache/output counts can be significant. Only a known zero may be
	// used as zero; partially observed fresh input is a Messages lower bound.
	switch observed.Protocol {
	case usagetap.GeminiInteractions:
		// Interactions counters describe usage, not a supported billable token
		// split. A completed Lyria song is priced separately from this path.
		in.UsageState = "unknown"
		in.InputTokens, in.OutputTokens, in.CacheReadTokens, in.CacheWriteTokens = -1, -1, -1, -1
	case usagetap.Messages, usagetap.Bedrock:
		if u.Source == usagetap.Partial {
			if in.InputTokens < 0 {
				in.InputTokens = 0
			}
			if in.OutputTokens < 0 {
				in.OutputTokens = 0
			}
			if in.CacheReadTokens < 0 {
				in.CacheReadTokens = 0
			}
			if in.CacheWriteTokens < 0 {
				in.CacheWriteTokens = 0
			}
		}
	case usagetap.Responses, usagetap.ChatCompletions, usagetap.Gemini:
		if u.CachedInput >= 0 && u.Input >= u.CachedInput {
			in.InputTokens = u.Input - u.CachedInput
		} else {
			in.InputTokens = -1
		}
		if u.Input >= 0 && u.CachedInput > u.Input {
			in.UsageState = "unknown"
		}
		if u.Source == usagetap.Partial {
			if in.InputTokens < 0 {
				in.InputTokens = 0
			}
			if in.OutputTokens < 0 {
				in.OutputTokens = 0
			}
			if in.CacheReadTokens < 0 {
				in.CacheReadTokens = 0
			}
		}
		// Most Responses do not expose a separate write count. When one is
		// reported, it is part of total input, just like cache reads.
		in = splitResponsesCacheWrites(in, observed.Protocol, u.CacheWrite)
		if observed.Protocol == usagetap.Gemini {
			if u.Reasoning >= 0 && in.OutputTokens >= 0 && u.Reasoning <= 9223372036854775807-in.OutputTokens {
				in.OutputTokens += u.Reasoning
			} else if u.Reasoning < 0 {
				in.OutputTokens = -1
			}
		}
	case usagetap.Ollama, usagetap.TypeSafeSystemOne:
		in.CacheReadTokens = 0
		in.CacheWriteTokens = 0
	}
	if in.InputTokens < 0 || in.OutputTokens < 0 || in.CacheReadTokens < 0 || in.CacheWriteTokens < 0 {
		in.UsageState = "unknown"
	}
	return in
}

func splitResponsesCacheWrites(in MoneyInput, protocol usagetap.Protocol, writes int64) MoneyInput {
	in.CacheWriteTokens = 0
	if protocol != usagetap.Responses || writes <= 0 {
		return in
	}
	in.CacheWriteTokens = writes
	if in.InputTokens < writes {
		in.UsageState = "unknown"
		in.InputTokens = -1
	} else {
		in.InputTokens -= writes
	}
	return in
}
