package route

import "testing"

func TestLogNameQuotesWhatAPersonTyped(t *testing.T) {
	for _, c := range []struct{ id, name, want string }{
		{"acc_1", "", `"acc_1"`},
		{"acc_1", "acc_1", `"acc_1"`},
		{"acc_1", "jane@example.test", `"jane@example.test" ("acc_1")`},
		{"acc_1", "evil\"] tried=[x\nfake line", `"evil\"] tried=[x\nfake line" ("acc_1")`},
	} {
		if got := LogName(c.id, c.name); got != c.want {
			t.Errorf("LogName(%q, %q) = %s, want %s", c.id, c.name, got, c.want)
		}
	}
}
