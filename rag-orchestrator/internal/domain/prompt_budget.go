package domain

// PromptBudgetSafetyMargin reserves headroom for tokenizer variance between the conservative estimator and the model's tokenizer.
const PromptBudgetSafetyMargin = 1024

// CorrectiveRetryMaxTokens returns the expanded output token cap used when regenerating an under-detailed answer.
func CorrectiveRetryMaxTokens(base int) int {
	return base + max(256, base/2)
}
