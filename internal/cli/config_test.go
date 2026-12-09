package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
)

func TestConfigSetForwardsJSONFile(t *testing.T) {
	payload := t.TempDir() + "/connections.json"
	if err := os.WriteFile(payload, []byte(`{"ENABLE_DIRECT_CONNECTIONS":true}`), 0o600); err != nil {
		t.Fatalf("write payload: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/configs/connections" || r.Method != http.MethodPost {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		body, _ := io.ReadAll(r.Body)
		if string(body) != `{"ENABLE_DIRECT_CONNECTIONS":true}` {
			t.Fatalf("body = %q", string(body))
		}
		_, _ = io.WriteString(w, `{"ok":true}`)
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"config", "connections", "set", "--file", payload}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
}
