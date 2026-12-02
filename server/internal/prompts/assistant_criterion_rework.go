package prompts

// RenderCriterionRework confines an owner's return to the selected criterion; all other results stand.
func RenderCriterionRework(criterion, reason, language string) string {
	return render("assistant/criterion_rework", struct{ Criterion, Reason, Language string }{quoteSelectedFileValue(criterion), quoteSelectedFileValue(reason), language})
}
