package poolusage

import (
	"bufio"
	"bytes"
	"context"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/router-for-me/CLIProxyAPI/v8/internal/registry"
	coreauth "github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	log "github.com/sirupsen/logrus"
)

func TestClearSocketOnlyEndsTheEmptyMarkOfAListedAccount(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var logged bytes.Buffer
	log.SetOutput(&logged)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })

	dir, now := t.TempDir(), time.Now()
	m := coreauth.NewManager(nil, nil, nil)
	index := map[string]string{}
	add := func(name string, state func(id string)) {
		id := "codex-" + name + "@example.test.json"
		writeAuthFile(t, dir, id, `{"access_token":"a","refresh_token":"r","account_id":"workspace","email":"`+name+`@example.test"}`)
		if _, err := m.Register(ctx, &coreauth.Auth{ID: id, Provider: "codex", Metadata: map[string]any{"access_token": "a", "refresh_token": "r"}}); err != nil {
			t.Fatal(err)
		}
		registry.GetGlobalRegistry().RegisterClient(id, "codex", []*registry.ModelInfo{{ID: "test-model"}})
		t.Cleanup(func() { registry.GetGlobalRegistry().UnregisterClient(id) })
		state(id)
		auth, _ := m.GetByID(id)
		index[name] = auth.EnsureIndex()
	}
	park := func(id string) {
		retry := 72 * time.Hour
		m.MarkResult(ctx, coreauth.Result{AuthID: id, Provider: "codex", Model: "test-model", CredentialScope: true, RetryAfter: &retry,
			Error: &coreauth.Error{HTTPStatus: 429, Message: `{"error":{"type":"usage_limit_reached"}}`}})
	}
	add("empty", park)
	add("other", park)
	add("working", func(string) {})
	add("billing", func(id string) {
		retry := 72 * time.Hour
		m.MarkResult(ctx, coreauth.Result{AuthID: id, Provider: "codex", Model: "test-model", CredentialScope: true, RetryAfter: &retry,
			Error: &coreauth.Error{HTTPStatus: 429, Message: `{"error":{"type":"insufficient_quota"}}`}})
	})
	add("signedout", func(id string) {
		park(id)
		m.MarkResult(ctx, coreauth.Result{AuthID: id, Provider: "codex", Model: "test-model", CredentialScope: true,
			Error: &coreauth.Error{HTTPStatus: 401, Code: "invalid_grant", Message: `{"error":"invalid_grant"}`}})
	})
	h := newHandler(dir, handlerOptions{manager: m, now: func() time.Time { return now }})
	status := func(name string) string {
		return m.RoutingAvailability("codex-"+name+"@example.test.json", time.Now()).Status
	}

	// Others must not be able to reach the socket, and no foreign file is removed.
	open := filepath.Join(t.TempDir(), "open")
	if err := os.Mkdir(open, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := h.serveClear(ctx, filepath.Join(open, "s")); err == nil {
		t.Fatal("opened a socket in a directory that others can enter")
	}
	private, err := os.MkdirTemp("", "clear") // short: socket paths are limited to about 100 bytes
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(private) })
	path := filepath.Join(private, "s")
	if err = os.WriteFile(path, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = h.serveClear(ctx, path); err == nil {
		t.Fatal("replaced a file that is no socket")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	// A killed process leaves its socket behind.
	stale, err := net.ListenUnix("unix", &net.UnixAddr{Name: path, Net: "unix"})
	if err != nil {
		t.Fatal(err)
	}
	stale.SetUnlinkOnClose(false)
	_ = stale.Close()
	if err = h.serveClear(ctx, path); err != nil {
		t.Fatal(err)
	}
	if info, errStat := os.Stat(path); errStat != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("socket mode %v, %v", info.Mode(), errStat)
	}

	ask := func(line string) string {
		t.Helper()
		conn, errDial := net.Dial("unix", path)
		if errDial != nil {
			t.Fatal(errDial)
		}
		defer func() { _ = conn.Close() }()
		_, _ = fmt.Fprint(conn, line)
		if unix, ok := conn.(*net.UnixConn); ok {
			_ = unix.CloseWrite()
		}
		answer, _ := bufio.NewReader(conn).ReadString('\n')
		return strings.TrimSpace(answer)
	}
	for _, step := range []struct{ line, want string }{
		{"\n", "refused: say who asks"},
		{index["empty"] + "\n", "refused: say who asks"},
		{index["empty"] + " me", ""}, // no complete line
		{strings.Repeat("x", 5000) + "\n", ""},
		{"nonsense me\n", "refused: no such account"},
		{"codex-empty@example.test.json me\n", "refused: no such account"},
		{index["working"] + " me\n", "refused: not marked as empty, or blocked for another reason"},
		{index["billing"] + " me\n", "refused: not marked as empty, or blocked for another reason"},
		{index["signedout"] + " me\n", "refused: not marked as empty, or blocked for another reason"},
	} {
		if got := ask(step.line); got != step.want {
			t.Fatalf("%.40q answered %q, want %q", step.line, got, step.want)
		}
	}
	if status("empty") != "blocked" || status("signedout") != "blocked" {
		t.Fatal("a refused request changed an account")
	}
	if got := ask(index["empty"] + " host, thread:1%3A me@example.test\n"); got != "cleared" {
		t.Fatal(got)
	}
	if status("empty") != "ready" || status("other") != "blocked" {
		t.Fatalf("empty=%s other=%s", status("empty"), status("other"))
	}
	park("codex-empty@example.test.json")
	h = newHandler(dir, handlerOptions{manager: m, now: func() time.Time { return now }}) // a restart keeps the spacing
	if err = h.serveClear(ctx, path); err != nil {
		t.Fatal(err)
	}
	if got := ask(index["empty"] + " me\n"); !strings.Contains(got, "less than 10 minutes ago") || status("empty") != "blocked" {
		t.Fatalf("%q, status %s", got, status("empty"))
	}
	now = now.Add(10 * time.Minute)
	if got := ask(index["empty"] + " me\n"); got != "cleared" {
		t.Fatal(got)
	}
	for _, want := range []string{"index " + index["empty"] + ": refused: say who asks, asked by nobody named", "index invalid: refused: no such account, asked by me"} {
		if !strings.Contains(logged.String(), want) {
			t.Fatalf("not logged: %s", want)
		}
	}
	if text := logged.String(); !strings.Contains(text, "account with index "+index["empty"]+": cleared, asked by host thread:1%3A me") || strings.Contains(text, "@") {
		t.Fatalf("log: %s", text)
	}
	cancel()
	for i := 0; i < 200; i++ {
		if _, err = os.Stat(path); os.IsNotExist(err) {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("the socket outlived the proxy")
}
