package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/ttab/clitools"
	"github.com/ttab/elephant-public-api/elephant/hub/v1/hubv1connect"
	"github.com/ttab/elephantine"
	"github.com/urfave/cli/v3"
	"golang.org/x/oauth2"
)

// hubEndpointName is the endpoint that names the hub, both in the
// installation's clitools environment and in the hub's own, as hub-cli
// login writes it.
const hubEndpointName = "hub"

// hubScopes is what eleconf asks the hub's issuer for. The hub authorises
// a person by role, not scope; these are the scopes hub-cli asks for.
var hubScopes = []string{"email"}

// hubConfig is eleconf's own configuration of the hub for one clitools
// environment. The hub's address is the "hub" endpoint of the
// installation's clitools environment, but clitools holds one OIDC provider
// per environment and the hub validates tokens of its own issuer, so the
// hub's provider lives in a clitools environment of its own, named after
// the hub's host as hub-cli login names it. This file ties the
// installation's environment to it.
type hubConfig struct {
	// ClientID is the client the hub's /.well-known/cli-auth names.
	ClientID string `json:"client_id"`
	// AuthEnvironment is the clitools environment that holds the hub's
	// OIDC configuration and eleconf's hub token.
	AuthEnvironment string `json:"auth_environment"`
}

// hubConfigPath is where the hub configuration of a clitools environment
// is kept: "[user config dir]/eleconf/hub/<environment>.json". The
// environment is the resolved one, so an alias shares its target's hub.
func hubConfigPath(env string) (string, error) {
	dir, err := clitools.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("get user config dir: %w", err)
	}

	return filepath.Join(dir, appName, "hub", env+".json"), nil
}

// resolveEnvironment answers the environment an alias refers to, or the
// environment itself.
func resolveEnvironment(env string) (string, error) {
	if env == "" {
		return "", errors.New(
			"no environment given: pass --env or set ENV")
	}

	conf, err := clitools.NewConfigurationHandler(
		appName, clitools.DefaultApplicationID, env)
	if err != nil {
		return "", fmt.Errorf("load environment %s: %w", env, err)
	}

	return conf.Environment(), nil
}

func loadHubConfig(env string) (hubConfig, error) {
	resolved, err := resolveEnvironment(env)
	if err != nil {
		return hubConfig{}, err
	}

	path, err := hubConfigPath(resolved)
	if err != nil {
		return hubConfig{}, err
	}

	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return hubConfig{}, fmt.Errorf(
			"no hub configured for environment %s: run eleconf hub login --env %s <hub-url>",
			resolved, env)
	} else if err != nil {
		return hubConfig{}, fmt.Errorf("read hub configuration: %w", err)
	}

	var cfg hubConfig

	err = json.Unmarshal(data, &cfg)
	if err != nil {
		return hubConfig{}, fmt.Errorf("parse hub configuration %s: %w", path, err)
	}

	if cfg.ClientID == "" || cfg.AuthEnvironment == "" {
		return hubConfig{}, fmt.Errorf(
			"incomplete hub configuration in %s: run eleconf hub login --env %s <hub-url>",
			path, env)
	}

	return cfg, nil
}

func saveHubConfig(env string, cfg hubConfig) error {
	path, err := hubConfigPath(env)
	if err != nil {
		return err
	}

	err = os.MkdirAll(filepath.Dir(path), 0o700)
	if err != nil {
		return fmt.Errorf("create hub configuration directory: %w", err)
	}

	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("marshal hub configuration: %w", err)
	}

	err = os.WriteFile(path, data, 0o600)
	if err != nil {
		return fmt.Errorf("write hub configuration: %w", err)
	}

	return nil
}

func hubCommand(envFlag cli.Flag) *cli.Command {
	return &cli.Command{
		Name:        "hub",
		Description: "Configure the hub schemas are read from",
		Commands: []*cli.Command{
			{
				Name:      "login",
				Usage:     "Configure the hub for an environment and sign in to it",
				ArgsUsage: "<hub-url>",
				Description: "Reads the hub's sign-in configuration from " +
					"<hub-url>/.well-known/cli-auth, signs in to the hub's " +
					"issuer and records the hub for the environment.",
				Flags:  []cli.Flag{envFlag},
				Action: hubLoginAction,
			},
		},
	}
}

func hubLoginAction(ctx context.Context, cmd *cli.Command) error {
	hubURL, err := normaliseHubURL(cmd.Args().First())
	if err != nil {
		return err
	}

	env, err := resolveEnvironment(cmd.String("env"))
	if err != nil {
		return err
	}

	auth, err := fetchCLIAuth(ctx, hubURL)
	if err != nil {
		return err
	}

	u, err := url.Parse(hubURL)
	if err != nil {
		return fmt.Errorf("parse hub URL: %w", err)
	}

	// The same environment name hub-cli login uses, so that both tools
	// share the hub's OIDC configuration. Tokens are kept per tool.
	authEnv := u.Host

	handler, err := clitools.NewConfigurationHandler(
		appName, auth.ClientID, authEnv)
	if err != nil {
		return fmt.Errorf("load the hub's environment %s: %w", authEnv, err)
	}

	err = handler.SetOIDCConfigURL(ctx, auth.OpenIDConfiguration)
	if err != nil {
		return fmt.Errorf("set the hub's OIDC configuration: %w", err)
	}

	handler.AddEndpoints(map[string]string{
		hubEndpointName: hubURL,
	})

	_, err = handler.GetAccessToken(ctx, hubScopes)
	if err != nil {
		return fmt.Errorf("sign in to the hub: %w", err)
	}

	err = handler.Save()
	if err != nil {
		return fmt.Errorf("save the hub's environment: %w", err)
	}

	// The hub's address goes beside the installation's own endpoints.
	inst, err := clitools.NewConfigurationHandler(
		appName, clitools.DefaultApplicationID, env)
	if err != nil {
		return fmt.Errorf("load environment %s: %w", env, err)
	}

	inst.AddEndpoints(map[string]string{
		hubEndpointName: hubURL,
	})

	err = inst.Save()
	if err != nil {
		return fmt.Errorf("save environment %s: %w", env, err)
	}

	err = saveHubConfig(env, hubConfig{
		ClientID:        auth.ClientID,
		AuthEnvironment: authEnv,
	})
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Signed in to %s for environment %s\n", hubURL, env)

	return nil
}

func normaliseHubURL(raw string) (string, error) {
	if raw == "" {
		return "", errors.New("usage: eleconf hub login --env <env> <hub-url>")
	}

	if !strings.HasPrefix(raw, "http://") &&
		!strings.HasPrefix(raw, "https://") {
		raw = "https://" + raw
	}

	raw = strings.TrimRight(raw, "/")

	u, err := url.Parse(raw)
	if err != nil {
		return "", fmt.Errorf("parse hub URL: %w", err)
	}

	if u.Host == "" {
		return "", fmt.Errorf("hub URL %q names no host", raw)
	}

	return raw, nil
}

type cliAuth struct {
	OpenIDConfiguration string `json:"openid_configuration"`
	ClientID            string `json:"client_id"`
}

func fetchCLIAuth(ctx context.Context, hubURL string) (_ cliAuth, outErr error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet,
		hubURL+"/.well-known/cli-auth", nil)
	if err != nil {
		return cliAuth{}, fmt.Errorf("create cli-auth request: %w", err)
	}

	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return cliAuth{}, fmt.Errorf("fetch the hub's cli-auth: %w", err)
	}

	defer elephantine.Close("cli-auth response", res.Body, &outErr)

	if res.StatusCode != http.StatusOK {
		return cliAuth{}, fmt.Errorf("the hub's cli-auth answered %s", res.Status)
	}

	var auth cliAuth

	err = json.NewDecoder(res.Body).Decode(&auth)
	if err != nil {
		return cliAuth{}, fmt.Errorf("parse the hub's cli-auth: %w", err)
	}

	if auth.OpenIDConfiguration == "" || auth.ClientID == "" {
		return cliAuth{}, errors.New("incomplete cli-auth answer from the hub")
	}

	return auth, nil
}

// getHubClient answers a hub client that acts as the person running
// eleconf, signed in to the hub's issuer, for the environment.
func getHubClient(
	ctx context.Context, env string,
) (hubv1connect.HubServiceClient, error) {
	cfg, err := loadHubConfig(env)
	if err != nil {
		return nil, err
	}

	inst, err := clitools.NewConfigurationHandler(
		appName, clitools.DefaultApplicationID, env)
	if err != nil {
		return nil, fmt.Errorf("load environment %s: %w", env, err)
	}

	hubURL, ok := inst.GetEndpoint(hubEndpointName)
	if !ok {
		return nil, fmt.Errorf(
			"no hub endpoint configured for environment %s: run eleconf hub login --env %s <hub-url>",
			inst.Environment(), env)
	}

	handler, err := clitools.NewConfigurationHandler(
		appName, cfg.ClientID, cfg.AuthEnvironment)
	if err != nil {
		return nil, fmt.Errorf("load the hub's environment %s: %w",
			cfg.AuthEnvironment, err)
	}

	token, err := handler.GetAccessToken(ctx, hubScopes)
	if err != nil {
		return nil, fmt.Errorf("sign in to the hub: %w", err)
	}

	err = handler.Save()
	if err != nil {
		slog.Warn("failed to save the hub's configuration", "err", err)
	}

	client := oauth2.NewClient(ctx, oauth2.StaticTokenSource(&oauth2.Token{
		AccessToken: token.Token,
	}))

	return hubv1connect.NewHubServiceClient(client, hubURL), nil
}
