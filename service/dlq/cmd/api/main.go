package main

import (
	"context"
	"errors"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	shareddb "github.com/unedtamps/ticketbus/pkg/db"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
	"github.com/unedtamps/ticketbus/pkg/log"
	"github.com/unedtamps/ticketbus/pkg/telemetry"
	"github.com/unedtamps/ticketbus/service/dlq/internal/application"
	"github.com/unedtamps/ticketbus/service/dlq/internal/config"
	"github.com/unedtamps/ticketbus/service/dlq/internal/handler"
	dlqkafka "github.com/unedtamps/ticketbus/service/dlq/internal/kafka"
	"github.com/unedtamps/ticketbus/service/dlq/internal/postgres"
)

func main() {
	logger := log.New("dlq-service", "info")

	cfg, err := config.Load()
	if err != nil {
		logger.Error("failed to load config", "error", err)
		os.Exit(1)
	}
	if err := cfg.Validate(); err != nil {
		logger.Error("invalid config", "error", err)
		os.Exit(1)
	}

	shutdownTelemetry, httpMetrics, err := telemetry.Init(context.Background(), telemetry.Config{
		ServiceName:    "dlq-service",
		ServiceVersion: "dev",
		Environment:    cfg.AppEnv,
	})
	if err != nil {
		logger.Error("failed to init telemetry", "error", err)
		os.Exit(1)
	}

	pool, err := shareddb.NewPool(cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	brokers := strings.Split(cfg.KafkaBrokers, ",")
	producer := sharedkafka.NewProducer(brokers)
	defer producer.Close()

	repo := postgres.NewDeadLetterRepo(pool)
	publisher := dlqkafka.NewPublisher(producer)
	svc := application.NewService(repo, publisher, logger)
	ingester := dlqkafka.NewIngester(repo, logger)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	retry := sharedkafka.NewRetryPolicy(
		cfg.ConsumerMaxAttempts, cfg.ConsumerRetryBaseMs, cfg.ConsumerRetryMaxMs, 0,
	)
	for _, topic := range cfg.Topics() {
		group := cfg.ConsumerGroupPrefix + "-" + sanitize(topic)
		consumer := sharedkafka.NewConsumer(
			brokers,
			topic,
			group,
			sharedkafka.WithConcurrency(1),
			sharedkafka.WithRetry(retry),
			sharedkafka.WithLogger(logger),
		)
		defer consumer.Close()

		go func(topic string, consumer *sharedkafka.Consumer) {
			for ctx.Err() == nil {
				if err := consumer.Consume(ctx, ingester.Handle); err != nil {
					// A topic can be missing while the producing service has not
					// started yet. Keep the consumer alive and retry.
					logger.Error("dead letter consumer stopped, retrying", "topic", topic, "error", err)
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(2 * time.Second):
				}
			}
		}(topic, consumer)
		logger.Info("dead letter ingest started", "topic", topic, "group", group)
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(sharedhttp.OTelMiddleware())
	r.Use(sharedhttp.RequestLogger(logger, httpMetrics))
	r.Use(middleware.Recoverer)
	r.Use(sharedhttp.WithUserContext)

	r.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
		sharedhttp.OK(w, map[string]string{"status": "ok", "service": "dlq-service"})
	})

	r.Mount("/", handler.NewDeadLetterHandler(svc).Routes(r))

	srv := &http.Server{Addr: ":" + cfg.Port, Handler: r}

	go func() {
		logger.Info("dlq-service starting", "env", cfg.AppEnv, "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("dlq-service shutting down")
	cancel()

	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		logger.Error("failed to flush telemetry", "error", err)
	}
}

func sanitize(topic string) string {
	return strings.NewReplacer(".", "-", "_", "-", " ", "-").Replace(topic)
}
