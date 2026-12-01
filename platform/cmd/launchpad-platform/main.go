package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/kkjorsvik/launchpad/platform/api"
	"github.com/kkjorsvik/launchpad/platform/domain"
	"github.com/kkjorsvik/launchpad/platform/storage/postgres"
)

var (
	_ api.Repository           = (*postgres.Store)(nil)
	_ api.ManagementRepository = (*postgres.Store)(nil)
	_ api.IdentityResolver     = (*postgres.Store)(nil)
)

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Printf("launchpad-platform: %v", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) != 1 {
		return errors.New("usage: launchpad-platform <bootstrap|serve>")
	}
	switch args[0] {
	case "bootstrap":
		return bootstrap()
	case "serve":
		return serve()
	default:
		return errors.New("usage: launchpad-platform <bootstrap|serve>")
	}
}

func bootstrap() error {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	store, err := openStore(ctx)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		return err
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
	issuer, err := requiredEnv("LAUNCHPAD_OIDC_ISSUER")
	if err != nil {
		return err
	}
	subject, err := requiredEnv("LAUNCHPAD_BOOTSTRAP_SUBJECT")
	if err != nil {
		return err
	}
	user, err := store.BootstrapOrganization(ctx, domain.OrganizationID(organizationID), slug, name, issuer, subject)
	if err != nil {
		return err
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
	organizationID, err := requiredEnv("LAUNCHPAD_ORGANIZATION_ID")
	if err != nil {
		return err
	}
	rootCtx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	store, err := openStore(rootCtx)
	if err != nil {
		return err
	}
	defer store.Close()
	if err := store.Migrate(rootCtx); err != nil {
		return err
	}
	issuer, err := requiredEnv("LAUNCHPAD_OIDC_ISSUER")
	if err != nil {
		return err
	}
	audience, err := requiredEnv("LAUNCHPAD_OIDC_AUDIENCE")
	if err != nil {
		return err
	}
	jwksURL, err := requiredEnv("LAUNCHPAD_OIDC_JWKS_URL")
	if err != nil {
		return err
	}
	userInfoURL, err := requiredEnv("LAUNCHPAD_OIDC_USERINFO_URL")
	if err != nil {
		return err
	}
	authenticator, err := api.NewOIDCAuthenticator(rootCtx, api.OIDCConfig{Issuer: issuer, Audience: audience, JWKSURL: jwksURL, UserInfoURL: userInfoURL}, store)
	if err != nil {
		return err
	}
	handler, err := api.NewHandler(domain.OrganizationID(organizationID), store, authenticator)
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              listenAddress,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 * 1024,
	}
	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()
	log.Printf("Launchpad local API listening at http://%s", listenAddress)
	select {
	case <-rootCtx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shut down local API: %w", err)
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("run local API: %w", err)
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
