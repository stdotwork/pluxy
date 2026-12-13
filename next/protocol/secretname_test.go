package protocol

import (
	"encoding/json"
	"slices"
	"testing"
)

var (
	headerSecretNames = []string{
		"Authorization", "Proxy-Authorization", "X-Api-Key", "Api-Key", "Cookie", "Set-Cookie", "key",
		"Ocp-Apim-Subscription-Key", "X-Auth-Key", "X-Session-Id", "X-Amz-Signature", "Passphrase",
		"X-Goog-Api-Key", "X-Jwt-Assertion", "X-Credentials", "X-Passwd", "X-Sig", "X-Sas-Token", "X-Pwd",
	}
	querySecretNames = []string{
		"sig", "sas", "code", "code_verifier", "codeVerifier", "pwd", "pass", "passcode", "client_assertion",
		"client-assertion", "jwt", "credentials", "key", "access_token", "X-Amz-Signature", "session_id", "sig2",
	}
	fieldSecretNames = []string{
		"api_key", "apiKey", "API-KEY", "accessToken", "access_token", "refreshToken", "id-token",
		"client_secret", "clientSecret", "aws_secret_access_key", "AWS_SECRET_ACCESS_KEY", "secretAccessKey",
		"password", "dbPassword", "private_key", "privateKey", "secret_key", "management_key", "client_keys", "quota_keys",
		"passphrase", "token", "secret", "accesstoken", "apitoken", "clientsecret", "secretkey", "privatekey",
		"awssecretaccesskey", "dbpassword", "x-apikey", "client_secrets", "secrets", "passwords", "dbPasswords",
		"api_key_value", "apiKey2", "privateKeyPem", "client_secret_b64", "TOKEN_VALUE",
		"authorization", "auth", "bearer", "cookie", "key", "credentials", "pwd", "pass", "passwd", "session",
		"signature", "jwt", "sig", "code", "sas", "client_assertion", "code_verifier", "session_cookie",
		"pa\u017f\u017fword", "api_\u212aey", "\u212aey",
	}
	publicFieldNames = []string{
		"max_tokens", "maxTokens", "max-output-tokens", "max-retry-credentials", "token_count_estimate", "prompt_cache_key",
		"cache-key", "partition_key", "key_id", "keys", "secretary", "base_url", "model", "kind",
		"passthrough-headers", "tokenizer", "monkey", "tokens", "api_key_id", "max_token_count", "secret_name",
		"token_url", "token_type", "private_key_id", "input_token_limit", "promptTokenCount", "value", "pem", "2",
		"status_code", "country_code", "bypass", "oauth", "author", "session_ttl", "", "_",
	}
	publicNames = []string{
		"model", "content-type", "user-agent", "accept", "request-id", "temperature", "stream", "page", "limit",
		"format", "alt", "signal", "client_assertion_type", "X-Status-Code", "pass_through", "ba\u017fe_url", "\u212aelvin", "a\u017f\u017fertion", "status_code", "",
	}
)

func TestSecretNameCoversEveryList(t *testing.T) {
	for _, list := range [][]string{headerSecretNames, querySecretNames, fieldSecretNames} {
		for _, name := range list {
			if !SecretName(name) {
				t.Errorf("SecretName(%q) = false, want true", name)
			}
		}
	}
	for _, name := range publicNames {
		if SecretName(name) {
			t.Errorf("SecretName(%q) = true, want false", name)
		}
	}
}

func TestSecretQueryNameAddsCredential(t *testing.T) {
	for _, name := range append([]string{"credential", "Credential", "cred_ential"}, querySecretNames...) {
		if !SecretQueryName(name) {
			t.Errorf("SecretQueryName(%q) = false, want true", name)
		}
	}
	for _, name := range []string{"credential", "Credential"} {
		if SecretName(name) || SecretFieldName(name) {
			t.Errorf("SecretName or SecretFieldName(%q) = true: a credential object's kind would be hidden", name)
		}
	}
	for _, name := range publicNames {
		if SecretQueryName(name) {
			t.Errorf("SecretQueryName(%q) = true, want false", name)
		}
	}
}

func TestSecretFieldNameLooksAtTheLastWords(t *testing.T) {
	for _, name := range fieldSecretNames {
		if !SecretFieldName(name) {
			t.Errorf("SecretFieldName(%q) = false, want true", name)
		}
	}
	for _, name := range append(slices.Clone(publicFieldNames), publicNames...) {
		if SecretFieldName(name) {
			t.Errorf("SecretFieldName(%q) = true, want false", name)
		}
	}
}

func TestSecretFieldNameIsNarrowerThanSecretName(t *testing.T) {
	var all []string
	for _, list := range [][]string{headerSecretNames, querySecretNames, fieldSecretNames, publicFieldNames, publicNames} {
		all = append(all, list...)
	}
	for _, name := range all {
		for _, v := range []string{name, name + "_value", name + "2", "x_" + name, name + "Pem"} {
			if SecretFieldName(v) && !SecretName(v) {
				t.Errorf("SecretFieldName(%q) is true and SecretName false", v)
			}
		}
	}
}

func TestAccountSecretsUsesTheWholeTable(t *testing.T) {
	for _, name := range []string{"passwd", "pwd", "jwt", "credentials", "client_assertion", "sig", "sas", "code", "X-Pwd", "X-Sig"} {
		got := AccountSecrets(Account{
			Settings: json.RawMessage(`{"` + name + `":"settings-secret-value-1"}`),
			Headers:  map[string]string{name: "header-secret-value-1"},
		})
		for _, want := range []string{"settings-secret-value-1", "header-secret-value-1"} {
			if !slices.Contains(got, want) {
				t.Errorf("name %q: AccountSecrets = %q, missing %q", name, got, want)
			}
		}
	}
}
