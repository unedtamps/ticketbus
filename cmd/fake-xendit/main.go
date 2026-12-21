// Command fake-xendit runs the Fake Xendit HTTP server as a standalone
// process, so a docker-compose stack can point the payment service at a
// controllable gateway instead of api.xendit.co.
package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/unedtamps/ticketbus/pkg/fakexendit"
	"github.com/unedtamps/ticketbus/pkg/log"
)

func main() {
	logger := log.New("fake-xendit", "info")

	cfg := fakexendit.Config{
		APIKey:            env("XENDIT_API_KEY", "fake-xendit-key"),
		SessionWebhookURL: os.Getenv("WEBHOOK_SESSION_URL"),
		PayoutWebhookURL:  os.Getenv("WEBHOOK_PAYOUT_URL"),
		WebhookToken:      os.Getenv("WEBHOOK_CALLBACK_TOKEN"),
		CheckoutBaseURL:   env("CHECKOUT_BASE_URL", "https://fake-xendit.local/checkout"),
	}
	server := fakexendit.NewServer(cfg)
	port := env("PORT", "8090")

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           server.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("fake-xendit starting", "port", port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("fake-xendit shutting down")
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		logger.Error("failed to shut down", "error", err)
	}
}

// env returns the environment variable or fallback when it is empty.
func env(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}
