package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/operational"
	"github.com/kkjorsvik/launchpad/platform/providers"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol"
	"github.com/kkjorsvik/launchpad/platform/sourcecontrol/githubapp"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
	"github.com/kkjorsvik/launchpad/platform/version"
)

var (
	_ api.Repository                   = (*postgres.Store)(nil)
	_ api.ManagementRepository         = (*postgres.Store)(nil)
	_ api.WorkerRepository             = (*postgres.Store)(nil)
	_ api.IdentityResolver             = (*postgres.Store)(nil)
	_ api.DestinationBindingRepository = (*postgres.Store)(nil)
	_ api.TypedReleaseRepository       = (*postgres.Store)(nil)
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stderr, nil))
	slog.SetDefault(logger)
	if err := run(os.Args[1:]); err != nil {
		command := "unknown"
		if len(os.Args) == 2 && (os.Args[1] == "serve" || os.Args[1] == "bootstrap" || os.Args[1] == "version" || os.Args[1] == "--version") {
			command = os.Args[1]
		}
		if command == "unknown" {
			logger.Error("platform_command_failed", "command", command, "stage", errorStage(err), "hint", "usage: launchpad-platform <bootstrap|serve|version>")
		} else {
			logger.Error("platform_command_failed", "command", command, "stage", errorStage(err))
		}
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: launchpad-platform <bootstrap|serve|version>")
	}
	switch args[0] {
	case "version", "--version":
		return version.Write(os.Stdout)
	case "bootstrap":
		return bootstrap()
	case "serve":
		return serve()
	default:
		return errors.New("usage: launchpad-platform <bootstrap|serve|version>")
	}
}

func bootstrap() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := awaitBootstrapStore(ctx, time.Second, openStore)
	if err != nil {
		return atStage("database", err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		return atStage("migration", err)
	}
	organizationID, err := requiredEnv("LAUNCHPAD_ORGANIZATION_ID")
	if err != nil {
		return err
	}
	slug, err := requiredEnv("LAUNCHPAD_ORGANIZATION_SLUG")
	if err != nil {
		return err
	}
	name, err := requiredEnv("LAUNCHPAD_ORGANIZATION_NAME")
	if err != nil {
		return err
	}
	issuer, err := configuredIdentityIssuer()
	if err != nil {
		return err
	}
	subject, err := requiredEnv("LAUNCHPAD_BOOTSTRAP_SUBJECT")
	if err != nil {
		return err
	}
	user, err := store.BootstrapOrganization(ctx, domain.OrganizationID(organizationID), slug, name, issuer, subject)
	if err != nil {
		return atStage("bootstrap", err)
	}
	fmt.Printf("Created organization %s and initial administrator %s.\n", organizationID, user.ID)
	return nil
}

func serve() error {
	listenAddress := os.Getenv("LAUNCHPAD_LISTEN_ADDR")
	if listenAddress == "" {
		listenAddress = "127.0.0.1:8766"
	}
	if err := requireLoopbackAddress(listenAddress); err != nil {
		return err
	}
	metricsAddress := strings.TrimSpace(os.Getenv("LAUNCHPAD_METRICS_LISTEN_ADDR"))
	if metricsAddress != "" {
		host, _, err := net.SplitHostPort(metricsAddress)
		if err != nil || net.ParseIP(host) == nil || !net.ParseIP(host).IsLoopback() {
			return atStage("metrics_configuration", errors.New("metrics must bind to a numeric loopback address"))
		}
	}
	organizationID, err := requiredEnv("LAUNCHPAD_ORGANIZATION_ID")
	if err != nil {
		return err
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	startupCtx, cancelStartup := context.WithTimeout(rootCtx, 60*time.Second)
	defer cancelStartup()
	store, err := openStore(startupCtx)
	if err != nil {
		return atStage("database", err)
	}
	defer store.Close()
	if err := store.Migrate(startupCtx); err != nil {
		return atStage("migration", err)
	}
	cancelStartup()
	config, err := configuredAuth()
	if err != nil {
		return err
	}
	tokenAuthenticator, err := api.NewOIDCAuthenticator(rootCtx, config, store)
	if err != nil {
		return atStage("identity_provider", err)
	}
	var authenticator api.Authenticator = tokenAuthenticator
	var browserWrap func(http.Handler) http.Handler
	if strings.EqualFold(strings.TrimSpace(os.Getenv("LAUNCHPAD_AUTH_PROVIDER")), "workos") {
		cookieSecure, err := optionalBoolEnv("LAUNCHPAD_COOKIE_SECURE", false)
		if err != nil {
			return err
		}
		browserOrigin, err := requiredEnv("LAUNCHPAD_BROWSER_ORIGIN")
		if err != nil {
			return err
		}
		redirectURI, err := requiredEnv("WORKOS_REDIRECT_URI")
		if err != nil {
			return err
		}
		logoutRedirectURI, err := requiredEnv("WORKOS_LOGOUT_REDIRECT_URI")
		if err != nil {
			return err
		}
		cookiePassword, err := requiredEnv("WORKOS_COOKIE_PASSWORD")
		if err != nil {
			return err
		}
		workOSAuth, err := api.NewWorkOSAuthenticator(api.WorkOSAuthConfig{
			ClientID: config.ClientID, RedirectURI: redirectURI, LogoutRedirectURI: logoutRedirectURI,
			Issuer: config.Issuer, CookiePassword: cookiePassword, CookieSecure: cookieSecure, BrowserOrigin: browserOrigin,
		}, tokenAuthenticator)
		if err != nil {
			return atStage("identity_provider", err)
		}
		authenticator, browserWrap = workOSAuth, workOSAuth.Wrap
	} else {
		// Generic OIDC: bearer tokens always; browser login only when the
		// operator configured a client for it.
		oidcBrowser, err := configuredOIDCBrowser(rootCtx, config, tokenAuthenticator, store)
		if err != nil {
			return atStage("identity_provider", err)
		}
		if oidcBrowser != nil {
			authenticator, browserWrap = oidcBrowser, oidcBrowser.Wrap
		}
	}
	workerToken := strings.TrimSpace(os.Getenv("LAUNCHPAD_WORKER_TOKEN"))
	repositoryVerifier, err := configuredRepositoryVerifier()
	if err != nil {
		return err
	}
	credentials, err := providers.NewEnvCredentials(os.Getenv("LAUNCHPAD_PROVIDER_CREDENTIAL_ALLOWLIST"))
	if err != nil {
		return err
	}
	runtime := providers.NewRuntime(store, credentials, repositoryVerifier)
	var workerAuthenticator api.WorkerAuthenticator
	if workerToken != "" {
		workerAuthenticator, err = api.NewStaticWorkerAuthenticator(workerToken)
		if err != nil {
			return err
		}
	}
	handler, err := api.NewHandlerWithProviderRouting(domain.OrganizationID(organizationID), store, authenticator, workerAuthenticator, runtime)
	if err != nil {
		return err
	}
	if browserWrap != nil {
		handler = browserWrap(handler)
	}
	logger := slog.Default()
	ops := operational.New(store.Ping, store.PoolStats, logger)
	server := newAPIServer(listenAddress, ops.Handler(handler), logger)
	var metricsServer *http.Server
	if metricsAddress != "" {
		metricsServer = newMetricsServer(metricsAddress, ops.MetricsHandler(), logger)
	}
	targets, err := openRuntimeListeners(server, metricsServer)
	if err != nil {
		return err
	}
	return runRuntime(rootCtx, targets, ops, logger, shutdownGrace)
}

func configuredRepositoryVerifier() (sourcecontrol.Verifier, error) {
	appID := strings.TrimSpace(os.Getenv("LAUNCHPAD_GITHUB_APP_ID"))
	privateKeyPath := strings.TrimSpace(os.Getenv("LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE"))
	if appID == "" && privateKeyPath == "" {
		return nil, nil
	}
	if appID == "" || privateKeyPath == "" {
		return nil, errors.New("LAUNCHPAD_GITHUB_APP_ID and LAUNCHPAD_GITHUB_APP_PRIVATE_KEY_FILE must be configured together")
	}
	verifier, err := githubapp.New(appID, privateKeyPath)
	if err != nil {
		return nil, fmt.Errorf("configure GitHub App repository verification: %w", err)
	}
	return verifier, nil
}

func configuredIdentityIssuer() (string, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("LAUNCHPAD_AUTH_PROVIDER")))
	if provider == "" || provider == "oidc" {
		return requiredEnv("LAUNCHPAD_OIDC_ISSUER")
	}
	if provider == "workos" {
		return requiredEnv("WORKOS_ISSUER")
	}
	return "", errors.New("LAUNCHPAD_AUTH_PROVIDER must be oidc or workos")
}

func configuredAuth() (api.OIDCConfig, error) {
	provider := strings.ToLower(strings.TrimSpace(os.Getenv("LAUNCHPAD_AUTH_PROVIDER")))
	if provider == "" || provider == "oidc" {
		issuer, err := requiredEnv("LAUNCHPAD_OIDC_ISSUER")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		audience, err := requiredEnv("LAUNCHPAD_OIDC_AUDIENCE")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		jwksURL, err := requiredEnv("LAUNCHPAD_OIDC_JWKS_URL")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		userInfoURL, err := requiredEnv("LAUNCHPAD_OIDC_USERINFO_URL")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		return api.OIDCConfig{Issuer: issuer, Audience: audience, JWKSURL: jwksURL, UserInfoURL: userInfoURL}, nil
	}
	if provider == "workos" {
		issuer, err := requiredEnv("WORKOS_ISSUER")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		clientID, err := requiredEnv("WORKOS_CLIENT_ID")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		jwksURL, err := requiredEnv("WORKOS_JWKS_URL")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		userInfoURL, err := requiredEnv("WORKOS_USERINFO_URL")
		if err != nil {
			return api.OIDCConfig{}, err
		}
		return api.OIDCConfig{Issuer: issuer, Audience: clientID, ClientID: clientID, JWKSURL: jwksURL, UserInfoURL: userInfoURL, UserInfoMethod: http.MethodPost}, nil
	}
	return api.OIDCConfig{}, errors.New("LAUNCHPAD_AUTH_PROVIDER must be oidc or workos")
}

// A freshly admitted Kubernetes Job can start before the network policy
// controller has installed its DNS/database rules. Retry only establishing
// the database connection, never migrations or the bootstrap transaction.
// The caller's existing 30-second deadline bounds all attempts.
func awaitBootstrapStore(ctx context.Context, interval time.Duration, open func(context.Context) (*postgres.Store, error)) (*postgres.Store, error) {
	for {
		store, err := open(ctx)
		if err == nil {
			return store, nil
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, err
		case <-timer.C:
		}
	}
}

func openStore(ctx context.Context) (*postgres.Store, error) {
	connectionString, err := requiredEnv("LAUNCHPAD_DATABASE_URL")
	if err != nil {
		return nil, err
	}
	return postgres.Open(ctx, connectionString)
}

func requiredEnv(name string) (string, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return "", fmt.Errorf("%s must be set", name)
	}
	return value, nil
}

func optionalBoolEnv(name string, defaultValue bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(name))
	if value == "" {
		return defaultValue, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be true or false", name)
	}
	return parsed, nil
}

func requireLoopbackAddress(address string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return fmt.Errorf("invalid local listen address")
	}
	if strings.EqualFold(host, "localhost") {
		return nil
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return errors.New("local API must bind to a loopback address")
	}
	return nil
}
