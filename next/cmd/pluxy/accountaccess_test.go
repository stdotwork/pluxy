package main

import (
	"regexp"
	"testing"
)

func TestAccountListSaysWhetherEachAccountIsASubscriptionOrAKey(t *testing.T) {
	out, errOut, code := runAgainstReply(t, 200, `{"accounts":[`+
		`{"id":"token","public_id":"p1","extension":"pluxy/claude","kind":"oauth","source":"login","health":{"state":"ok"}},`+
		`{"id":"key","public_id":"p2","extension":"pluxy/claude","kind":"api_key","source":"login","health":{"state":"ok"}},`+
		`{"id":"file","public_id":"p3","extension":"test/ext","kind":"service_account","source":"login","health":{"state":"ok"}},`+
		`{"id":"bare","public_id":"p4","extension":"test/ext","source":"config","health":{"state":"ok"}}]}`, "account", "list")
	if code != 0 || errOut != "" {
		t.Fatalf("account list: %d %q", code, errOut)
	}
	for _, line := range []string{
		`(?m)^token +token +p1 +pluxy/claude +subscription +login +ok`,
		`(?m)^key +key +p2 +pluxy/claude +key +login +ok`,
		`(?m)^file +file +p3 +test/ext +service_account +login +ok`,
		`(?m)^bare +bare +p4 +test/ext +- +config +ok`,
		`(?m)^ID +NAME +PUBLIC ID +EXTENSION +ACCESS +SOURCE`,
	} {
		if !regexp.MustCompile(line).MatchString(out) {
			t.Errorf("account list has no line matching %s:\n%s", line, out)
		}
	}
}

func TestAccountMethodsShowsTheAccessAMethodDeclares(t *testing.T) {
	out, errOut, code := runAgainstReply(t, 200, `{"extensions":[{"extension":"pluxy/claude","methods":[`+
		`{"method":"setup_token","kind":"api_key","access":"subscription","label":"Setup token"},`+
		`{"method":"api_key","kind":"api_key","access":"key","label":"API key"},`+
		`{"method":"other","kind":"api_key","label":"Other"}]}]}`, "account", "methods")
	if code != 0 || errOut != "" {
		t.Fatalf("account methods: %d %q", code, errOut)
	}
	for _, line := range []string{
		`(?m)^EXTENSION +METHOD +KIND +ACCESS +LABEL`,
		`(?m)^pluxy/claude +setup_token +api_key +subscription +Setup token`,
		`(?m)^pluxy/claude +api_key +api_key +key +API key`,
		`(?m)^pluxy/claude +other +api_key +- +Other`,
	} {
		if !regexp.MustCompile(line).MatchString(out) {
			t.Errorf("account methods has no line matching %s:\n%s", line, out)
		}
	}
}
