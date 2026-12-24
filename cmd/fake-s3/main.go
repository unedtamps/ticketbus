package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/unedtamps/ticketbus/pkg/fakes3"
	"github.com/unedtamps/ticketbus/pkg/log"
)

func main() {
	logger := log.New("fake-s3", "info")
	port := os.Getenv("PORT")
	if port == "" {
		port = "8091"
	}

	s3Srv := fakes3.NewServer()
	httpSrv := &http.Server{
		Addr:    ":" + port,
		Handler: s3Srv.Handler(),
	}

	go func() {
		logger.Info("fake-s3 starting", "port", port)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("fake-s3 failed", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("fake-s3 shutting down")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = httpSrv.Shutdown(ctx)
}
