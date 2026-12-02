package prompts

// RenderConversationReplyReminder repairs a prose-only ask without blocking turn completion.
func RenderConversationReplyReminder(language string) string {
	return render("agents/conversation_reply", struct{ Language string }{language})
}
