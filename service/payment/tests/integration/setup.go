//go:build integration

// Package integration is the payment service's integration suite. It boots
// Postgres and Kafka via pkg/testinfra, wires the payment handler against them
// in-process, and exercises the public HTTP API.
//
// The gateway is pkg/fakexendit, served over httptest and driven through the
// real processor.XenditProcessor, so the suite exercises the same HTTP client,
// error classification and webhook payloads as production.
//
// The suite imports nothing from the other services. Where a booking would
// normally be created by the ticketing service, tests seed a transaction
// through the internal endpoint that ticketing itself calls, and where a
// cancelled event would normally arrive from ticketing, tests publish
// event.cancelled straight to Kafka.

package integration

import (
	"context"
	"net/http/httptest"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	sdto "github.com/unedtamps/ticketbus/pkg/dto"
	"github.com/unedtamps/ticketbus/pkg/fakexendit"
	sharedkafka "github.com/unedtamps/ticketbus/pkg/kafka"
	"github.com/unedtamps/ticketbus/pkg/log"
	"github.com/unedtamps/ticketbus/pkg/outbox"
	"github.com/unedtamps/ticketbus/pkg/testinfra"
	payapp "github.com/unedtamps/ticketbus/service/payment/internal/application"
	"github.com/unedtamps/ticketbus/service/payment/internal/disbursement"
	payhandler "github.com/unedtamps/ticketbus/service/payment/internal/handler"
	paykafka "github.com/unedtamps/ticketbus/service/payment/internal/kafka"
	paypostgres "github.com/unedtamps/ticketbus/service/payment/internal/postgres"
	"github.com/unedtamps/ticketbus/service/payment/internal/processor"
)

const (
	internalKey   = "test-internal-key"
	webhookToken  = "test-webhook-token"
	consumerGroup = "payment-service-test"

	// xenditAPIKey is the secret half of the Basic auth credential the fake
	// gateway requires on its API routes.
	xenditAPIKey = "test-xendit-api-key"

	// defaultAmount is the price of the single ticket type the transaction
	// tests pretend to have reserved.
	defaultAmount = 10000
)

var (
	testEnv *TestEnv
	once    sync.Once
)

// TestEnv holds the container handles, the wired payment service, the fake
// Xendit gateway, and the base URL the tests drive.
type TestEnv struct {
	payPool   *pgxpool.Pool
	svc       *payapp.PaymentService
	xendit    *fakexendit.Server
	xenditSrv *httptest.Server
	proc      *processor.XenditProcessor
	payURL    string
	srv       *httptest.Server
	infra     *testinfra.Infra
	cancel    context.CancelFunc
}

func TestMain(m *testing.M) {
	code := m.Run()
	if testEnv != nil {
		testEnv.cleanup()
	}
	os.Exit(code)
}

func startContainers() *TestEnv {
	infra, err := testinfra.Start(context.Background(), "payment")
	if err != nil {
		panic(err)
	}

	logger := log.New("payment", "warn")

	// The fake gateway speaks the real Xendit wire format; its webhook URLs are
	// pointed at the payment server once that server knows its own address.
	fx := fakexendit.NewServer(fakexendit.Config{
		APIKey:       xenditAPIKey,
		WebhookToken: webhookToken,
	})
	fxSrv := httptest.NewServer(fx.Handler())

	txnRepo := paypostgres.NewTransactionRepo(infra.Pool)
	refundRepo := paypostgres.NewRefundRepo(infra.Pool)
	refundDestRepo := paypostgres.NewRefundDestinationRepo(infra.Pool)
	payoutRepo := paypostgres.NewPayoutRepo(infra.Pool, "xendit")
	xenditProcessor := processor.NewXenditProcessor(
		fxSrv.URL+"/v1", fxSrv.URL, "/v2/payouts", xenditAPIKey,
	)
	payConsumer := paykafka.NewPaymentConsumer(
		infra.Brokers, consumerGroup, 1,
		sharedkafka.NewRetryPolicy(3, 10, 50, 500),
		sharedkafka.NewDLQPublisher(infra.Producer, "payment.dlq-test"),
	)

	svc := payapp.NewPaymentService(
		txnRepo, refundRepo, refundDestRepo, payoutRepo, xenditProcessor, payConsumer,
		logger, "xendit", []string{"ID_QRIS", "ID_BCA_VA"},
	)

	handler := payhandler.NewPaymentHandler(svc, internalKey, webhookToken)
	srv := httptest.NewServer(handler.Routes())
	fx.SetWebhookURLs(
		srv.URL+"/api/payments/webhook",
		srv.URL+"/api/payments/webhook/payout",
	)

	ctxBg, cancelBg := context.WithCancel(context.Background())

	go outbox.NewWorker(infra.Pool, infra.Producer, logger, 1, 200,
		[]string{"payment.completed", "payment.expired", "payout.completed",
			sdto.TopicRefundCompleted}).Run(ctxBg)
	// One shared engine drives both ledgers; reconciliation every second so the
	// async-confirmation tests resolve fast.
	go disbursement.NewRunner(
		infra.Pool,
		disbursement.NewPayoutLedger(payoutRepo),
		disbursement.NewRefundLedger(refundRepo),
		xenditProcessor,
		logger,
		100, 1, 1,
	).Run(ctxBg)
	go func() { _ = svc.StartConsumer(ctxBg) }()
	svc.StartExpiryPoller(ctxBg, 1)

	// Allow the outbox worker and Kafka writer to warm up; the first produce
	// to a topic can block for seconds on a fresh broker.
	time.Sleep(8 * time.Second)

	return &TestEnv{
		payPool:   infra.Pool,
		svc:       svc,
		xendit:    fx,
		xenditSrv: fxSrv,
		proc:      xenditProcessor,
		payURL:    srv.URL,
		srv:       srv,
		infra:     infra,
		cancel:    cancelBg,
	}
}

func getTestEnv() *TestEnv {
	once.Do(func() { testEnv = startContainers() })
	return testEnv
}

func (env *TestEnv) cleanup() {
	env.cancel()
	env.srv.Close()
	env.xenditSrv.Close()
	env.infra.Close(context.Background())
}
