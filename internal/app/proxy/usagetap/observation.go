package usagetap

// ObservedUsage is a response-only snapshot. Protocol preserves the provider's
// cache/reasoning conventions: Messages and Bedrock input excludes cache reads
// and writes; Responses/Chat/Gemini input includes reads. OpenAI reasoning is
// already in output; Gemini thoughts are separate. Missing counts remain -1.
// Model/Tier are exact bounded response identities, or empty. Ambiguous usage
// must not be priced: mixed/unsafe identities are not a default model or tier.
type ObservedUsage struct {
	ResponseMeta *ResponseMetadata `json:"-"`
	Usage        Usage             `json:"usage"`
	Protocol     Protocol          `json:"protocol"`
}
