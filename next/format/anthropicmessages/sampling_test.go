package anthropicmessages

import "testing"

func TestDropRefusedSamplingNull(t *testing.T) {
	body := []byte(`{"model":"claude-sonnet-4-5","temperature":null,"top_p":0.9}`)
	got, losses, err := DropRefusedSampling(body, "claude-sonnet-4-5")
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != string(body) || len(losses) != 0 {
		t.Errorf("body %s, losses %+v; want the body unchanged (top_p alone)", got, losses)
	}
}
