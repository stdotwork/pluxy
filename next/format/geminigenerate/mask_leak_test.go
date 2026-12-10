package geminigenerate

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	"github.com/stdotwork/pluxy/next/llm"
)

const leakFragment = 6

type leakSecret struct {
	kind  string
	value string
	parts []string
	forms []func(string) string
	deep  []deepForm
}

type deepForm struct {
	below int
	write func(string) string
}

type leakCase struct {
	secret   leakSecret
	depth    int
	message  string
	body     string
	chunk    string
	known    []string
	learned  bool
	describe string
}

func randomFrom(r *rand.Rand, alphabet string, n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = alphabet[r.Intn(len(alphabet))]
	}
	return string(b)
}

const leakLetters = "zqxjkvw"

func leakProjectID(r *rand.Rand) string {
	return "z" + randomFrom(r, leakLetters+"0123456789", 4) + "-" + randomFrom(r, leakLetters+"0123456789", 5) + randomFrom(r, "0123456789", 2)
}

func leakNumber(r *rand.Rand) string {
	return randomFrom(r, "123456789", 1) + randomFrom(r, "0123456789", 11)
}

func quoted(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func newLeakSecret(r *rand.Rand) leakSecret {
	field := func(key string) deepForm {
		return deepForm{below: 1, write: func(v string) string { return `{"metadata":{` + quoted(key) + `:` + quoted(v) + `}}` }}
	}
	whole := func(write func(string) string) deepForm { return deepForm{write: write} }
	switch r.Intn(6) {
	case 0:
		id := leakProjectID(r)
		return leakSecret{kind: "project id", value: id, parts: []string{id},
			forms: []func(string) string{
				func(v string) string { return "projects/" + v + "/locations/global" },
				func(v string) string { return "project:" + v },
				func(v string) string { return "project_id:" + v },
				func(v string) string { return "https://console.cloud.google.com/apis?project=" + v + "&x=1" },
				func(v string) string { return "project '" + v + "'" },
				func(v string) string { return "Permission denied on resource project " + v + "." },
			},
			deep: []deepForm{
				field("consumer"), field("projectId"), field("containerInfo"),
				whole(func(v string) string {
					return `{"@type":"type.googleapis.com/google.rpc.ResourceInfo","resource_type":"project","resource_name":` + quoted(v) + `}`
				}),
				whole(func(v string) string {
					return `{"@type":"type.googleapis.com/google.rpc.ResourceInfo","owner":` + quoted("project:"+v) + `}`
				}),
				whole(func(v string) string {
					return `{"@type":"type.googleapis.com/google.rpc.QuotaFailure","violations":[{"subject":` + quoted("project:"+v) + `}]}`
				}),
			}}
	case 1:
		n := leakNumber(r)
		return leakSecret{kind: "project number", value: n, parts: []string{n},
			forms: []func(string) string{
				func(v string) string { return "project " + v + " before" },
				func(v string) string { return "projects/" + v },
				func(v string) string { return "project_number:" + v },
				func(v string) string { return "?project=" + v },
			},
			deep: []deepForm{field("projectNumber"), field("consumer")}}
	case 2:
		n := leakNumber(r)
		kind := []string{"organizations", "folders"}[r.Intn(2)]
		return leakSecret{kind: kind + " id", value: n, parts: []string{n},
			forms: []func(string) string{
				func(v string) string { return kind + "/" + v },
				func(v string) string { return strings.TrimSuffix(kind, "s") + ":" + v },
			}}
	case 3:
		b := randomFrom(r, "ABCDEF0123456789", 6) + "-" + randomFrom(r, "ABCDEF0123456789", 6) + "-" + randomFrom(r, "ABCDEF0123456789", 6)
		return leakSecret{kind: "billing account", value: b, parts: []string{b},
			forms: []func(string) string{
				func(v string) string { return "billingAccounts/" + v },
				func(v string) string { return "billingAccount:" + v },
			}}
	case 4:
		local, label := "u"+randomFrom(r, leakLetters+"0123456789", 8), "d"+randomFrom(r, leakLetters+"0123456789", 7)
		email := local + "@" + label + ".example"
		return leakSecret{kind: "principal email", value: email, parts: []string{local, label},
			forms: []func(string) string{
				func(v string) string { return "user:" + v },
				func(v string) string { return "group:" + v },
				func(v string) string { return "serviceAccount:" + v },
			},
			deep: []deepForm{
				whole(func(v string) string {
					return `{"@type":"type.googleapis.com/google.rpc.ResourceInfo","owner":` + quoted("user:"+v) + `}`
				}),
			}}
	default:
		local, project := "s"+randomFrom(r, leakLetters+"0123456789", 8), leakProjectID(r)
		email := local + "@" + project + ".iam.gserviceaccount.com"
		return leakSecret{kind: "service account", value: email, parts: []string{local, project},
			forms: []func(string) string{
				func(v string) string { return "Caller " + v + " lacks permission" },
				func(v string) string { return "serviceAccount:" + v },
			}}
	}
}

var leakWords = strings.Fields("the request was denied quota exceeded for this model please retry later service is unavailable " +
	"permission caller lacks access billing has not been enabled consumer suspended api key invalid")

func leakFiller(r *rand.Rand) string {
	var w []string
	for n := 1 + r.Intn(6); n > 0; n-- {
		w = append(w, leakWords[r.Intn(len(leakWords))])
	}
	return strings.Join(w, " ")
}

var leakSeparators = []string{" ", ", ", "; ", " (", ") ", ". ", "\n", " '", "' ", ` "`, `" `}

func leakBare(r *rand.Rand, v string) string {
	return leakSeparators[r.Intn(len(leakSeparators))] + v + leakSeparators[r.Intn(len(leakSeparators))]
}

func wrapDepth(depth int, v string) string {
	return strings.Repeat(`{"a":`, depth) + v + strings.Repeat(`}`, depth)
}

const detailLevel = 3

func newLeakCase(r *rand.Rand) leakCase {
	s := newLeakSecret(r)
	wraps := []int{0, 1, maxFieldDepth - detailLevel - 3, maxFieldDepth - detailLevel - 2, maxFieldDepth - detailLevel - 1, maxFieldDepth - detailLevel, maxFieldDepth - detailLevel + 1}[r.Intn(7)]
	c := leakCase{secret: s, depth: detailLevel + wraps}
	var msg, details, how []string
	for n := 1 + r.Intn(3); n > 0; n-- {
		switch pick := r.Intn(4); {
		case pick == 0 && len(s.deep) > 0:
			d := s.deep[r.Intn(len(s.deep))]
			details = append(details, wrapDepth(wraps, d.write(s.value)))
			c.learned = c.learned || c.depth+d.below < maxFieldDepth
			how = append(how, fmt.Sprintf("a field at depth %d", c.depth+d.below))
		case pick == 1:
			msg = append(msg, leakFiller(r)+" "+s.forms[r.Intn(len(s.forms))](s.value)+" "+leakFiller(r))
			c.learned = true
			how = append(how, "a pattern in the message")
		case pick == 2:
			f := s.forms[r.Intn(len(s.forms))](s.value)
			details = append(details, wrapDepth(wraps, `{"@type":"type.googleapis.com/google.rpc.LocalizedMessage","locale":"en-US","message":`+quoted(leakFiller(r)+" "+f)+`}`))
			c.learned = true
			how = append(how, fmt.Sprintf("a pattern at depth %d", c.depth))
		default:
			msg = append(msg, leakFiller(r)+leakBare(r, s.value)+leakFiller(r))
			how = append(how, "bare in the message")
		}
	}
	if r.Intn(4) == 0 {
		c.known = []string{s.value}
		c.learned = true
		how = append(how, "known")
	}
	c.message = strings.Join(msg, " ")
	if c.message == "" {
		c.message = leakFiller(r)
	}
	status := []string{"PERMISSION_DENIED", "RESOURCE_EXHAUSTED", "INVALID_ARGUMENT", "FAILED_PRECONDITION"}[r.Intn(4)]
	errObj := `{"code":` + []string{"400", "403", "429"}[r.Intn(3)] + `,"message":` + quoted(c.message) + `,"status":"` + status + `","details":[` + strings.Join(details, ",") + `]}`
	c.body = `{"error":` + errObj + `}`
	c.chunk = `{"candidates":[{"content":{"role":"model","parts":[{"text":"` + leakFiller(r) + `"}]}}],"error":` + errObj + `}`
	c.describe = s.kind + " " + s.value + " (" + strings.Join(how, ", ") + ")"
	return c
}

func leaked(out string, s leakSecret) string {
	for _, p := range s.parts {
		if len(p) < leakFragment && strings.Contains(out, p) {
			return p
		}
		for i := 0; i+leakFragment <= len(p); i++ {
			if strings.Contains(out, p[i:i+leakFragment]) {
				return p[i : i+leakFragment]
			}
		}
	}
	return ""
}

func TestMaskNeverLeaksASecretItLearns(t *testing.T) {
	r := rand.New(rand.NewSource(42))
	checked := map[string]int{}
	atCut := 0
	for i := 0; i < 4000; i++ {
		c := newLeakCase(r)
		if !json.Valid([]byte(c.body)) || !json.Valid([]byte(c.chunk)) {
			t.Fatalf("case %d is not JSON: %s", i, c.body)
		}
		if !c.learned {
			continue
		}
		checked[c.secret.kind]++
		if c.depth >= maxFieldDepth-2 {
			atCut++
		}
		e := MaskProject(&llm.Error{Code: llm.CodePermission, Message: c.message, Raw: json.RawMessage(c.body)}, c.known...)
		for where, out := range map[string]string{
			"MaskProject message": e.Message,
			"MaskProject raw":     string(e.Raw),
			"MaskBody":            string(MaskBody([]byte(c.body), c.known...)),
			"MaskReply error":     string(MaskReply([]byte(c.body), "error", c.known...)),
			"MaskReply chunk":     string(MaskReply([]byte(c.chunk), "", c.known...)),
		} {
			if frag := leaked(out, c.secret); frag != "" {
				t.Errorf("case %d: %s leaves %q of the %s in:\n%s\nfrom:\n%s", i, where, frag, c.describe, out, c.body)
			}
		}
	}
	for _, kind := range []string{"project id", "project number", "organizations id", "folders id", "billing account", "principal email", "service account"} {
		if checked[kind] < 100 {
			t.Errorf("only %d cases with a %s were checked", checked[kind], kind)
		}
	}
	if atCut < 500 {
		t.Errorf("only %d cases put the secret beside the depth cut", atCut)
	}
}
