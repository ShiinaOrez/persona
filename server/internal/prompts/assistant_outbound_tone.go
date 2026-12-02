package prompts

// AssistantOutboundToneAdapt instructs a direct API model to adapt only the
// sender voice (grammatical person, self-reference, and opening/sign-off) of an
// outbound message draft when switching between bot and owner identities.
type AssistantOutboundToneAdapt struct {
	Direction string // "bot_to_user" or "user_to_bot"
	OwnerName string // server-derived owner display name; empty when unset
	Language  string // human language hint for fallback phrasing when draft language is ambiguous
	DraftTag  string // per-request random nonce XML-like delimiter tag name (e.g. "draft_<hex>")
}

// RenderAssistantOutboundToneAdapt renders the system prompt for outbound tone adaptation.
func RenderAssistantOutboundToneAdapt(m AssistantOutboundToneAdapt) string {
	return render("assistant/outbound_tone_adapt", m)
}
