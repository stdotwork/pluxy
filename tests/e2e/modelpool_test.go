package e2e

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"
)

func poolOf(name string, upstreams ...string) []any {
	var out []any
	for _, up := range upstreams {
		out = append(out, map[string]any{"name": up, "alias": name})
	}
	return out
}

type pooledReply struct {
	member, attempts, model string
}

func askPool(t *testing.T, base, model string) pooledReply {
	t.Helper()
	resp := post(t, context.Background(), base, clientKey, `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: status %d: %s", model, resp.StatusCode, raw)
	}
	var body struct {
		Model string `json:"model"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("reply %s: %v", raw, err)
	}
	return pooledReply{resp.Header.Get("X-Pluxy-Model"), resp.Header.Get("X-Pluxy-Attempts"), body.Model}
}

func TestModelPoolFailsOverToTheNextMember(t *testing.T) {
	t.Parallel()
	base := startTestextCore(t, nil, map[string]any{"id": "a", "models": poolOf("pub", "rate-limited", "fake-model")})
	var got []pooledReply
	for range 3 {
		got = append(got, askPool(t, base, "pub"))
	}
	want := []pooledReply{{"fake-model", "2", "fake-model"}, {"fake-model", "1", "fake-model"}, {"fake-model", "1", "fake-model"}}
	if !slices.Equal(got, want) {
		t.Errorf("replies %+v, want %+v: the first fails over from rate-limited, the third skips it while it cools", got, want)
	}

	c := &mcore{base: base}
	var tried []string
	events, _ := c.waitUsageEvents(t, 3)
	for _, e := range events {
		for _, a := range e.Tried {
			tried = append(tried, a.Model+"="+a.Result)
		}
	}
	if want := []string{"rate-limited=rate_limit", "fake-model=ok"}; !slices.Equal(tried, want) {
		t.Errorf("usage events tried %v, want %v", tried, want)
	}
}

func TestModelPoolTakesTurns(t *testing.T) {
	t.Parallel()
	base := startTestextCore(t, nil, map[string]any{"id": "a", "models": poolOf("pub", "fake-model", "other-model")})
	var members []string
	for range 4 {
		r := askPool(t, base, "pub")
		if r.member != r.model || r.attempts != "1" {
			t.Errorf("reply %+v: the header and the reply disagree, or it took more than one attempt", r)
		}
		members = append(members, r.member)
	}
	if want := []string{"fake-model", "other-model", "fake-model", "other-model"}; !slices.Equal(members, want) {
		t.Errorf("served by %v, want %v", members, want)
	}

	req, _ := http.NewRequest(http.MethodGet, base+"/v1/models", nil)
	req.Header.Set("Authorization", "Bearer "+clientKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var list struct {
		Data []struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&list); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range list.Data {
		ids = append(ids, m.ID)
	}
	if !slices.Equal(ids, []string{"pub"}) {
		t.Errorf("/v1/models lists %v, want pub once", ids)
	}

	c := &mcore{base: base}
	var reply struct {
		Models []struct {
			ID    string   `json:"id"`
			Names []string `json:"names"`
		} `json:"models"`
	}
	if err := json.Unmarshal(c.expect(t, http.StatusOK, http.MethodGet, "/accounts/a/models", nil), &reply); err != nil {
		t.Fatal(err)
	}
	var upstreams []string
	for _, m := range reply.Models {
		upstreams = append(upstreams, m.ID+"="+strings.Join(m.Names, ","))
	}
	if want := []string{"fake-model=pub", "other-model=pub"}; !slices.Equal(upstreams, want) {
		t.Errorf("account models %v, want %v", upstreams, want)
	}
}
