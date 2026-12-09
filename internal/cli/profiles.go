package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type profileConfig struct {
	BaseURL   string `json:"base_url"`
	Token     string `json:"token,omitempty"`
	SCIMToken string `json:"scim_token,omitempty"`
}

func (a *App) profilePath(name string) (string, error) {
	name = firstNonEmpty(name, a.getenv("OICTL_PROFILE"), "default")
	if strings.ContainsAny(name, `/\`) || name == "." || name == ".." {
		return "", errors.New("profile name must not contain path separators")
	}
	configDir, err := a.userConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(configDir, "oictl", "profiles", name+".json"), nil
}

func (a *App) loadProfile(name string) (profileConfig, error) {
	name = firstNonEmpty(name, a.getenv("OICTL_PROFILE"), "default")
	path, err := a.profilePath(name)
	if err != nil {
		return profileConfig{}, err
	}
	body, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return profileConfig{}, nil
	}
	if err != nil {
		return profileConfig{}, err
	}
	var profile profileConfig
	if err := json.Unmarshal(body, &profile); err != nil {
		return profileConfig{}, fmt.Errorf("read profile %q: %w", name, err)
	}
	return profile, nil
}

func (a *App) saveProfile(name string, profile profileConfig) error {
	path, err := a.profilePath(name)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	body, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	body = append(body, '\n')
	return writeSecureFile(path, body)
}

func (a *App) runProfiles(opts globalOptions, args []string) int {
	if len(args) == 0 {
		fmt.Fprint(a.out, `Manage local oictl profiles.

Usage:
  oictl profiles get <name>
  oictl profiles set <name> --base-url URL [--token TOKEN]
  oictl profiles delete <name>
`)
		return 0
	}
	action := args[0]
	positionals := args[1:]
	switch action {
	case "get":
		if err := requireArgs(positionals, 1, "oictl profiles get <name>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		profile, err := a.loadProfile(positionals[0])
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if profile.Token != "" {
			profile.Token = "<redacted>"
		}
		if profile.SCIMToken != "" {
			profile.SCIMToken = "<redacted>"
		}
		var body bytes.Buffer
		encoder := json.NewEncoder(&body)
		encoder.SetEscapeHTML(false)
		encoder.SetIndent("", "  ")
		_ = encoder.Encode(profile)
		return a.writeOutput(opts.outPath, body.Bytes())
	case "set":
		if err := requireArgs(positionals, 1, "oictl profiles set <name> --base-url URL [--token TOKEN]"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		baseURL := firstNonEmpty(opts.baseURL)
		if baseURL == "" {
			fmt.Fprintln(a.err, "profile base URL is required")
			return 1
		}
		if _, err := parseBaseURL(baseURL); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := a.saveProfile(positionals[0], profileConfig{BaseURL: baseURL, Token: firstNonEmpty(opts.token)}); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		fmt.Fprintln(a.out, "profile saved")
		return 0
	case "delete":
		if err := requireArgs(positionals, 1, "oictl profiles delete <name>"); err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		path, err := a.profilePath(positionals[0])
		if err != nil {
			fmt.Fprintln(a.err, err)
			return 1
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			fmt.Fprintln(a.err, err)
			return 1
		}
		fmt.Fprintln(a.out, "profile deleted")
		return 0
	default:
		fmt.Fprintf(a.err, "unknown profiles command %q\n", action)
		return 1
	}
}
