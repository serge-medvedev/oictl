package cli

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

func TestAnalyticsFiltersAndForbiddenRedaction(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/analytics/models":
			if r.URL.Query().Get("start_date") != "1700000000" || r.URL.Query().Get("group_id") != "ops" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `{"models":[{"model_id":"m1","count":2}]}`)
		case "/api/v1/analytics/messages":
			if r.URL.Query().Get("model_id") != "m1" || r.URL.Query().Get("limit") != "25" {
				t.Fatalf("query = %s", r.URL.RawQuery)
			}
			_, _ = io.WriteString(w, `[]`)
		case "/api/v1/analytics/summary":
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"detail":"bad sk-admin"}`)
		default:
			t.Fatalf("unexpected request %s", r.URL.String())
		}
	}))
	defer server.Close()

	app, out, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-admin"})
	if code := app.Run(context.Background(), []string{"analytics", "models", "--start-date", "1700000000", "--group-id", "ops"}); code != 0 {
		t.Fatalf("models code=%d stderr=%q", code, errOut.String())
	}
	if !strings.Contains(out.String(), "MODEL_ID") || !strings.Contains(out.String(), "m1") {
		t.Fatalf("analytics table = %q", out.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"analytics", "messages", "--model-id", "m1", "--limit", "25", "--output", "json"}); code != 0 || out.String() != `[]` {
		t.Fatalf("messages code=%d stdout=%q stderr=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := app.Run(context.Background(), []string{"analytics", "summary"}); code == 0 || !strings.Contains(errOut.String(), "403 Forbidden") {
		t.Fatalf("summary code=%d stderr=%q", code, errOut.String())
	}
	if strings.Contains(errOut.String(), "sk-admin") || !strings.Contains(errOut.String(), "<redacted>") {
		t.Fatalf("stderr did not redact token: %q", errOut.String())
	}
}

func TestAnalyticsEndpointQueryFlags(t *testing.T) {
	reports := []struct{ command, allowed string }{
		{"models", "start-date end-date group-id"},
		{"users", "start-date end-date group-id limit"},
		{"messages", "start-date end-date user-id model-id chat-id skip limit"},
		{"summary", "start-date end-date group-id"},
		{"daily", "start-date end-date group-id granularity"},
		{"tokens", "start-date end-date group-id"},
		{"models chats model-a", "start-date end-date skip limit order-by direction"},
		{"models overview model-a", "days"},
	}
	for _, report := range reports {
		for _, flag := range strings.Fields(report.allowed) {
			t.Run(report.command+"/"+flag, func(t *testing.T) {
				calls := 0
				app, _, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
					calls++
					key := strings.ReplaceAll(flag, "-", "_")
					if r.URL.Query().Get(key) != "value" || len(r.URL.Query()) != 1 {
						t.Errorf("query=%s", r.URL.RawQuery)
					}
					_, _ = io.WriteString(w, `{}`)
				})
				args := append([]string{"analytics"}, strings.Fields(report.command)...)
				args = append(args, "--"+flag, "value", "--output", "json")
				if code := app.Run(context.Background(), args); code != 0 || calls != 1 {
					t.Fatalf("allowed: code=%d calls=%d stderr=%s", code, calls, errOut)
				}
			})
		}
	}
}

func TestAnalyticsMessagesPreserveServerPrecedence(t *testing.T) {
	calls := 0
	app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
		calls++
		want := url.Values{"chat_id": {"chat-a"}, "model_id": {"model-a"}, "user_id": {"user-a"}, "start_date": {"1"}, "end_date": {"2"}, "skip": {"3"}, "limit": {"4"}}
		if !reflect.DeepEqual(r.URL.Query(), want) {
			t.Errorf("query=%v want=%v", r.URL.Query(), want)
		}
		_, _ = io.WriteString(w, `[{"chat_id":"chat-a","model_id":"other-model","user_id":"other-user"}]`)
	})
	args := []string{"analytics", "messages", "--chat-id", "chat-a", "--model-id", "model-a", "--user-id", "user-a", "--start-date", "1", "--end-date", "2", "--skip", "3", "--limit", "4", "--output", "json"}
	if code := app.Run(context.Background(), args); code != 0 || calls != 1 || !strings.Contains(out.String(), "other-user") {
		t.Fatalf("code=%d calls=%d stdout=%s stderr=%s", code, calls, out, errOut)
	}
}

func TestAnalyticsExplicitTableEnvelopes(t *testing.T) {
	cases := []struct {
		name      string
		args      []string
		body      string
		wantCell  string
		badBody   string
		wantError string
	}{
		{"models", []string{"analytics", "models"}, `{"models":[{"model_id":"m1","count":2}]}`, "m1", `{"items":[{"model_id":"m1"}]}`, "response must contain models"},
		{"models chats", []string{"analytics", "models", "chats", "m1"}, `{"chats":[{"chat_id":"c1","title":"Review"}],"total":1}`, "Review", `{"items":[{"chat_id":"c1"}]}`, "response must contain chats"},
		{"models overview", []string{"analytics", "models", "overview", "m1"}, `{"history":[{"date":"2026-01-01","count":2}],"tags":[{"tag":"ops","count":1}]}`, "HISTORY", `true`, "response cannot be rendered as a table"},
		{"users", []string{"analytics", "users"}, `{"users":[{"user_id":"u1","name":"Alice"}],"total":1}`, "Alice", `{"items":[{"user_id":"u1"}]}`, "response must contain users"},
		{"messages", []string{"analytics", "messages"}, `[{"chat_id":"c1","model_id":"m1"}]`, "c1", `true`, "response cannot be rendered as a table"},
		{"summary", []string{"analytics", "summary"}, `{"total_messages":5,"total_chats":2,"total_models":1,"total_users":1}`, "TOTAL_MESSAGES", `true`, "response cannot be rendered as a table"},
		{"daily", []string{"analytics", "daily"}, `{"data":[{"date":"2026-01-01","count":3}]}`, "2026-01-01", `{"items":[{"date":"2026-01-01"}]}`, "response must contain data"},
		{"tokens", []string{"analytics", "tokens"}, `{"models":[{"model_id":"m1","total_tokens":42}],"total_input_tokens":10,"total_output_tokens":32,"total_tokens":42}`, "42", `{"data":[{"model_id":"m1"}]}`, "response must contain models"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, out, errOut := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.body)
			})
			if code := app.Run(context.Background(), tc.args); code != 0 || !strings.Contains(out.String(), tc.wantCell) {
				t.Fatalf("valid code=%d out=%q stderr=%q", code, out.String(), errOut.String())
			}

			badApp, badOut, badErr := surfaceTestApp(t, nil, func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, tc.badBody)
			})
			if code := badApp.Run(context.Background(), tc.args); code == 0 || badOut.Len() != 0 || !strings.Contains(badErr.String(), tc.wantError) {
				t.Fatalf("bad code=%d out=%q stderr=%q want=%q", code, badOut.String(), badErr.String(), tc.wantError)
			}
		})
	}
}
