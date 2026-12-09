package cli

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestJSONHelpExamples(t *testing.T) {
	for path, ref := range jsonInputReferences {
		t.Run(path, func(t *testing.T) {
			if !strings.HasPrefix(ref.usage, path) || ref.input == "" || ref.examples == "" {
				t.Fatalf("incomplete input help for %s", path)
			}
			for _, example := range strings.Split(ref.examples, "\n") {
				if !json.Valid([]byte(example)) {
					t.Errorf("invalid example: %s", example)
				}
			}
			app, out, errOut := newTestApp(t, nil)
			app.getenv = func(string) string { t.Fatal("help resolved credentials"); return "" }
			app.userConfigDir = func() (string, error) { t.Fatal("help loaded profile"); return "", nil }
			if code := app.Run(context.Background(), append(strings.Fields(path), "--help")); code != 0 || errOut.Len() != 0 {
				t.Fatalf("code=%d stderr=%s", code, errOut)
			}
			for _, marker := range []string{"Usage:", "Input:", "Examples:"} {
				if !strings.Contains(out.String(), marker) {
					t.Errorf("missing section %q", marker)
				}
			}
			for _, removed := range []string{"--data-file", "--confirm", "--dir ", "--q ", "--startIndex", "--url", "OPEN_WEBUI_BASE_URL", "-h to", "ui-settings"} {
				if strings.Contains(out.String(), removed) {
					t.Errorf("noncanonical help contains %q", removed)
				}
			}
		})
	}
	for path, flags := range commandFlagAllowlist {
		if !strings.Contains(" "+flags+" ", " data ") {
			continue
		}
		if path == "knowledge sync" {
			for _, action := range []string{"diff", "cleanup"} {
				if _, ok := jsonInputReferences[path+" "+action]; !ok {
					t.Errorf("missing input help for %s %s", path, action)
				}
			}
		} else if _, ok := jsonInputReferences[path]; !ok {
			t.Errorf("missing input help for %s", path)
		}
	}
}
