//go:build e2e

package e2e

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

	eventID, tt := env.endedEventWithSales(t, eo, 2)
	env.setPayoutAccount(t, eo, "BCA", "1234567890", "E2E Organizer")

	req := env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "needs_proof", req.Status,
		"a first payout must be held for proof before the gateway sees it")
	assert.Contains(t, req.ReviewReasons, "first_payout")
	assert.NotContains(t, req.ReviewReasons, "complaint")
	assert.NotContains(t, req.ReviewReasons, "high_amount")

	evidence := env.submitPayoutProof(t, eo, eventID, "Venue entrance and ticket scan logs", 2)
	require.Equal(t, 1, evidence.Round, "the first submission is round 1")
	require.Len(t, evidence.ImageURLs, 2)

	imgResp, err := http.Get(evidence.ImageURLs[0])
	require.NoError(t, err)
	_ = imgResp.Body.Close()
	assert.Equal(t, http.StatusOK, imgResp.StatusCode, "proof photo should be downloadable from fake-s3")
	assert.Equal(t, "image/png", imgResp.Header.Get("Content-Type"))

	payout := env.payoutStatus(t, eo, eventID)
	require.Equal(t, "under_review", payout.Status)
	require.Len(t, payout.EvidenceSubmissions, 1)
	assert.Equal(t, "Venue entrance and ticket scan logs", payout.EvidenceSubmissions[0].Clarification)

	const note = "Please upload venue entrance photo"
	require.Equal(t, "needs_proof", env.adminRequestMoreProof(t, admin, eventID, note))
	detail := env.adminGetPayoutDetail(t, admin, eventID)
	require.Equal(t, "needs_proof", detail.Status)
	require.Equal(t, note, detail.ReviewNote)

	evidence = env.submitPayoutProof(t, eo, eventID, "Venue entrance photo attached", 1)
	require.Equal(t, 2, evidence.Round, "a resubmission is the next round")

	detail = env.adminGetPayoutDetail(t, admin, eventID)
	require.Equal(t, "under_review", detail.Status)
	require.Len(t, detail.EvidenceSubmissions, 2, "both proof rounds are kept")
	assert.Equal(t, 1, detail.EvidenceSubmissions[0].Round)
	assert.Equal(t, 2, detail.EvidenceSubmissions[1].Round)
	assert.Equal(t, note, detail.EvidenceSubmissions[0].AdminNote,
		"the request-proof note sits next to the round it referred to")

	require.Equal(t, "pending", env.adminApprovePayout(t, admin, eventID),
		"approval dispatches the payout to the gateway")

	payout = env.confirmPayout(t, eo, eventID, "success", "paid_out", settleTimeout)
	assert.EqualValues(t, 2*tt.PriceRupiah, payout.AmountRupiah,
		"payout should equal the settled booking total")
	assert.Contains(t, payout.ProviderRef, "disb-",
		"fake-xendit payout reference expected, got %q", payout.ProviderRef)
	assert.NotEmpty(t, payout.CompletedAt)
	assert.Equal(t, 1, payout.Attempts)

	req = env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "pending", req.Status,
		"an established organizer with no risk trigger pays out without proof")
	assert.Empty(t, req.ReviewReasons)

	pollFor(t, settleTimeout, pollInterval, func() bool {
		return env.payoutStatus(t, eo, eventID).Attempts == 2
	}, "second payout attempt to be recorded")

	payout = env.payoutStatus(t, eo, eventID)
	assert.Equal(t, "paid_out", payout.Status)
	assert.EqualValues(t, 2*tt.PriceRupiah, payout.AmountRupiah,
		"a further payout must not pay the same transactions twice")
	assert.Equal(t, 2, payout.Attempts, "the second attempt is recorded")
}

func TestE2E_Payout_WebhookFailed(t *testing.T) {
	env := getTestEnv()
	admin := env.loginAdmin(t)
	eo := env.registerEO(t)

	eventID, _ := env.endedEventWithSales(t, eo, 1)
	env.setPayoutAccount(t, eo, "BCA", "1234567890", "E2E Organizer")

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

func TestE2E_Payout_ComplaintAndFraudReject(t *testing.T) {
	env := getTestEnv()
	admin := env.loginAdmin(t)
	eo := env.registerEO(t)

	eventID, _, endAt, cust, bookingID := env.soldEvent(t, eo, 1)
	complaint := env.fileComplaint(t, cust, eventID, "event_not_held", "The event never took place")
	require.Equal(t, "open", complaint.Status)

	env.waitPastHoldWindow(t, endAt)
	env.setPayoutAccount(t, eo, "BCA", "1234567890", "E2E Organizer")

	req := env.requestPayoutState(t, eo, eventID)
	require.Equal(t, "needs_proof", req.Status)
	assert.Contains(t, req.ReviewReasons, "complaint",
		"an open complaint must hold the payout for review")

	env.submitPayoutProof(t, eo, eventID, "Photos of the event in progress", 1)
	detail := env.adminGetPayoutDetail(t, admin, eventID)
	require.Equal(t, "under_review", detail.Status)
	assert.Equal(t, 1, detail.OpenComplaintsCount, "the complaint is still open during review")

	require.Equal(t, "rejected", env.adminRejectPayout(
		t, admin, eventID, "The proof is fraudulent: stock images, not this venue"))

	payout := env.waitPayoutStatus(t, eo, eventID, "rejected", settleTimeout)
	assert.Equal(t, "rejected", payout.Status)
	assert.NotContains(t, payout.ProviderRef, "disb-",
		"a rejected payout never reached the gateway")

	pollFor(t, settleTimeout, pollInterval, func() bool {
		return env.fetchEvent(t, eventID).Event.Status == "cancelled"
	}, "event to be cancelled by the payout rejection")
	env.waitBookingStatus(t, cust, bookingID, "cancelled", settleTimeout)
}
