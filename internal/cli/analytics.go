package cli

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
)

func (a *App) runAnalytics(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Inspect Open WebUI administrative analytics reports.

Usage:
  oictl analytics <models|users|messages|summary|daily|tokens>
  oictl analytics models <chats|overview> <model-id>

Filters:
  --start-date int  Start epoch timestamp
  --end-date int    End epoch timestamp
  --group-id id     Group filter where supported
  --user-id id      User filter where supported
  --model-id id     Model filter where supported
  --chat-id id      Chat filter where supported
  --skip int        Result offset
  --limit int       Result limit
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	query := map[string]string{
		"start_date":  flags.values["start-date"],
		"end_date":    flags.values["end-date"],
		"group_id":    flags.values["group-id"],
		"user_id":     flags.values["user-id"],
		"model_id":    flags.values["model-id"],
		"chat_id":     flags.values["chat-id"],
		"skip":        flags.values["skip"],
		"limit":       flags.values["limit"],
		"days":        flags.values["days"],
		"granularity": flags.values["granularity"],
		"order_by":    flags.values["order-by"],
		"direction":   flags.values["direction"],
	}
	path := ""
	envelopeKey := ""
	switch action {
	case "models":
		if len(pos) == 0 {
			path = appendQuery("/api/v1/analytics/models", query)
			envelopeKey = "models"
		} else if len(pos) == 2 && (pos[0] == "chats" || pos[0] == "overview") {
			path = "/api/v1/analytics/models/" + url.PathEscape(pos[1]) + "/" + pos[0]
			path = appendQuery(path, query)
			if pos[0] == "chats" {
				envelopeKey = "chats"
			}
		} else {
			fmt.Fprintln(a.err, "usage: oictl analytics models [chats|overview <model-id>]")
			return 1
		}
	case "users", "messages", "summary", "daily", "tokens":
		if err := requireArgs(pos, 0, "oictl analytics "+action); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		path = appendQuery("/api/v1/analytics/"+action, query)
		switch action {
		case "users":
			envelopeKey = "users"
		case "daily":
			envelopeKey = "data"
		case "tokens":
			envelopeKey = "models"
		}
	default:
		fmt.Fprintf(a.err, "unknown analytics command %q\n", action)
		return 1
	}
	return a.executeStructured(ctx, opts, requestSpec{method: http.MethodGet, path: path, authRequired: true}, format, envelopeKey)
}
