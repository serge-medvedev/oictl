package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

func (a *App) runChannels(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		a.printChannelsHelp(a.out)
		return 0
	}
	action := args[0]
	pos := args[1:]
	format := outputFormat(opts, "table")
	simple := func(method, path string, body io.Reader) int {
		return a.executeStructured(ctx, opts, requestSpec{method: method, path: path, body: body, authRequired: true}, format, "")
	}
	channelPath := func(id string, suffix string) string {
		return "/api/v1/channels/" + url.PathEscape(id) + suffix
	}
	switch action {
	case "list":
		if len(pos) != 0 {
			fmt.Fprintln(a.err, "usage: oictl channels list")
			return 1
		}
		return simple(http.MethodGet, "/api/v1/channels/", nil)
	case "get":
		if err := requireArgs(pos, 1, "oictl channels get <channel-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodGet, channelPath(pos[0], ""), nil)
	case "create":
		body, err := requiredBody(flags, "a channel payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, "/api/v1/channels/create", body)
	case "update":
		if err := requireArgs(pos, 1, "oictl channels update <channel-id> --file channel.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requiredBody(flags, "a channel payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return simple(http.MethodPost, channelPath(pos[0], "/update"), body)
	case "delete":
		if err := requireArgs(pos, 1, "oictl channels delete <channel-id> --yes"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.executeStructured(ctx, opts, requestSpec{method: http.MethodDelete, path: channelPath(pos[0], "/delete"), authRequired: true}, outputFormat(opts, "json"), "")
	case "members":
		return a.runChannelMembers(ctx, opts, flags, pos, format)
	case "messages":
		return a.runChannelMessages(ctx, opts, flags, pos, format)
	case "pins":
		return a.runChannelPins(ctx, opts, flags, pos, format)
	case "reactions":
		return a.runChannelReactions(ctx, opts, flags, pos)
	}
	fmt.Fprintf(a.err, "unknown channels command %q\n\n", action)
	a.printChannelsHelp(a.err)
	return 1
}

func (a *App) printChannelsHelp(w io.Writer) {
	fmt.Fprint(w, `Manage Open WebUI channels, members, messages, pins, and reactions.

Usage:
  oictl channels list
  oictl channels get <channel-id>
  oictl channels create (--data JSON | --file path | --file -)
  oictl channels update <channel-id> (--data JSON | --file path | --file -)
  oictl channels delete <channel-id> --yes
  oictl channels members <list|add|remove|active> <channel-id>
  oictl channels messages <list|post|get|data|thread|update|delete> <channel-id> [message-id]
  oictl channels pins <list|set|unset> <channel-id> [message-id]
  oictl channels reactions <add|remove> <channel-id> <message-id> (--data JSON | --file path | --file -)

Commands:
  list                List accessible channels
  get                 Get one channel by ID
  create              Create a channel from pass-through JSON
  update              Update a channel from pass-through JSON
  delete              Delete a channel; requires --yes
  members list        List channel members with --page, --query, --order-by, and --direction
  members add         Add members using pass-through JSON
  members remove      Remove members using pass-through JSON
  members active      Update caller active state using pass-through JSON
  messages list       List messages with --skip and --limit
  messages post       Post a message using pass-through JSON
  messages get        Get one message
  messages data       Get one message data object
  messages thread     List thread replies with --skip and --limit
  messages update     Update a message using pass-through JSON
  messages delete     Delete a message; requires --yes
  pins list           List pinned messages with --page
  pins set            Pin a message
  pins unset          Unpin a message
  reactions add       Add a reaction using pass-through JSON
  reactions remove    Remove a reaction using pass-through JSON
`)
}

func (a *App) runChannelMembers(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) < 2 {
		fmt.Fprintln(a.err, "usage: oictl channels members <list|add|remove|active> <channel-id>")
		return 1
	}
	action, channelID := args[0], args[1]
	if len(args) != 2 {
		fmt.Fprintln(a.err, "unexpected channels members argument")
		return 1
	}
	base := "/api/v1/channels/" + url.PathEscape(channelID)
	spec := requestSpec{authRequired: true}
	envelopeKey := ""
	switch action {
	case "list":
		spec.method = http.MethodGet
		spec.path = appendQuery(base+"/members", map[string]string{"page": flags.values["page"], "query": flags.values["query"], "order_by": flags.values["order-by"], "direction": flags.values["direction"]})
		envelopeKey = "users"
	case "add", "remove":
		body, err := requiredBody(flags, "a member payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodPost
		spec.path = base + "/update/members/" + action
		spec.body = body
		if action == "remove" {
			format = outputFormat(opts, "json")
		}
	case "active":
		body, err := requiredBody(flags, "an active-state payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodPost
		spec.path = base + "/members/active"
		spec.body = body
		format = outputFormat(opts, "json")
	default:
		fmt.Fprintf(a.err, "unknown channels members command %q\n", action)
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, envelopeKey)
}

func (a *App) runChannelMessages(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) < 2 {
		fmt.Fprintln(a.err, "usage: oictl channels messages <list|post|get|data|thread|update|delete> <channel-id> [message-id]")
		return 1
	}
	action, channelID := args[0], args[1]
	base := "/api/v1/channels/" + url.PathEscape(channelID) + "/messages"
	spec := requestSpec{authRequired: true}
	switch action {
	case "list":
		if len(args) != 2 {
			fmt.Fprintln(a.err, "usage: oictl channels messages list <channel-id>")
			return 1
		}
		spec.method = http.MethodGet
		spec.path = appendQuery(base, map[string]string{"skip": flags.values["skip"], "limit": flags.values["limit"]})
	case "post":
		if len(args) != 2 {
			fmt.Fprintln(a.err, "usage: oictl channels messages post <channel-id> --file message.json")
			return 1
		}
		body, err := requiredBody(flags, "a message payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodPost
		spec.path = base + "/post"
		spec.body = body
	case "get", "data", "thread":
		if len(args) != 3 {
			fmt.Fprintf(a.err, "usage: oictl channels messages %s <channel-id> <message-id>\n", action)
			return 1
		}
		spec.method = http.MethodGet
		spec.path = base + "/" + url.PathEscape(args[2])
		if action != "get" {
			spec.path += "/" + action
		}
		if action == "thread" {
			spec.path = appendQuery(spec.path, map[string]string{"skip": flags.values["skip"], "limit": flags.values["limit"]})
		}
	case "update":
		if len(args) != 3 {
			fmt.Fprintln(a.err, "usage: oictl channels messages update <channel-id> <message-id> --file message.json")
			return 1
		}
		body, err := requiredBody(flags, "a message payload is required")
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodPost
		spec.path = base + "/" + url.PathEscape(args[2]) + "/update"
		spec.body = body
	case "delete":
		if len(args) != 3 {
			fmt.Fprintln(a.err, "usage: oictl channels messages delete <channel-id> <message-id> --yes")
			return 1
		}
		if err := requireConfirmation(flags); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		spec.method = http.MethodDelete
		spec.path = base + "/" + url.PathEscape(args[2]) + "/delete"
		format = outputFormat(opts, "json")
	default:
		fmt.Fprintf(a.err, "unknown channels messages command %q\n", action)
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, "")
}

func (a *App) runChannelPins(ctx context.Context, opts globalOptions, flags commandFlags, args []string, format string) int {
	if len(args) < 2 {
		fmt.Fprintln(a.err, "usage: oictl channels pins <list|set|unset> <channel-id> [message-id]")
		return 1
	}
	action, channelID := args[0], args[1]
	base := "/api/v1/channels/" + url.PathEscape(channelID) + "/messages"
	spec := requestSpec{authRequired: true}
	switch action {
	case "list":
		if len(args) != 2 {
			fmt.Fprintln(a.err, "usage: oictl channels pins list <channel-id>")
			return 1
		}
		spec.method = http.MethodGet
		spec.path = appendQuery(base+"/pinned", map[string]string{"page": flags.values["page"]})
	case "set", "unset":
		if len(args) != 3 {
			fmt.Fprintf(a.err, "usage: oictl channels pins %s <channel-id> <message-id>\n", action)
			return 1
		}
		spec.method = http.MethodPost
		spec.path = base + "/" + url.PathEscape(args[2]) + "/pin"
		spec.body = jsonBody(map[string]bool{"is_pinned": action == "set"})
	default:
		fmt.Fprintf(a.err, "unknown channels pins command %q\n", action)
		return 1
	}
	return a.executeStructured(ctx, opts, spec, format, "")
}

func (a *App) runChannelReactions(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) != 3 {
		fmt.Fprintln(a.err, "usage: oictl channels reactions <add|remove> <channel-id> <message-id> (--data JSON | --file path | --file -)")
		return 1
	}
	action := args[0]
	if action != "add" && action != "remove" {
		fmt.Fprintf(a.err, "unknown channels reactions command %q\n", action)
		return 1
	}
	body, err := requiredBody(flags, "a reaction payload is required")
	if err != nil {
		fmt.Fprintln(a.err, err)
		return 1
	}
	path := "/api/v1/channels/" + url.PathEscape(args[1]) + "/messages/" + url.PathEscape(args[2]) + "/reactions/" + action
	return a.executeStructured(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: body, authRequired: true}, outputFormat(opts, "json"), "")
}
