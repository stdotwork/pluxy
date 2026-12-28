package llm

import "testing"

func TestRefusalOf(t *testing.T) {
	const (
		account = "account"
		model   = "model"
		request = "request"
		here    = "request, on this account"
		unknown = ""
	)
	about := map[string]Refusal{
		account: {NamedError{CodeAccountClosed, ScopeCredential, 0}, true},
		model:   {NamedError{CodePermission, ScopeModel, 0}, true},
		request: {NamedError{CodeInvalidRequest, ScopeRequest, 0}, false},
		here:    {NamedError{CodeUnsupported, ScopeCredential, 0}, true},
	}
	for _, c := range []struct {
		status  int
		code    string
		message string
		want    string
	}{
		{401, "account_deactivated", "gone", account},
		{402, "account_deactivated", "", account},
		{500, " Account_Deactivated ", "", account},
		{400, "", "This organization has been disabled.", account},
		{401, "", "Your OpenAI account has been deactivated, please check your email", account},
		{403, "permission_error", "Your account has been disabled.", account},
		{403, "", "Your account has been suspended. Please contact support.", account},
		{403, "", "The credential has been disabled", account},
		{403, "", "This user has been disabled", account},
		{0, "", "Your account has been deactivated.", account},
		{403, "", "Your project does not have access to this model", model},
		{403, "", "You do not have access to the model `m1`", model},
		{403, "", "Project `proj_1` does not have access to model `m1`", model},
		{403, "", "API key does not have access to the requested model", model},
		{403, "permission_error", "Your team is not allowed to sample from this model", model},
		{403, "", "This key is not allowed to use this model", model},
		{403, "invalid_request_error", "Your organization must be verified to use the model `m1`. Please go to: https://platform.openai.com/settings/organization/general and click on Verify Organization.", model},
		{400, "", "The 'm1' model is not supported when using Codex with a ChatGPT account.", model},
		{403, "content_policy_violation", "Content violates usage guidelines", request},
		{403, "content_policy_violation", "Your project does not have access to this model", request},
		{403, "image_content_policy_violation", "", request},
		{0, "cyber_policy", "This request was flagged for possible cybersecurity risk.", request},
		{400, "cyber_policy_violation", "", request},
		{0, "bio_policy", "", request},
		{403, "misalignment_policy_violation", "This request was blocked by our safety systems. Reason: Potentially unintended activity.", request},
		{402, "402", "This request requires more credits, or fewer max_tokens. You requested up to 65536 tokens, but can only afford 51722.", here},
		{429, "rate_limit_error", "Extra usage is required for long context requests.", here},
		{429, "rate_limit_error", "Usage credits are required for long context requests.", here},

		{500, "", "Your account has been deactivated.", unknown},
		{400, "", "You do not have access to this model", unknown},
		{403, "permission_error", "Your credit balance is too low", unknown},
		{403, "", "", unknown},
		{402, "", "Insufficient credits. Add more using https://openrouter.ai/settings/credits", unknown},
		{429, "rate_limit_error", "This request would exceed your account's rate limit. Please try again later.", unknown},
		{400, "invalid_prompt", "Invalid prompt: your prompt was flagged as potentially violating our usage policy.", unknown},
	} {
		got, ok := RefusalOf(c.status, c.message, "", c.code)
		got.Status = 0
		if ok != (c.want != unknown) || got != about[c.want] {
			t.Errorf("RefusalOf(%d, %q, %q) = %+v, %v; want about %q", c.status, c.message, c.code, got, ok, c.want)
		}
	}
	for name, want := range map[string]NamedError{
		"account_deactivated": {CodeAccountClosed, ScopeCredential, 401},
		"cyber_policy":        {CodeInvalidRequest, ScopeRequest, 403},
	} {
		if n, ok := ErrorNamed(name); !ok || n != want {
			t.Errorf("ErrorNamed(%s) = %+v, %v; want %+v", name, n, ok, want)
		}
	}
}
