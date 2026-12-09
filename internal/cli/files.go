package cli

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"os"
	"path/filepath"
	"strings"
)

func (a *App) runFiles(ctx context.Context, opts globalOptions, flags commandFlags, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Usage: oictl files <upload|list|search|count|get|status|content|html-content|named-content|data-content|update-content|rename|delete|delete-all>
`)
		return 0
	}
	action := args[0]
	pos := args[1:]
	switch action {
	case "list", "search", "count", "delete-all":
		if err := requireArgs(pos, 0, "oictl files "+action); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
	}
	switch action {
	case "upload":
		if err := requireArgs(pos, 1, "oictl files upload <path>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, contentType, err := multipartFileBody(pos[0], flags.values["metadata"])
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		path := appendQuery("/api/v1/files/", map[string]string{"process": flags.values["process"], "process_in_background": flags.values["process-in-background"]})
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: path, body: body, contentType: contentType, authRequired: true})
	case "list":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/files/", map[string]string{"content": flags.values["content"], "page": flags.values["page"]}), authRequired: true})
	case "search":
		filename := firstNonEmpty(flags.values["filename"], "*")
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: appendQuery("/api/v1/files/search", map[string]string{"filename": filename, "skip": flags.values["skip"], "limit": flags.values["limit"], "content": flags.values["content"]}), authRequired: true})
	case "count":
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/files/count", authRequired: true})
	case "get", "status", "content", "html-content", "data-content", "delete":
		if err := requireArgs(pos, 1, "oictl files "+action+" <file-id>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		paths := map[string]string{"get": "/api/v1/files/" + url.PathEscape(pos[0]), "status": "/api/v1/files/" + url.PathEscape(pos[0]) + "/process/status", "content": "/api/v1/files/" + url.PathEscape(pos[0]) + "/content", "html-content": "/api/v1/files/" + url.PathEscape(pos[0]) + "/content/html", "data-content": "/api/v1/files/" + url.PathEscape(pos[0]) + "/data/content", "delete": "/api/v1/files/" + url.PathEscape(pos[0])}
		method := http.MethodGet
		if action == "delete" {
			method = http.MethodDelete
		}
		return a.execute(ctx, opts, requestSpec{method: method, path: paths[action], authRequired: true})
	case "named-content":
		if err := requireArgs(pos, 2, "oictl files named-content <file-id> <file-name>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodGet, path: "/api/v1/files/" + url.PathEscape(pos[0]) + "/content/" + url.PathEscape(pos[1]), authRequired: true})
	case "update-content":
		if err := requireArgs(pos, 1, "oictl files update-content <file-id> --file content.json"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		body, err := requestBody(flags)
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/files/" + url.PathEscape(pos[0]) + "/data/content/update", body: body, authRequired: true})
	case "rename":
		if err := requireArgs(pos, 1, "oictl files rename <file-id> --name <name>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if strings.TrimSpace(flags.values["name"]) == "" {
			fmt.Fprintln(a.err, "files rename requires --name")
			return 1
		}
		return a.execute(ctx, opts, requestSpec{method: http.MethodPost, path: "/api/v1/files/" + url.PathEscape(pos[0]) + "/rename", body: jsonBody(map[string]string{"filename": flags.values["name"]}), authRequired: true})
	case "delete-all":
		return a.execute(ctx, opts, requestSpec{method: http.MethodDelete, path: "/api/v1/files/all", authRequired: true})
	}
	fmt.Fprintf(a.err, "unknown files command %q\n", action)
	return 1
}

func multipartFileBody(path string, metadata string) (io.Reader, string, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, "", err
	}
	defer file.Close()
	// Inspect a bounded prefix without losing it from the uploaded bytes.
	prefix := make([]byte, 512)
	n, err := io.ReadFull(file, prefix)
	if err != nil && err != io.EOF && err != io.ErrUnexpectedEOF {
		return nil, "", err
	}
	contentType := mime.TypeByExtension(strings.ToLower(filepath.Ext(path)))
	if contentType == "" {
		contentType = http.DetectContentType(prefix[:n])
	}
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	headers := make(textproto.MIMEHeader)
	headers.Set("Content-Disposition", mime.FormatMediaType("form-data", map[string]string{"name": "file", "filename": filepath.Base(path)}))
	headers.Set("Content-Type", contentType)
	part, err := writer.CreatePart(headers)
	if err != nil {
		return nil, "", err
	}
	if _, err := io.Copy(part, io.MultiReader(bytes.NewReader(prefix[:n]), file)); err != nil {
		return nil, "", err
	}
	if metadata != "" {
		if err := writer.WriteField("metadata", metadata); err != nil {
			return nil, "", err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, "", err
	}
	return &body, writer.FormDataContentType(), nil
}
