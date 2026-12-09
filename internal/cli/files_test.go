package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestFilesUploadUsesMultipartAndQueryFlags(t *testing.T) {
	upload := t.TempDir() + "/doc.txt"
	if err := os.WriteFile(upload, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write upload: %v", err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/files/" || r.URL.Query().Get("process") != "false" {
			t.Fatalf("request = %s", r.URL.String())
		}
		if err := r.ParseMultipartForm(1024); err != nil {
			t.Fatalf("parse multipart: %v", err)
		}
		if r.MultipartForm.Value["metadata"][0] != `{"kind":"test"}` {
			t.Fatalf("metadata = %v", r.MultipartForm.Value["metadata"])
		}
		_, _ = io.WriteString(w, `{"id":"file-a"}`)
	}))
	defer server.Close()

	app, _, errOut := newTestApp(t, map[string]string{"OPEN_WEBUI_URL": server.URL, "OPEN_WEBUI_API_KEY": "sk-test"})
	if code := app.Run(context.Background(), []string{"files", "upload", upload, "--process", "false", "--metadata", `{"kind":"test"}`}); code != 0 {
		t.Fatalf("exit code = %d; stderr=%q", code, errOut.String())
	}
}

func TestMultipartMediaTypes(t *testing.T) {
	for _, tc := range []struct {
		name, contentType string
		data              []byte
	}{
		{"sound.wav", "audio/", []byte("RIFF\x04\x00\x00\x00WAVEfmt ")},
		{"sound.mp3", "audio/", []byte("ID3\x04\x00\x00\x00\x00\x00\x00")},
		{"image.png", "image/png", []byte("\x89PNG\r\n\x1a\nimage")},
		{"movie.mp4", "video/mp4", []byte("\x00\x00\x00\x18ftypmp42fixture")},
		{"document.pdf", "application/pdf", []byte("%PDF-1.7\nfixture")},
		{"notes.txt", "text/plain", []byte("plain text\n")},
		{"unknown.example-unknown", "application/octet-stream", []byte{0, 1, 2, 3, 4, 5}},
		{"detected.example-unknown", "image/png", []byte("\x89PNG\r\n\x1a\nimage")},
		{"quoted\"name.txt", "text/plain", []byte("literal filename")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if runtime.GOOS == "windows" && strings.Contains(tc.name, `"`) {
				t.Skip("windows filesystems disallow double quotes in filenames")
			}
			path := filepath.Join(t.TempDir(), tc.name)
			if err := os.WriteFile(path, tc.data, 0600); err != nil {
				t.Fatal(err)
			}
			app, calls := coreTestApp(t, `true`)
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				*calls++
				reader, err := r.MultipartReader()
				if err != nil {
					t.Fatal(err)
				}
				part, err := reader.NextPart()
				if err != nil {
					t.Fatal(err)
				}
				if !strings.HasPrefix(part.Header.Get("Content-Type"), tc.contentType) || part.FormName() != "file" || part.FileName() != tc.name {
					t.Errorf("part=%v filename=%q", part.Header, part.FileName())
				}
				got, err := io.ReadAll(part)
				if err != nil || !bytes.Equal(got, tc.data) {
					t.Errorf("payload=%q err=%v", got, err)
				}
				meta, err := reader.NextPart()
				if err != nil {
					t.Fatal(err)
				}
				got, err = io.ReadAll(meta)
				if err != nil || meta.FormName() != "metadata" || string(got) != `{"label":"example"}` {
					t.Errorf("metadata=%q err=%v", got, err)
				}
				if _, err := reader.NextPart(); err != io.EOF {
					t.Errorf("extra part: %v", err)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`true`)), Header: make(http.Header)}, nil
			})
			if code := app.Run(context.Background(), []string{"files", "upload", path, "--metadata", `{"label":"example"}`}); code != 0 || *calls != 1 {
				t.Errorf("code=%d calls=%d", code, *calls)
			}
		})
	}
}

func TestFilePaginationFilters(t *testing.T) {
	cases := []struct {
		name  string
		args  []string
		query string
	}{
		{"files", []string{"files", "list", "--page", "2", "--content", "false"}, "content=false&page=2"},
		{"search default", []string{"files", "search"}, "filename=%2A"},
		{"search filename", []string{"files", "search", "--filename", "report"}, "filename=report"},
		{"root", []string{"knowledge", "files", "list", "k", "--page", "2", "--include-content", "true", "--limit", "50", "--directory-id=", "--query", "report"}, "directory_id=&include_content=true&limit=50&page=2&query=report"},
		{"knowledge", []string{"knowledge", "files", "list", "k", "--page", "2", "--query", "report", "--order-by", "filename", "--direction", "asc", "--view-option", "all"}, "direction=asc&order_by=filename&page=2&query=report&view_option=all"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			app, _ := coreTestApp(t, `true`)
			app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
				if r.URL.RawQuery != tc.query {
					t.Errorf("query=%q want %q", r.URL.RawQuery, tc.query)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"items":[],"total":0}`)), Header: make(http.Header)}, nil
			})
			if code := app.Run(context.Background(), tc.args); code != 0 {
				t.Fatalf("code=%d", code)
			}
		})
	}
}

func TestFilesRenameFilenameField(t *testing.T) {
	app, calls := coreTestApp(t, `true`)
	if code := app.Run(context.Background(), []string{"files", "rename", "file-a"}); code == 0 || *calls != 0 {
		t.Errorf("missing name: code=%d requests=%d", code, *calls)
	}
	app.httpClient.Transport = roundTripFunc(func(r *http.Request) (*http.Response, error) {
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		if body["filename"] != "renamed.pdf" || len(body) != 1 {
			t.Errorf("wrong rename form: %#v", body)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`true`)), Header: make(http.Header)}, nil
	})
	if code := app.Run(context.Background(), []string{"files", "rename", "file-a", "--name", "renamed.pdf"}); code != 0 {
		t.Fatalf("code=%d", code)
	}
}

func TestFilesScalarBooleanValidationDoesNotContactServer(t *testing.T) {
	upload := filepath.Join(t.TempDir(), "doc.txt")
	if err := os.WriteFile(upload, []byte("hello"), 0o600); err != nil {
		t.Fatalf("write upload: %v", err)
	}
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"files", "list", "--content", "1"}, "--content requires true or false"},
		{[]string{"files", "list", "--content", "FALSE"}, "--content requires true or false"},
		{[]string{"files", "list", "--content"}, "--content requires a value"},
		{[]string{"files", "search", "--content", "yes"}, "--content requires true or false"},
		{[]string{"files", "upload", upload, "--process", "TRUE"}, "--process requires true or false"},
		{[]string{"files", "upload", upload, "--process-in-background", "0"}, "--process-in-background requires true or false"},
	}
	for _, tc := range cases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			app, calls := coreTestApp(t, `true`)
			var out, errOut bytes.Buffer
			app.out = &out
			app.err = &errOut
			if code := app.Run(context.Background(), tc.args); code == 0 || *calls != 0 || out.Len() != 0 || !strings.Contains(errOut.String(), tc.want) {
				t.Fatalf("code=%d calls=%d out=%q err=%q want=%q", code, *calls, out.String(), errOut.String(), tc.want)
			}
		})
	}
}
