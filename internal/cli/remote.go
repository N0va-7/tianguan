package cli

import (
	"errors"
	"fmt"
	"net/url"
	"os"

	"tianguan/internal/client"
	"tianguan/internal/config"
	"tianguan/internal/secrets"
)

type codedError struct {
	code int
	err  error
}

func (e *codedError) Error() string { return e.err.Error() }
func withExitCode(code int, err error) error {
	return &codedError{code: code, err: err}
}

func remoteServerURL() string {
	if gf.server != "" {
		return gf.server
	}
	if v := os.Getenv("TIANGUAN_SERVER"); v != "" {
		return v
	}
	if paths, err := config.Resolve(); err == nil {
		if value, err := config.Get(paths.Config, "client.server"); err == nil {
			if text, ok := value.(string); ok && text != "" {
				return text
			}
		}
	}
	return "http://127.0.0.1:7717"
}

func remoteToken() string {
	if gf.token != "" {
		return gf.token
	}
	if v := os.Getenv("TIANGUAN_API_TOKEN"); v != "" {
		return v
	}
	paths, err := config.Resolve()
	if err == nil {
		if store, err := secrets.Open(paths.Secrets); err == nil {
			if token, ok := store.Get("api_token"); ok {
				return token
			}
		}
	}
	return ""
}

func newRemoteClient() (*client.Client, error) {
	return client.New(remoteServerURL(), remoteToken())
}

func classifyRemoteError(err error) error {
	if err == nil {
		return nil
	}
	var apiErr *client.APIError
	if errors.As(err, &apiErr) {
		if apiErr.Status == 401 || apiErr.Status == 403 {
			return withExitCode(ExitUnauthorized, fmt.Errorf("%v (check --token/TIANGUAN_API_TOKEN or secret api_token)", err))
		}
		return err
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return withExitCode(ExitUnreachable, fmt.Errorf("server unreachable at %s: %v", remoteServerURL(), err))
	}
	return err
}
