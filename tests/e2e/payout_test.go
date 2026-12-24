//go:build e2e

package e2e

// payout_test.go — organizer payout through the real stack with the fake-xendit
// gateway, including the risk-tiered review gate, payouts are requested against
// an event that has ended and whose buyer-complaint hold window (3s in the e2e
// stack) has closed. The gateway accepts disbursements asynchronously (PENDING,
// like Xendit's rails), so the tests drive the confirmation — success and
// failure — the way the gateway's webhook would, and assert the full
// choreography: ticketing → payment → gateway → confirmation → ticketing.
//
// Three risk triggers hold a payout for proof and admin review before any money
// moves: an open buyer complaint, the organizer's first payout ever, and a
// collectable amount at or above the high-amount threshold. The fixtures stay
// below that threshold, so the tests exercise the first two.
// Per-service failure/retry edge cases live in the payment integration suite.

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestE2E_Payout_FullFlow(t *testing.T) {
	env := getTestEnv()
	admin := env.loginAdmin(t)
	eo := env.registerEO(t)

	// Two paid tickets: the payout amount is the sum of completed,
	// non-refunded transactions.
	eventID, tt := env.endedEventWithSales(t, eo, 2)
	env.setPayoutAccount(t, eo, "BCA", "1234567890", "E2E Organizer")

	// The organizer's first payout ever is held for proof even with no
	// complaint and an amount far below the high-amount threshold.
	req := env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "needs_proof", req.Status,
		"a first payout must be held for proof before the gateway sees it")
	assert.Contains(t, req.ReviewReasons, "first_payout")
	assert.NotContains(t, req.ReviewReasons, "complaint")
	assert.NotContains(t, req.ReviewReasons, "high_amount")

	// Round 1: the organizer uploads proof; the attempt moves to review.
	evidence := env.submitPayoutProof(t, eo, eventID, "Venue entrance and ticket scan logs", 2)
	require.Equal(t, 1, evidence.Round, "the first submission is round 1")
	require.Len(t, evidence.ImageURLs, 2)

	// Verify the uploaded proof photo is actually stored in fake-s3 and
	// publicly readable via the resolved S3 public URL.
	imgResp, err := http.Get(evidence.ImageURLs[0])
	require.NoError(t, err)
	_ = imgResp.Body.Close()
	assert.Equal(t, http.StatusOK, imgResp.StatusCode, "proof photo should be downloadable from fake-s3")
	assert.Equal(t, "image/png", imgResp.Header.Get("Content-Type"))

	payout := env.payoutStatus(t, eo, eventID)
	require.Equal(t, "under_review", payout.Status)
	require.Len(t, payout.EvidenceSubmissions, 1)
	assert.Equal(t, "Venue entrance and ticket scan logs", payout.EvidenceSubmissions[0].Clarification)

	// The admin asks for one more photo; the attempt goes back to the organizer
	// with the note attached so they know what was missing.
	const note = "Please upload venue entrance photo"
	require.Equal(t, "needs_proof", env.adminRequestMoreProof(t, admin, eventID, note))
	detail := env.adminGetPayoutDetail(t, admin, eventID)
	require.Equal(t, "needs_proof", detail.Status)
	require.Equal(t, note, detail.ReviewNote)

	// Round 2: the resubmission is recorded as a second evidence round.
	evidence = env.submitPayoutProof(t, eo, eventID, "Venue entrance photo attached", 1)
	require.Equal(t, 2, evidence.Round, "a resubmission is the next round")

	detail = env.adminGetPayoutDetail(t, admin, eventID)
	require.Equal(t, "under_review", detail.Status)
	require.Len(t, detail.EvidenceSubmissions, 2, "both proof rounds are kept")
	assert.Equal(t, 1, detail.EvidenceSubmissions[0].Round)
	assert.Equal(t, 2, detail.EvidenceSubmissions[1].Round)
	assert.Equal(t, note, detail.EvidenceSubmissions[0].AdminNote,
		"the request-proof note sits next to the round it referred to")

	// Approval releases the payout to the payment service.
	require.Equal(t, "pending", env.adminApprovePayout(t, admin, eventID),
		"approval dispatches the payout to the gateway")

	// The gateway accepted the disbursement but has not settled it: the
	// confirmation webhook (retried here, like Xendit retries) finalizes it.
	payout = env.confirmPayout(t, eo, eventID, "success", "paid_out", settleTimeout)
	assert.EqualValues(t, 2*tt.PriceRupiah, payout.AmountRupiah,
		"payout should equal the settled booking total")
	assert.Contains(t, payout.ProviderRef, "disb-",
		"fake-xendit payout reference expected, got %q", payout.ProviderRef)
	assert.NotEmpty(t, payout.CompletedAt)
	assert.Equal(t, 1, payout.Attempts)

	// The organizer is established now: no complaint, no prior-payout trigger
	// and an amount below the threshold, so this request auto-withdraws.
	req = env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "pending", req.Status,
		"an established organizer with no risk trigger pays out without proof")
	assert.Empty(t, req.ReviewReasons)

	// There is nothing left to collect, so this attempt settles as no_earnings
	// while the event keeps its paid_out state and its original total — the
	// same transactions are never paid twice.
	pollFor(t, settleTimeout, pollInterval, func() bool {
		return env.payoutStatus(t, eo, eventID).Attempts == 2
	}, "second payout attempt to be recorded")

	payout = env.payoutStatus(t, eo, eventID)
	assert.Equal(t, "paid_out", payout.Status)
	assert.EqualValues(t, 2*tt.PriceRupiah, payout.AmountRupiah,
		"a further payout must not pay the same transactions twice")
	assert.Equal(t, 2, payout.Attempts, "the second attempt is recorded")
}

// A payout the gateway accepted but then rejected: the failed confirmation
// records an organizer-facing reason on the attempt. The raw gateway code is
// translated, never stored or shown to the organizer.
func TestE2E_Payout_WebhookFailed(t *testing.T) {
	env := getTestEnv()
	admin := env.loginAdmin(t)
	eo := env.registerEO(t)

	eventID, _ := env.endedEventWithSales(t, eo, 1)
	env.setPayoutAccount(t, eo, "BCA", "1234567890", "E2E Organizer")

	// A first payout is held for proof; it only reaches the gateway once the
	// admin approves it.
	req := env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "needs_proof", req.Status)
	require.Contains(t, req.ReviewReasons, "first_payout")

	env.submitPayoutProof(t, eo, eventID, "Venue and ticket scan evidence", 1)
	require.Equal(t, "pending", env.adminApprovePayout(t, admin, eventID))

	payout := env.confirmPayout(t, eo, eventID, "failed", "failed", settleTimeout)
	assert.Equal(t, "failed", payout.Status)
	assert.Contains(t, payout.FailureReason, "Payout tertunda karena kendala saldo",
		"failure reason should explain the payout failure: %q", payout.FailureReason)
	assert.NotContains(t, payout.FailureReason, "Refund",
		"a failed payout is not a refund")
	assert.NotContains(t, payout.FailureReason, "INSUFFICIENT_BALANCE",
		"the raw gateway enum must not leak to the organizer")
	assert.Contains(t, payout.ProviderRef, "disb-",
		"even a failed attempt records which gateway payout it belongs to")
}

// A buyer complaint holds the payout through the request gate. Once the admin
// upholds it as fraud, the payout is rejected and the event is cancelled, which
// cascades to the buyer's booking through Kafka.
func TestE2E_Payout_ComplaintAndFraudReject(t *testing.T) {
	env := getTestEnv()
	admin := env.loginAdmin(t)
	eo := env.registerEO(t)

	// The event is live and has sold one ticket; the buyer complains about the
	// window that is still open (start_at → end_at + hold window).
	eventID, _, endAt, cust, bookingID := env.soldEvent(t, eo, 1)
	complaint := env.fileComplaint(t, cust, eventID, "event_not_held", "The event never took place")
	require.Equal(t, "open", complaint.Status)

	env.waitPastHoldWindow(t, endAt)
	env.setPayoutAccount(t, eo, "BCA", "1234567890", "E2E Organizer")

	// The open complaint is a risk trigger, so the payout is held for proof.
	req := env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "needs_proof", req.Status)
	assert.Contains(t, req.ReviewReasons, "complaint",
		"an open complaint must hold the payout for review")

	env.submitPayoutProof(t, eo, eventID, "Photos of the event in progress", 1)
	detail := env.adminGetPayoutDetail(t, admin, eventID)
	require.Equal(t, "under_review", detail.Status)
	assert.Equal(t, 1, detail.OpenComplaintsCount, "the complaint is still open during review")

	// The admin rejects the proof as fraudulent.
	require.Equal(t, "rejected", env.adminRejectPayout(
		t, admin, eventID, "The proof is fraudulent: stock images, not this venue"))

	payout := env.waitPayoutStatus(t, eo, eventID, "rejected", settleTimeout)
	assert.Equal(t, "rejected", payout.Status)
	assert.NotContains(t, payout.ProviderRef, "disb-",
		"a rejected payout never reached the gateway")

	// Rejection cancels the event, and event.cancelled cancels the booking.
	pollFor(t, settleTimeout, pollInterval, func() bool {
		return env.fetchEvent(t, eventID).Event.Status == "cancelled"
	}, "event to be cancelled by the payout rejection")
	env.waitBookingStatus(t, cust, bookingID, "cancelled", settleTimeout)
}
