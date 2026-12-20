package processor

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/unedtamps/ticketbus/service/payment/internal/domain"
)

func TestXenditCreatePayout_RequestShape(t *testing.T) {
	var gotPath, gotAuth, gotIdem string
	var gotBody map[string]interface{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotIdem = r.Header.Get("Idempotency-Key")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"po-1","reference_id":"payout-1","status":"ACCEPTED"}`))
	}))
	defer srv.Close()

	p := NewXenditProcessor("http://unused/v1", srv.URL, "/v2/payouts", "secret-key")
	result, err := p.CreatePayout(context.Background(), domain.PayoutRequest{
		ReferenceID:       "payout-1",
		IdempotencyKey:    "payout-payout-1-1",
		AmountRupiah:      15000,
		Currency:          "IDR",
		BankCode:          "bca",
		AccountNumber:     "1234567890",
		AccountHolderName: "Budi",
		Description:       "Event payout evt-1",
	})
	require.NoError(t, err)

	assert.Equal(t, "/v2/payouts", gotPath)
	assert.Equal(t,
		"Basic "+base64.StdEncoding.EncodeToString([]byte("secret-key:")),
		gotAuth)
	assert.Equal(t, "payout-payout-1-1", gotIdem)

	assert.Equal(t, "payout-1", gotBody["reference_id"])
	assert.Equal(t, "IDR", gotBody["currency"])
	assert.Equal(t, "ID_BCA", gotBody["channel_code"])
	assert.EqualValues(t, 15000, gotBody["amount"])
	assert.Equal(t, "DIRECT_DISBURSEMENT", gotBody["type"])

	props, ok := gotBody["channel_properties"].(map[string]interface{})
	require.True(t, ok, "channel_properties missing: %v", gotBody)
	assert.Equal(t, "Budi", props["account_holder_name"])
	assert.Equal(t, "1234567890", props["account_number"])

	assert.Equal(t, "po-1", result.ProviderRef)
	assert.Equal(t, "ACCEPTED", result.Status)
}

func TestXenditGetPayout_StatusAndFailureCode(t *testing.T) {
	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"po-1","reference_id":"payout-1","status":"FAILED","failure_code":"INSUFFICIENT_BALANCE"}`))
	}))
	defer srv.Close()

	p := NewXenditProcessor("http://unused/v1", srv.URL, "/v2/payouts", "key")
	result, err := p.GetPayout(context.Background(), "po-1")
	require.NoError(t, err)

	assert.Equal(t, "/v2/payouts/po-1", gotPath)
	assert.Equal(t, "po-1", result.ProviderRef)
	assert.Equal(t, "FAILED", result.Status)
	assert.Equal(t, "INSUFFICIENT_BALANCE", result.FailureCode)
}

func TestXenditGetPayout_ErrorClassification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"error_code":"DATA_NOT_FOUND","message":"payout not found"}`))
	}))
	defer srv.Close()

	p := NewXenditProcessor("http://unused/v1", srv.URL, "/v2/payouts", "key")
	_, err := p.GetPayout(context.Background(), "po-unknown")
	require.Error(t, err)
	assert.True(t, domain.IsPermanentProcessorError(err), "a 404 on GET is a permanent answer")
}

func TestXenditCreatePayout_ErrorClassification(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		permanent bool
	}{
		{"bad request is permanent", http.StatusBadRequest, true},
		{"unsupported channel is permanent", http.StatusUnprocessableEntity, true},
		{"rate limit is retryable", http.StatusTooManyRequests, false},
		{"server error is retryable", http.StatusInternalServerError, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error_code":"API_VALIDATION_ERROR","message":"nope"}`))
			}))
			defer srv.Close()

			p := NewXenditProcessor("http://unused/v1", srv.URL, "/v2/payouts", "key")
			_, err := p.CreatePayout(context.Background(), domain.PayoutRequest{
				ReferenceID: "payout-1", IdempotencyKey: "k", AmountRupiah: 10000, Currency: "IDR",
			})
			require.Error(t, err)
			assert.Equal(t, tc.permanent, domain.IsPermanentProcessorError(err))
		})
	}
}

func TestXenditCreateSession_RequestShape(t *testing.T) {
	var gotMethod, gotPath, gotAuth, gotIdem, gotContentType string
	var gotBody map[string]interface{}

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotIdem = r.Header.Get("Idempotency-Key")
		gotContentType = r.Header.Get("Content-Type")
		require.NoError(t, json.NewDecoder(r.Body).Decode(&gotBody))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"payment_session_id":"ps-1",
			"reference_id":"booking-1",
			"status":"ACTIVE",
			"checkout_url":"https://checkout.xendit.test/ps-1",
			"expires_at":"2026-01-01T10:15:00Z"
		}`))
	}))
	defer srv.Close()

	p := NewXenditProcessor(srv.URL, srv.URL, "/v2/payouts", "secret-key")
	expiresAt := time.Date(2026, 1, 1, 10, 15, 0, 0, time.UTC)
	result, err := p.CreateSession(
		context.Background(),
		"booking-1",
		25000,
		"IDR",
		expiresAt,
		[]string{"ID_QRIS"},
		"budi@example.com",
	)
	require.NoError(t, err)

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/sessions", gotPath)
	assert.Equal(t,
		"Basic "+base64.StdEncoding.EncodeToString([]byte("secret-key:")),
		gotAuth)
	assert.Equal(t, "booking-1", gotIdem)
	assert.Contains(t, gotContentType, "application/json")

	assert.Equal(t, "booking-1", gotBody["reference_id"])
	assert.Equal(t, "PAY", gotBody["session_type"])
	assert.Equal(t, "PAYMENT_LINK", gotBody["mode"])
	assert.EqualValues(t, 25000, gotBody["amount"])
	assert.Equal(t, "IDR", gotBody["currency"])
	assert.Equal(t, "ID", gotBody["country"])
	assert.Equal(t, "2026-01-01T10:15:00Z", gotBody["expires_at"])
	// The channel list is deliberately not sent: Xendit enables every channel
	// activated for the account when it is omitted.
	assert.NotContains(t, gotBody, "allowed_payment_channels")

	customer, ok := gotBody["customer"].(map[string]interface{})
	require.True(t, ok, "customer missing: %v", gotBody)
	assert.Equal(t, "booking-1", customer["reference_id"])
	assert.Equal(t, "INDIVIDUAL", customer["type"])
	assert.Equal(t, "budi@example.com", customer["email"])
	detail, ok := customer["individual_detail"].(map[string]interface{})
	require.True(t, ok, "individual_detail missing: %v", customer)
	assert.Equal(t, "budi", detail["given_names"])

	metadata, ok := gotBody["merchant_metadata"].(map[string]interface{})
	require.True(t, ok, "merchant_metadata missing: %v", gotBody)
	assert.Equal(t, "booking-1", metadata["booking_id"])

	assert.Equal(t, "ps-1", result.ProviderRef)
	assert.Equal(t, "https://checkout.xendit.test/ps-1", result.PaymentLinkURL)
	assert.True(t, expiresAt.Equal(result.ExpiresAt))
}

func TestXenditGetSession_PathAndParsing(t *testing.T) {
	var gotMethod, gotPath, gotIdem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotIdem = r.Header.Get("Idempotency-Key")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"payment_session_id":"ps-42",
			"status":"COMPLETED",
			"payment_link_url":"https://checkout.xendit.test/ps-42",
			"expires_at":"2026-02-03T04:05:06Z"
		}`))
	}))
	defer srv.Close()

	p := NewXenditProcessor(srv.URL, srv.URL, "/v2/payouts", "key")
	result, err := p.GetSession(context.Background(), "ps-42")
	require.NoError(t, err)

	assert.Equal(t, http.MethodGet, gotMethod)
	assert.Equal(t, "/sessions/ps-42", gotPath)
	assert.Empty(t, gotIdem, "GET is not idempotency-keyed")

	assert.Equal(t, "ps-42", result.ProviderRef)
	// checkout_url is absent, so the payment_link_url fallback is used.
	assert.Equal(t, "https://checkout.xendit.test/ps-42", result.PaymentLinkURL)
	assert.Equal(t,
		time.Date(2026, 2, 3, 4, 5, 6, 0, time.UTC),
		result.ExpiresAt)
}

func TestXenditCancelSession_PathAndMethod(t *testing.T) {
	var gotMethod, gotPath, gotIdem string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotIdem = r.Header.Get("Idempotency-Key")
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()

	p := NewXenditProcessor(srv.URL, srv.URL, "/v2/payouts", "key")
	require.NoError(t, p.CancelSession(context.Background(), "ps-7"))

	assert.Equal(t, http.MethodPost, gotMethod)
	assert.Equal(t, "/sessions/ps-7/cancel", gotPath)
	assert.Empty(t, gotIdem)
}

func TestXenditCreateSession_ErrorClassification(t *testing.T) {
	cases := []struct {
		name      string
		status    int
		auth      bool
		permanent bool
		retryable bool
	}{
		{"unauthorized is an auth error", http.StatusUnauthorized, true, false, false},
		{"forbidden is an auth error", http.StatusForbidden, true, false, false},
		{"bad request is permanent", http.StatusBadRequest, false, true, false},
		{"unprocessable entity is permanent", http.StatusUnprocessableEntity, false, true, false},
		{"rate limit is retryable", http.StatusTooManyRequests, false, false, true},
		{"server error is retryable", http.StatusInternalServerError, false, false, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{"error_code":"ERROR","message":"nope"}`))
			}))
			defer srv.Close()

			p := NewXenditProcessor(srv.URL, srv.URL, "/v2/payouts", "key")
			_, err := p.CreateSession(
				context.Background(), "booking-1", 10000, "IDR", time.Now().Add(time.Hour), nil, "a@b.c",
			)
			require.Error(t, err)
			assert.Equal(t, tc.auth, domain.IsAuthProcessorError(err),
				"IsAuthProcessorError = %v", err)
			assert.Equal(t, tc.permanent, domain.IsPermanentProcessorError(err),
				"IsPermanentProcessorError = %v", err)
			if tc.retryable {
				assert.False(t, domain.IsAuthProcessorError(err))
				assert.False(t, domain.IsPermanentProcessorError(err))
			}
		})
	}
}
