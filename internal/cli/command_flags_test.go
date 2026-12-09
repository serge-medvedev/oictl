package cli

import (
	"context"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestLocalScalarOptionValuesAreOpaque(t *testing.T) {
	for _, value := range []string{"--profile", "--base-url", "--token", "--output", "--timeout", "--out", "--help", "--version", "--token=other", "--base-url=https://other.example.test"} {
		t.Run(value, func(t *testing.T) {
			for _, command := range [][]string{{"users", "list", "--query"}, {"api", "/capture", "--method", "POST", "--data"}} {
				app, _ := coreTestApp(t, `[]`)
				calls := 0
				app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
					calls++
					if r.URL.Host != "example.invalid" || r.Header.Get("Authorization") != "Bearer synthetic" {
						t.Errorf("target/auth changed: %s %q", r.URL, r.Header.Get("Authorization"))
					}
					if command[0] == "api" {
						body, _ := io.ReadAll(r.Body)
						if string(body) != value || r.URL.Path != "/capture" {
							t.Errorf("body/path = %q %s", body, r.URL.Path)
						}
					} else if r.URL.Query().Get("query") != value {
						t.Errorf("query = %q", r.URL.Query().Get("query"))
					}
					return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`[]`))}, nil
				})
				if code := app.Run(context.Background(), append(append([]string{}, command...), value)); code != 0 || calls != 1 {
					t.Fatalf("code=%d calls=%d", code, calls)
				}
			}
		})
	}
}

func TestInvocationOwnsGlobalAndLocalOptions(t *testing.T) {
	inv, err := parseInvocation([]string{"--profile", "example", "tools", "export", "tool-a", "--manifest", "--token", "chosen", "--directory", "out"})
	if err != nil || inv.global.profile != "example" || inv.global.token != "chosen" || !inv.flags.bools["manifest"] || inv.flags.values["directory"] != "out" || !reflect.DeepEqual(inv.args, []string{"tools", "export", "tool-a"}) {
		t.Fatalf("inv=%+v err=%v", inv, err)
	}
	inv, err = parseInvocation([]string{"users", "--query", "--help", "list", "--base-url", "https://webui.example.test"})
	if err != nil || inv.help || inv.flags.values["query"] != "--help" || !reflect.DeepEqual(inv.args, []string{"users", "list"}) {
		t.Fatalf("inv=%+v err=%v", inv, err)
	}
}

func TestRemovedOptionSpellingsMakeNoRequests(t *testing.T) {
	for _, args := range [][]string{
		{"--url", "https://webui.example.test", "api", "/capture"},
		{"api", "/capture", "--data-file", "unused"},
		{"manifests", "diff", "--dir", "unused"},
		{"models", "sync", "--confirm", "--data", `{"models":[]}`},
		{"users", "list", "--q", "example"},
		{"scim", "users", "list", "--scim-token", "synthetic", "--startIndex", "1"},
		{"help"}, {"version"}, {"-h"}, {"-v"},
		{"providers", "openai", "config", "set", "--data", `{}`},
		{"skills", "create", "--manifest", "unused"},
		{"knowledge", "sync", "custom-action", "knowledge-a"},
	} {
		t.Run(strings.Join(args, "/"), func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			if code := app.Run(context.Background(), args); code == 0 || *calls != 0 {
				t.Fatalf("accepted removed syntax: code=%d requests=%d", code, *calls)
			}
		})
	}
}

func TestBooleanOptionsUseExactValues(t *testing.T) {
	for _, value := range []string{"true", "false", "TRUE", "False", "0", "1", "typo", ""} {
		inv, err := parseInvocation([]string{"tools", "export", "--manifest=" + value})
		if value != "true" && value != "false" {
			if err == nil {
				t.Fatalf("accepted noncanonical boolean %q", value)
			}
		} else if err != nil || inv.flags.bools["manifest"] != (value == "true") {
			t.Fatalf("value=%q flags=%v err=%v", value, inv.flags.bools, err)
		}
	}
}

func TestRequestBodySourceConflict(t *testing.T) {
	app, calls := coreTestApp(t, `true`)
	if code := app.Run(context.Background(), []string{"api", "/capture", "--method", "POST", "--data", `{}`, "--file", "unused"}); code == 0 || *calls != 0 {
		t.Fatalf("conflicting body sources: code=%d requests=%d", code, *calls)
	}
}
