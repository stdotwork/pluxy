package e2e

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	mgmt "github.com/stdotwork/pluxy/next/management"
)

func cliEventLines(t *testing.T, env []string, eventType string) <-chan string {
	t.Helper()
	cmd := exec.Command(filepath.Join(binDir, "pluxy"), "events", "--type", eventType)
	cmd.Env = append([]string{"HOME=" + t.TempDir(), "PATH=" + os.Getenv("PATH")}, env...)
	cmd.Dir = t.TempDir()
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	stderr, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	listening := make(chan struct{})
	go func() {
		sc := bufio.NewScanner(stderr)
		for sc.Scan() {
			if strings.Contains(sc.Text(), "listening for events") {
				close(listening)
			}
		}
	}()
	lines := make(chan string, 64)
	go func() {
		sc := bufio.NewScanner(stdout)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	select {
	case <-listening:
	case <-time.After(10 * time.Second):
		t.Fatal("pluxy events never said it was listening")
	}
	return lines
}

func quiet(lines <-chan string) {
	for {
		select {
		case <-lines:
		case <-time.After(500 * time.Millisecond):
			return
		}
	}
}

func wantPiecesLine(t *testing.T, lines <-chan string, after, slot string) {
	t.Helper()
	select {
	case line := <-lines:
		_, slots, ok := strings.Cut(line, "pieces.changed  ")
		if !ok || !strings.Contains(", "+slots+", ", ", "+slot+", ") {
			t.Errorf("after %s pluxy events printed %q, want pieces.changed naming %s", after, line, slot)
		}
	case <-time.After(10 * time.Second):
		t.Errorf("after %s pluxy events printed no pieces.changed line", after)
	}
}

func homeCard(t *testing.T, base string) mgmt.PiecesReply {
	t.Helper()
	var reply mgmt.PiecesReply
	if code := manage(t, base, http.MethodGet, "/pieces?slot=home.card", nil, &reply); code != http.StatusOK {
		t.Fatalf("GET /pieces?slot=home.card: %d", code)
	}
	return reply
}

func TestSecretGuardFillsItsHomeCardAndIsSuggestedOnceRemoved(t *testing.T) {
	t.Parallel()
	index := packSecretGuardRegistry(t)
	u := newMessagesUpstream(t)
	base, env := secretGuardCore(t, index, messagesAccount(u))
	lines := cliEventLines(t, env, mgmt.EventPiecesChanged)

	installSecretGuard(t, env)
	wantPiecesLine(t, lines, "the install", "home.card")
	quiet(lines)

	sent := `{"model":"claude-test","max_tokens":64,"messages":[{"role":"user","content":"deploy with ` + guardKey + ` please"}]}`
	resp := postPath(t, context.Background(), base, "/v1/messages", clientKey, sent)
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("POST /v1/messages: status %d: %s", resp.StatusCode, raw)
	}
	wantPiecesLine(t, lines, "a request with a key", "home.card")
	quiet(lines)

	card := homeCard(t, base)
	if len(card.Pieces) != 1 {
		t.Fatalf("home.card holds %+v, want Secret guard's piece", card.Pieces)
	}
	p := card.Pieces[0]
	if p.Package != "pluxy/secret-guard" || p.PackageTitle != "Secret guard" || p.ID != "removed-today" || p.Shape != "stat" || p.Error != nil || p.Bad != "" ||
		string(p.Data) != `{"value":1,"label":"keys removed today"}` {
		t.Errorf("Secret guard's card is %+v (data %s), want 1 key removed today", p, p.Data)
	}
	if hasSuggestion(card, "pluxy/secret-guard") {
		t.Errorf("an installed Secret guard is suggested: %+v", card.Suggestions)
	}

	if r := runCLI(t, env, "ext", "remove", "pluxy/secret-guard"); r.code != 0 {
		t.Fatalf("ext remove: %s", r)
	}
	wantPiecesLine(t, lines, "the removal", "home.card")
	quiet(lines)
	card = homeCard(t, base)
	if len(card.Pieces) != 0 || !hasSuggestion(card, "pluxy/secret-guard") {
		t.Errorf("after the removal home.card holds %+v and suggests %+v, want no pieces and Secret guard suggested", card.Pieces, card.Suggestions)
	}

	installSecretGuard(t, env)
	wantPiecesLine(t, lines, "the second install", "home.card")
	card = homeCard(t, base)
	if len(card.Pieces) != 1 || card.Pieces[0].Package != "pluxy/secret-guard" || string(card.Pieces[0].Data) != `{"value":0,"label":"keys removed today"}` || hasSuggestion(card, "pluxy/secret-guard") {
		t.Errorf("after installing it again home.card holds %+v and suggests %+v, want Secret guard's card counting again from 0", card.Pieces, card.Suggestions)
	}
}

func hasSuggestion(r mgmt.PiecesReply, id string) bool {
	for _, s := range r.Suggestions {
		if s.ID == id && s.Registry == "test" && s.Title == "Secret guard" {
			return true
		}
	}
	return false
}
