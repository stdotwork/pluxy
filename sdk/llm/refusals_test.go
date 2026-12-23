package llm

import "testing"

func TestRefusalOf(t *testing.T) {
	const (
		account = "account"
		model   = "model"
		unknown = ""
	)
	about := map[string]Refusal{
		account: {NamedError{CodeAccountClosed, ScopeCredential, 401}, true},
		model:   {NamedError{CodePermission, ScopeModel, 403}, true},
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

		{500, "", "Your account has been deactivated.", unknown},
		{400, "", "You do not have access to this model", unknown},
		{403, "permission_error", "Your credit balance is too low", unknown},
		{403, "", "", unknown},
	} {
		got, ok := RefusalOf(c.status, c.message, "", c.code)
		if ok != (c.want != unknown) || got != about[c.want] {
			t.Errorf("RefusalOf(%d, %q, %q) = %+v, %v; want about %q", c.status, c.message, c.code, got, ok, c.want)
		}
	}
	if n, ok := ErrorNamed("account_deactivated"); !ok || n != about[account].NamedError {
		t.Errorf("ErrorNamed(account_deactivated) = %+v, %v; want %+v", n, ok, about[account].NamedError)
	}
}
