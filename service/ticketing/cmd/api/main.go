package main

import (
	"context"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	bookingpkg "github.com/unedtamps/ticketbus/service/ticketing/internal/application/booking"
	eventpkg "github.com/unedtamps/ticketbus/service/ticketing/internal/application/event"
	eventhandler "github.com/unedtamps/ticketbus/service/ticketing/internal/handler"
	eventkafka "github.com/unedtamps/ticketbus/service/ticketing/internal/kafka"
	ticketingpayment "github.com/unedtamps/ticketbus/service/ticketing/internal/payment"
	eventpostgres "github.com/unedtamps/ticketbus/service/ticketing/internal/postgres"

	"github.com/unedtamps/ticketbus/pkg/db"
	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
	sharedhttp "github.com/unedtamps/ticketbus/pkg/http"
	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
	"github.com/unedtamps/ticketbus/pkg/log"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/pkg/s3"
	"github.com/unedtamps/ticketbus/pkg/telemetry"
	"github.com/unedtamps/ticketbus/service/ticketing/internal/config"
)

func main() {
	logger := log.New("ticketing-service", "info")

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
		ServiceName:    "ticketing-service",
		ServiceVersion: "dev",
		Environment:    cfg.AppEnv,
	})
	if err != nil {
		logger.Error("failed to init telemetry", "error", err)
		os.Exit(1)
	}

	pool, err := db.NewPool(cfg.DatabaseURL)
	if err != nil {
		logger.Error("failed to connect to database", "error", err)
		os.Exit(1)
	}
	defer pool.Close()

	eventRepo := eventpostgres.NewEventRepo(pool)
	bookingRepo := eventpostgres.NewBookingRepo(pool)
	eventStatusRepo := eventpostgres.NewEventStatusRepo(pool)
	seatCounter := eventpostgres.NewSeatCounter(pool)
	seatReader := eventpostgres.NewSeatReader(pool)
	// Event photos and payout proof live in S3-compatible object storage
	// (Cloudflare R2 in production; fake-s3 in E2E). The client is offline
	// until the first upload.
	images, err := s3.New(s3.Config{
		Endpoint:  cfg.S3Endpoint,
		Secure:    cfg.S3Secure,
		Region:    cfg.S3Region,
		AccessKey: cfg.S3AccessKey,
		SecretKey: cfg.S3SecretKey,
		Bucket:    cfg.S3Bucket,
		PublicURL: cfg.S3PublicURL,
	})
	if err != nil {
		logger.Error("failed to create s3 client", "error", err)
		os.Exit(1)
	}
	// The payment client is used only by the outbox REST dispatcher, which
	// runs in the background and creates the payment transaction for each
	// reservation after it commits. The HTTP reserve path never calls payment.
	paymentClient := ticketingpayment.NewClient(cfg.PaymentServiceURL, cfg.InternalAPIKey, cfg.PaymentTimeoutSec)
	restDispatcher := ticketingpayment.NewDispatcher(pool, paymentClient, logger, cfg.RestDispatchPollMs)

	kafkaBrokers := strings.Split(cfg.KafkaBrokers, ",")
	kafkaProducer := sharedkafka.NewProducer(kafkaBrokers)
	consumerRetry := sharedkafka.NewRetryPolicy(
		cfg.ConsumerMaxAttempts, cfg.ConsumerRetryBaseMs,
		cfg.ConsumerRetryMaxMs, cfg.ConsumerRetryBudgetMs,
	)
	dlqPublisher := sharedkafka.NewDLQPublisher(kafkaProducer, cfg.ConsumerDLQTopic)
	consumer := eventkafka.NewTicketingConsumer(
		kafkaBrokers,
		"ticketing-service",
		cfg.ConsumerConcurrency,
		consumerRetry,
		dlqPublisher,
	)
	defer consumer.Close()

	outboxStore := outbox.NewStore(pool)
	if err := sharedkafka.EnsureTopics(kafkaBrokers, []string{
		"event.cancelled",
		sdomain.TopicTicketIssued,
		"payment.completed", "payment.expired",
		sdomain.TopicPayoutRequested, sdomain.TopicPayoutCompleted,
		sdomain.TopicRefundRequested,
		cfg.ConsumerDLQTopic,
	}, 4, 3); err != nil {
		logger.Error("failed to ensure kafka topics", "error", err)
		os.Exit(1)
	}
	// The Kafka outbox worker publishes only Kafka-bound topics; the
	// payment.initiate rows are delivered by the REST dispatcher instead.
	outboxWorker := outbox.NewWorker(
		pool,
		kafkaProducer,
		logger,
		cfg.OutboxConcurrency,
		cfg.OutboxPollMs,
		[]string{"event.cancelled", sdomain.TopicTicketIssued, sdomain.TopicPayoutRequested, sdomain.TopicRefundRequested},
	)

	bookingSvc := bookingpkg.NewBookingService(
		bookingRepo,
		seatCounter,
		consumer,
		eventStatusRepo,
		outboxStore,
		logger,
		cfg.ReservationTTL,
	)
	eventSvc := eventpkg.NewEventService(
		eventRepo,
		seatReader,
		seatCounter,
		outboxStore,
		images,
	).WithPayoutPolicy(
		time.Duration(cfg.PayoutHoldWindowSec)*time.Second,
		cfg.HighPayoutThresholdRupiah,
	)

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	consumer.OnPayoutCompleted(ctx, func(ctx context.Context, evt sdomain.PayoutCompleted) error {
		return eventSvc.HandlePayoutCompleted(ctx, evt)
	})
	go outboxWorker.Run(ctx)
	go restDispatcher.Run(ctx)
	if err := bookingSvc.StartConsumers(ctx); err != nil {
		logger.Error("failed to start kafka consumers", "error", err)
		os.Exit(1)
	}

	eventHandler := eventhandler.NewEventHandler(eventSvc, images)
	bookingHandler := eventhandler.NewBookingHandler(bookingSvc)
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(sharedhttp.OTelMiddleware())
	r.Use(sharedhttp.RequestLogger(logger, httpMetrics))
	r.Use(middleware.Recoverer)

	r.Get("/api/events/health", func(w http.ResponseWriter, r *http.Request) {
		sharedhttp.OK(w, map[string]string{"status": "ok", "service": "ticketing-service"})
	})
	r.Get("/api/bookings/health", func(w http.ResponseWriter, r *http.Request) {
		sharedhttp.OK(w, map[string]string{"status": "ok", "service": "ticketing-service"})
	})
	eventHandler.Routes(r)
	bookingHandler.Routes(r)

	srv := &http.Server{Addr: ":" + cfg.Port, Handler: r}
	go func() {
		logger.Info("ticketing-service starting", "env", cfg.AppEnv, "port", cfg.Port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			logger.Error("server failed", "error", err)
			os.Exit(1)
		}
	}()

	quit := make(chan os.Signal, 1)
	signal.Notify(quit, syscall.SIGINT, syscall.SIGTERM)
	<-quit

	logger.Info("ticketing-service shutting down")
	cancel()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	_ = srv.Shutdown(shutdownCtx)
	if err := shutdownTelemetry(shutdownCtx); err != nil {
		logger.Error("failed to flush telemetry", "error", err)
	}
}
