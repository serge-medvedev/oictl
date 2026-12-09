package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type requestSpec struct {
	method       string
	path         string
	body         io.Reader
	contentType  string
	headers      []headerValue
	authRequired bool
	apiKeyHeader string
	bearerToken  string
}

type headerValue struct {
	name  string
	value string
}

type targetSettings struct {
	baseURL url.URL
	token   string
}

type httpStatusError struct {
	status string
	body   string
}

func (e httpStatusError) Error() string {
	return "request failed with " + e.status
}

func (a *App) resolveTarget(opts globalOptions, authRequired bool) (targetSettings, error) {
	profile, err := a.loadProfile(opts.profile)
	if err != nil {
		return targetSettings{}, err
	}

	baseURL := firstNonEmpty(opts.baseURL, a.getenv("OPEN_WEBUI_URL"), profile.BaseURL)
	if baseURL == "" {
		return targetSettings{}, errors.New("Open WebUI URL is required; set --base-url, OPEN_WEBUI_URL, or a profile base_url")
	}
	parsedURL, err := parseBaseURL(baseURL)
	if err != nil {
		return targetSettings{}, err
	}

	token := firstNonEmpty(opts.token, a.getenv("OPEN_WEBUI_API_KEY"), profile.Token)
	if authRequired && token == "" {
		return targetSettings{}, errors.New("OPEN_WEBUI_API_KEY is required; set --token, OPEN_WEBUI_API_KEY, or a profile token")
	}

	return targetSettings{baseURL: *parsedURL, token: token}, nil
}

func parseBaseURL(baseURL string) (*url.URL, error) {
	base, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || base.Scheme == "" || base.Host == "" {
		return nil, errors.New("Open WebUI URL must be an absolute URL")
	}
	return base, nil
}

func joinURL(base url.URL, endpoint string) (string, error) {
	endpoint = strings.TrimSpace(endpoint)
	if endpoint == "" {
		return "", errors.New("endpoint path or URL is required")
	}
	rel, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	if rel.IsAbs() {
		return endpoint, nil
	}
	baseEscapedPath := strings.TrimRight(base.EscapedPath(), "/")
	relEscapedPath := strings.TrimLeft(rel.EscapedPath(), "/")
	base.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(rel.Path, "/")
	if relEscapedPath != strings.TrimLeft(rel.Path, "/") {
		base.RawPath = baseEscapedPath + "/" + relEscapedPath
	}
	base.RawQuery = rel.RawQuery
	return base.String(), nil
}

func appendQuery(path string, pairs map[string]string) string {
	values := url.Values{}
	for key, value := range pairs {
		if strings.TrimSpace(value) != "" {
			values.Set(key, value)
		}
	}
	if len(values) == 0 {
		return path
	}
	return path + "?" + values.Encode()
}

func (a *App) doRequest(ctx context.Context, opts globalOptions, spec requestSpec) (response []byte, requestErr error) {
	secrets := []string{opts.token, spec.bearerToken, a.getenv("OPEN_WEBUI_API_KEY")}
	defer func() { requestErr = redactRequestError(requestErr, secrets...) }()
	target, err := a.resolveTarget(opts, spec.authRequired)
	if err != nil {
		return nil, err
	}
	secrets = append(secrets, target.token)
	targetURL, err := joinURL(target.baseURL, spec.path)
	if err != nil {
		return nil, err
	}
	if spec.method == "" {
		spec.method = http.MethodGet
	}

	duration := 30 * time.Second
	if opts.timeout != "" {
		var err error
		duration, err = time.ParseDuration(opts.timeout)
		if err != nil {
			return nil, fmt.Errorf("parse timeout: %w", err)
		}
		if duration <= 0 {
			return nil, errors.New("timeout must be positive")
		}
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, spec.method, targetURL, spec.body)
	if err != nil {
		return nil, err
	}
	if spec.contentType != "" {
		req.Header.Set("Content-Type", spec.contentType)
	} else if spec.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, header := range spec.headers {
		req.Header.Set(header.name, header.value)
	}
	if spec.bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+spec.bearerToken)
	} else if target.token != "" {
		if spec.apiKeyHeader != "" {
			req.Header.Set(spec.apiKeyHeader, target.token)
		} else {
			req.Header.Set("Authorization", "Bearer "+target.token)
		}
	}

	client := a.httpClient
	if spec.apiKeyHeader != "" && spec.bearerToken == "" && target.token != "" {
		// Clone rather than modifying a shared client. Custom credential headers
		// are not covered by net/http's Authorization redirect protections.
		guarded := *client
		originalPolicy := client.CheckRedirect
		guarded.CheckRedirect = func(next *http.Request, via []*http.Request) error {
			if originalPolicy != nil {
				if err := originalPolicy(next, via); err != nil {
					return err
				}
			} else if len(via) >= 10 {
				return errors.New("stopped after 10 redirects")
			}
			// Origin changes (including ports and HTTPS downgrades) must not
			// transfer the credential. Keep it stripped through the whole chain.
			for _, previous := range via {
				if !sameCredentialOrigin(next.URL, previous.URL) {
					next.Header.Del(spec.apiKeyHeader)
					break
				}
			}
			return nil
		}
		client = &guarded
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer func() { requestErr = errors.Join(requestErr, redactRequestError(resp.Body.Close(), secrets...)) }()
	body, readErr := io.ReadAll(resp.Body)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return nil, errors.Join(httpFailure(resp.StatusCode, body, secrets...), redactRequestError(readErr, secrets...))
	}
	if readErr != nil {
		return nil, readErr
	}
	return body, nil
}

func sameCredentialOrigin(a, b *url.URL) bool {
	port := func(u *url.URL) string {
		if value := u.Port(); value != "" {
			return value
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		return "80"
	}
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}

func redactRequestError(err error, secrets ...string) error {
	if err == nil {
		return nil
	}
	var statusErr httpStatusError
	if errors.As(err, &statusErr) {
		return err
	}
	if text := redactText(err.Error(), secrets...); text != err.Error() {
		return errors.New(text)
	}
	return err
}

func httpFailure(code int, body []byte, secrets ...string) httpStatusError {
	status := strconv.Itoa(code)
	if text := http.StatusText(code); text != "" {
		status += " " + text
	}
	redactedBody := "<redacted non-JSON response body>"
	if json.Valid(body) {
		redactedBody = redactText(string(body), secrets...)
	}
	return httpStatusError{status: status, body: redactedBody}
}

func (a *App) execute(ctx context.Context, opts globalOptions, spec requestSpec) int {
	body, err := a.doRequest(ctx, opts, spec)
	if err != nil {
		return a.failRequest(err, opts.token, spec.bearerToken)
	}
	return a.writeOutput(opts.outPath, body)
}

func (a *App) failRequest(err error, secrets ...string) int {
	var statusErr httpStatusError
	if errors.As(err, &statusErr) {
		fmt.Fprintln(a.err, err)
		if statusErr.body != "" {
			fmt.Fprintln(a.err, statusErr.body)
		}
	} else {
		fmt.Fprintln(a.err, redactText(err.Error(), secrets...))
	}
	return 1
}

func (a *App) executeStructured(ctx context.Context, opts globalOptions, spec requestSpec, format, envelopeKey string) int {
	body, err := a.doRequest(ctx, opts, spec)
	if err != nil {
		return a.failRequest(err, opts.token, spec.bearerToken)
	}
	if strings.TrimSpace(opts.outPath) == "" && format == "table" {
		var decoded any
		if err := json.Unmarshal(body, &decoded); err != nil {
			return a.failRequest(fmt.Errorf("decode response: %w", err), opts.token, spec.bearerToken)
		}
		if envelopeKey != "" {
			object, ok := decoded.(map[string]any)
			if !ok {
				return a.failRequest(fmt.Errorf("response must contain %s", envelopeKey))
			}
			var present bool
			decoded, present = object[envelopeKey]
			if !present {
				return a.failRequest(fmt.Errorf("response must contain %s", envelopeKey))
			}
		}
		if rendered, ok := renderTableValue(decoded); ok {
			return a.writeOutput("", rendered)
		}
		return a.failRequest(errors.New("response cannot be rendered as a table"))
	}
	return a.writeOutput(opts.outPath, body)
}

func (a *App) executeStream(ctx context.Context, opts globalOptions, spec requestSpec) int {
	if err := a.doStream(ctx, opts, spec); err != nil {
		return a.failRequest(err, opts.token, spec.bearerToken)
	}
	return 0
}

func (a *App) doStream(ctx context.Context, opts globalOptions, spec requestSpec) (retErr error) {
	secrets := []string{opts.token, spec.bearerToken, a.getenv("OPEN_WEBUI_API_KEY")}
	defer func() { retErr = redactRequestError(retErr, secrets...) }()
	target, err := a.resolveTarget(opts, spec.authRequired)
	if err != nil {
		return err
	}
	secrets = append(secrets, target.token)
	targetURL, err := joinURL(target.baseURL, spec.path)
	if err != nil {
		return err
	}
	if spec.method == "" {
		spec.method = http.MethodGet
	}
	if opts.timeout != "" {
		duration, err := time.ParseDuration(opts.timeout)
		if err != nil {
			return fmt.Errorf("parse timeout: %w", err)
		}
		if duration <= 0 {
			return errors.New("timeout must be positive")
		}
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, duration)
		defer cancel()
	}
	req, err := http.NewRequestWithContext(ctx, spec.method, targetURL, spec.body)
	if err != nil {
		return err
	}
	if spec.contentType != "" {
		req.Header.Set("Content-Type", spec.contentType)
	} else if spec.body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	for _, header := range spec.headers {
		req.Header.Set(header.name, header.value)
	}
	if target.token != "" {
		req.Header.Set("Authorization", "Bearer "+target.token)
	}
	resp, err := a.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { retErr = errors.Join(retErr, redactRequestError(resp.Body.Close(), secrets...)) }()
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		body, readErr := io.ReadAll(resp.Body)
		return errors.Join(httpFailure(resp.StatusCode, body, secrets...), redactRequestError(readErr, secrets...))
	}
	out := a.out
	if path := strings.TrimSpace(opts.outPath); path != "" {
		file, err := openSecureOutput(path)
		if err != nil {
			return fmt.Errorf("write output: %w", err)
		}
		defer func() { retErr = errors.Join(retErr, redactRequestError(file.Close(), secrets...)) }()
		out = file
	}
	_, err = io.Copy(out, resp.Body)
	return err
}

func requestBody(flags commandFlags) (io.Reader, error) {
	data := flags.values["data"]
	file := flags.values["file"]
	sources := 0
	for _, key := range []string{"data", "file"} {
		if _, present := flags.values[key]; present {
			sources++
		}
	}
	if sources > 1 {
		return nil, errors.New("use only one of --data or --file")
	}
	if _, present := flags.values["data"]; present {
		return strings.NewReader(data), nil
	}
	if _, present := flags.values["file"]; !present {
		return nil, nil
	}
	if file == "" {
		return nil, errors.New("--file requires a nonempty path")
	}
	if file == "-" {
		return os.Stdin, nil
	}
	body, err := os.ReadFile(file)
	if err != nil {
		return nil, fmt.Errorf("read request body file: %w", err)
	}
	return bytes.NewReader(body), nil
}

func requiredBody(flags commandFlags, message string) (io.Reader, error) {
	body, err := requestBody(flags)
	if err != nil {
		return nil, err
	}
	if body == nil {
		return nil, errors.New(message)
	}
	return body, nil
}

func inventoryBody(body io.Reader, field string, allowEmpty bool) (io.Reader, error) {
	data, err := io.ReadAll(body)
	if err != nil {
		return nil, err
	}
	var envelope map[string]json.RawMessage
	if err := json.Unmarshal(data, &envelope); err != nil {
		return nil, fmt.Errorf("%s inventory must be an object: %w", field, err)
	}
	raw, present := envelope[field]
	if !present || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, fmt.Errorf("inventory requires an explicit %s array", field)
	}
	var records []map[string]json.RawMessage
	if err := json.Unmarshal(raw, &records); err != nil {
		return nil, fmt.Errorf("decode %s inventory: %w", field, err)
	}
	for _, record := range records {
		if record == nil {
			return nil, fmt.Errorf("each %s inventory record must be an object", field)
		}
	}
	if len(records) == 0 && !allowEmpty {
		return nil, fmt.Errorf("empty %s inventory requires --yes", field)
	}
	return bytes.NewReader(data), nil
}

func jsonBody(value any) io.Reader {
	body, _ := json.Marshal(value)
	return bytes.NewReader(body)
}

func isHTTPMethod(value string) bool {
	switch value {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
		return true
	default:
		return false
	}
}
