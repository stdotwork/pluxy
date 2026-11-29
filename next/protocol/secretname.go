package protocol

import (
	"slices"
	"strings"
	"unicode"

	"github.com/stdotwork/pluxy/next/internal/casefold"
)

var (
	secretNameParts = []string{
		"auth", "key", "token", "secret", "cookie", "session", "password", "passwd", "passphrase", "signature",
		"credentials", "jwt", "bearer",
	}
	secretWords      = []string{"sig", "sas", "pwd", "passcode"}
	secretWholeNames = []string{"sig", "sas", "pwd", "passcode", "code", "codeverifier", "pass", "clientassertion"}
	secretFieldNames = []string{
		"apikeys", "managementkey", "clientkeys", "authorization", "auth", "bearer", "cookie", "cookies", "key",
		"credentials", "session", "signature", "jwt",
	}
	secretFieldSuffixes = []string{
		"token", "secret", "secrets", "password", "passwords", "passwd", "apikey", "secretkey", "privatekey",
		"secretaccesskey", "passphrase", "authorization", "cookie", "cookies", "credentials", "signature", "jwt",
	}
	spellingWords = []string{"value", "pem", "der", "data", "raw", "b64", "base64", "hex", "str", "string", "text", "bytes"}
)

// SecretName reports whether the name of a header, query parameter or settings key is about
// authentication, in any case and under Unicode case folding: it holds auth, key, token, secret,
// cookie, session, password, passwd, passphrase, signature, credentials, jwt or bearer
// (Authorization, X-Api-Key, X-Session-Id, ...), one of its words is sig, sas, pwd or passcode
// (X-Sig), or SecretFieldName reports it (code, code_verifier, pass, client_assertion, ...). It
// errs toward secret: use it where a wrong yes only hides a value.
func SecretName(name string) bool {
	n := casefold.String(name)
	for _, part := range secretNameParts {
		if strings.Contains(n, part) {
			return true
		}
	}
	return slices.ContainsFunc(nameWords(name), func(w string) bool { return slices.Contains(secretWords, w) }) ||
		SecretFieldName(name)
}

// SecretQueryName is SecretName for a URL query parameter, where a parameter named credential is
// secret too. In a settings key or header map, credential names a credential object, whose kind
// is not secret.
func SecretQueryName(name string) bool {
	return SecretName(name) || strings.Join(nameWords(name), "") == "credential"
}

// SecretFieldName reports whether a settings or config key names a secret, for a view a person
// reads back, where a wrong yes hides a setting they need to see (max_tokens, token_url,
// partition_key). It looks at the last words of the name, after dropping words that only say how
// the value is spelled (value, pem, base64, ...) and trailing digits: client_secret, apiKey2,
// privateKeyPem, session, sig and key are secret; max_tokens, key_id and secret_name are not.
func SecretFieldName(name string) bool {
	w := nameWords(name)
	for len(w) > 1 {
		last := w[len(w)-1]
		if !slices.Contains(spellingWords, last) && strings.Trim(last, "0123456789") != "" {
			break
		}
		w = w[:len(w)-1]
	}
	if len(w) > 0 {
		if t := strings.TrimRight(w[len(w)-1], "0123456789"); t != "" {
			w[len(w)-1] = t
		}
	}
	k := strings.Join(w, "")
	if k == "" {
		return false
	}
	if slices.Contains(secretFieldNames, k) || slices.Contains(secretWholeNames, k) {
		return true
	}
	return slices.ContainsFunc(secretFieldSuffixes, func(s string) bool { return strings.HasSuffix(k, s) })
}

func nameWords(name string) []string {
	r := []rune(name)
	var out []string
	from := -1
	for i, c := range r {
		if c == '_' || c == '-' || c == '.' || c == ' ' {
			if from >= 0 {
				out = append(out, casefold.Runes(r[from:i]))
			}
			from = -1
			continue
		}
		if from >= 0 && i > 0 {
			prev := r[i-1]
			if unicode.IsUpper(c) && (unicode.IsLower(prev) || unicode.IsDigit(prev) ||
				unicode.IsUpper(prev) && i+1 < len(r) && unicode.IsLower(r[i+1])) {
				out = append(out, casefold.Runes(r[from:i]))
				from = i
			}
		}
		if from < 0 {
			from = i
		}
	}
	if from >= 0 {
		out = append(out, casefold.Runes(r[from:]))
	}
	return out
}
