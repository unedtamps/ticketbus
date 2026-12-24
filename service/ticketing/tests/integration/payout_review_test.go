//go:build integration

package integration

// payout_review_test.go — the risk-tiered payout gate: hold window, proof
// submission and admin verdicts. The suite is configured with a 2s hold window
// and a 100000 rupiah high-amount threshold (see setup.go).

import (
	"bytes"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	sdomain "github.com/unedtamps/ticketbus/pkg/dto"
)

type payoutRequestResp struct {
	AttemptID     string    `json:"attempt_id"`
	EventID       string    `json:"event_id"`
	Attempt       int       `json:"attempt"`
	Status        string    `json:"status"`
	ReviewReasons []string  `json:"review_reasons"`
	RequestedAt   time.Time `json:"requested_at"`
}

type payoutAttemptResp struct {
	Attempt       int      `json:"attempt"`
	Status        string   `json:"status"`
	ReviewReasons []string `json:"review_reasons"`
	ReviewNote    string   `json:"review_note"`
}

type payoutComplaintResp struct {
	ID          string `json:"id"`
	EventID     string `json:"event_id"`
	UserID      string `json:"user_id"`
	Reason      string `json:"reason"`
	Description string `json:"description"`
	Status      string `json:"status"`
}

// organizerEventRow is the subset of GET /api/events/mine a test reads: the
// identity plus the complaint counts the dashboard shows.
type organizerEventRow struct {
	ID                  string `json:"id"`
	ComplaintsCount     int    `json:"complaints_count"`
	OpenComplaintsCount int    `json:"open_complaints_count"`
}

type payoutEvidenceResp struct {
	Round         int      `json:"round"`
	Clarification string   `json:"clarification"`
	ImageURLs     []string `json:"image_urls"`
	AdminNote     string   `json:"admin_note"`
}

type payoutSummaryResp struct {
	EventID             string                `json:"event_id"`
	Status              string                `json:"status"`
	AmountRupiah        int64                 `json:"amount_rupiah"`
	Attempts            int                   `json:"attempts"`
	AttemptsList        []payoutAttemptResp   `json:"attempts_list"`
	ReviewReasons       []string              `json:"review_reasons"`
	ReviewNote          string                `json:"review_note"`
	OpenComplaintsCount int                   `json:"open_complaints_count"`
	Complaints          []payoutComplaintResp `json:"complaints"`
	EvidenceSubmissions []payoutEvidenceResp  `json:"evidence_submissions"`
	HoldWindowEndsAt    time.Time             `json:"hold_window_ends_at"`
	PayoutEligible      bool                  `json:"payout_eligible"`
}

// getPayout reads the organizer's payout summary.
func (env *TestEnv) getPayout(t *testing.T, eo actor, eventID string) payoutSummaryResp {
	t.Helper()
	resp, body, err := doJSON(http.MethodGet, env.apiURL+"/api/events/"+eventID+"/payout", nil, eo.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "get payout: %s", body)
	var summary payoutSummaryResp
	require.NoError(t, decodeDataPayload(body, &summary), "decode payout: %s", body)
	return summary
}

// adminGetPayout reads the admin's payout summary (evidence included).
func (env *TestEnv) adminGetPayout(t *testing.T, eventID string) payoutSummaryResp {
	t.Helper()
	resp, body, err := doJSON(http.MethodGet,
		env.apiURL+"/api/admin/events/"+eventID+"/payout", nil, adminActor().headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "admin get payout: %s", body)
	var summary payoutSummaryResp
	require.NoError(t, decodeDataPayload(body, &summary), "decode admin payout: %s", body)
	return summary
}

// submitPayoutProof posts a multipart proof submission: a clarification and
// 1-5 PNG images under the "images" field.
func (env *TestEnv) submitPayoutProof(
	t *testing.T, eo actor, eventID, clarification string, images ...[]byte,
) (int, []byte) {
	t.Helper()
	var buf bytes.Buffer
	mw := multipart.NewWriter(&buf)
	require.NoError(t, mw.WriteField("clarification", clarification))
	for i, img := range images {
		fw, err := mw.CreateFormFile("images", fmt.Sprintf("evidence-%d.png", i+1))
		require.NoError(t, err)
		_, err = fw.Write(img)
		require.NoError(t, err)
	}
	require.NoError(t, mw.Close())

	req, err := http.NewRequest(http.MethodPost,
		env.apiURL+"/api/events/"+eventID+"/payout/proof", &buf)
	require.NoError(t, err)
	req.Header.Set("Content-Type", mw.FormDataContentType())
	for k, v := range eo.headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	require.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	require.NoError(t, err)
	return resp.StatusCode, body
}

// adminPayoutAction posts one admin verdict: approve, request-proof or reject.
func (env *TestEnv) adminPayoutAction(t *testing.T, eventID, action string, payload interface{}) (int, []byte) {
	t.Helper()
	resp, body, err := doJSON(http.MethodPost,
		env.apiURL+"/api/admin/events/"+eventID+"/payout/"+action, payload, adminActor().headers)
	require.NoError(t, err)
	return resp.StatusCode, body
}

// fileComplaint posts a buyer complaint.
func (env *TestEnv) fileComplaint(
	t *testing.T, cust actor, eventID, reason, description string,
) (*http.Response, []byte) {
	t.Helper()
	resp, body, err := doJSON(http.MethodPost, env.apiURL+"/api/events/"+eventID+"/complaints",
		map[string]string{"reason": reason, "description": description}, cust.headers)
	require.NoError(t, err)
	return resp, body
}

// establishFirstPayout drives the organizer's first payout all the way to
// paid_out, so the first_payout trigger no longer fires for later events.
func establishFirstPayout(t *testing.T, env *TestEnv, eo actor) {
	t.Helper()
	eventID, _ := setupPublishedEventFor(t, env, eo)
	env.endEvent(t, eventID)

	resp, body := env.requestPayout(t, eo, eventID)
	require.Equal(t, http.StatusAccepted, resp.StatusCode, "first payout request: %s", body)
	var requested payoutRequestResp
	require.NoError(t, decodeDataPayload(body, &requested))
	require.Equal(t, "needs_proof", requested.Status)
	require.Contains(t, requested.ReviewReasons, "first_payout")

	code, body := env.submitPayoutProof(t, eo, eventID, "proof for the first payout", pngBytes)
	require.Equal(t, http.StatusOK, code, "submit proof: %s", body)

	code, body = env.adminPayoutAction(t, eventID, "approve", nil)
	require.Equal(t, http.StatusOK, code, "approve: %s", body)

	env.emitPayoutCompleted(t, eventID, 1, "paid_out", 0, "dis-mock-establish")
	pollFor(t, 20*time.Second, 200*time.Millisecond, func() bool {
		status, _, _ := env.payoutRow(t, eventID)
		return status == "paid_out"
	}, "first payout settled")
}

// TestPayout_RiskTieredReviewWorkflow walks the whole gate end to end: the hold
// window, the first-payout proof loop with an admin request for more proof and
// an approval, a clean auto-withdraw, the high-amount trigger, and a buyer
// complaint that ends in an admin rejection.
func TestPayout_RiskTieredReviewWorkflow(t *testing.T) {
	env := getTestEnv()
	eo := newEO()
	env.setPayoutAccount(t, eo)

	t.Run("hold window blocks the request", func(t *testing.T) {
		eventID, _ := setupPublishedEventFor(t, env, eo)
		// Ended just now: the 2s buyer complaint window is still open.
		env.endEventAgo(t, eventID, 0)

		resp, body := env.requestPayout(t, eo, eventID)
		assert.Equal(t, http.StatusConflict, resp.StatusCode,
			"a payout inside the hold window must be refused: %s", body)
		assert.Contains(t, string(body), "hold")

		summary := env.getPayout(t, eo, eventID)
		assert.False(t, summary.PayoutEligible, "the gate stays closed during the hold window")
		assert.True(t, summary.HoldWindowEndsAt.After(time.Now()))
	})

	t.Run("first payout goes through proof and approval", func(t *testing.T) {
		eventID, _ := setupPublishedEventFor(t, env, eo)
		env.endEvent(t, eventID)

		resp, body := env.requestPayout(t, eo, eventID)
		require.Equal(t, http.StatusAccepted, resp.StatusCode, "request payout: %s", body)
		var requested payoutRequestResp
		require.NoError(t, decodeDataPayload(body, &requested))
		assert.Equal(t, "needs_proof", requested.Status)
		assert.Equal(t, []string{"first_payout"}, requested.ReviewReasons)
		assert.Equal(t, 0, env.outboxCount(t, sdomain.TopicPayoutRequested, eventID),
			"a held payout must not reach the payment service")

		// Round 1: clarification plus two PNGs.
		code, body := env.submitPayoutProof(t, eo, eventID,
			"Crowd photo from the main gate", pngBytes, pngBytes)
		require.Equal(t, http.StatusOK, code, "submit proof: %s", body)

		summary := env.getPayout(t, eo, eventID)
		assert.Equal(t, "under_review", summary.Status)
		require.Len(t, summary.EvidenceSubmissions, 1)
		assert.Equal(t, 1, summary.EvidenceSubmissions[0].Round)
		assert.Len(t, summary.EvidenceSubmissions[0].ImageURLs, 2)

		// The admin sees the same submission with resolved image URLs, and
		// the bytes really landed in object storage.
		adminSummary := env.adminGetPayout(t, eventID)
		assert.Equal(t, "under_review", adminSummary.Status)
		require.Len(t, adminSummary.EvidenceSubmissions, 1)
		urls := adminSummary.EvidenceSubmissions[0].ImageURLs
		require.Len(t, urls, 2)
		for _, u := range urls {
			assert.True(t, strings.HasPrefix(u, env.fakeS3.url+"/test-bucket/payout-evidence/"+eventID+"/"),
				"image_url %q must point at the attempt's evidence prefix", u)
			assert.NotEmpty(t, env.fakeS3.get(strings.TrimPrefix(u, env.fakeS3.url+"/")),
				"uploaded evidence missing for %q", u)
		}

		// The admin asks for a clearer photo: back to needs_proof with a note.
		code, body = env.adminPayoutAction(t, eventID, "request-proof",
			map[string]string{"note": "Need clearer crowd photo"})
		require.Equal(t, http.StatusOK, code, "request proof: %s", body)

		summary = env.getPayout(t, eo, eventID)
		assert.Equal(t, "needs_proof", summary.Status)
		assert.Equal(t, "Need clearer crowd photo", summary.ReviewNote,
			"the admin note must be visible to the organizer")

		// Round 2 with a new image.
		code, body = env.submitPayoutProof(t, eo, eventID, "Closer photo of the crowd", pngBytes)
		require.Equal(t, http.StatusOK, code, "resubmit proof: %s", body)

		summary = env.getPayout(t, eo, eventID)
		assert.Equal(t, "under_review", summary.Status)
		require.Len(t, summary.EvidenceSubmissions, 2, "both rounds stay in the history")
		assert.Equal(t, 1, summary.EvidenceSubmissions[0].Round)
		assert.Equal(t, "Need clearer crowd photo", summary.EvidenceSubmissions[0].AdminNote)
		assert.Equal(t, 2, summary.EvidenceSubmissions[1].Round)
		assert.Len(t, summary.EvidenceSubmissions[1].ImageURLs, 1)

		// Approval releases the payout to the gateway.
		code, body = env.adminPayoutAction(t, eventID, "approve", nil)
		require.Equal(t, http.StatusOK, code, "approve: %s", body)

		summary = env.getPayout(t, eo, eventID)
		assert.Equal(t, "pending", summary.Status)
		assert.Equal(t, 1, env.outboxCount(t, sdomain.TopicPayoutRequested, eventID),
			"approval writes the payout.requested row")

		// The gateway settles the payout: the organizer now has one paid-out
		// attempt, so first_payout stops triggering.
		env.emitPayoutCompleted(t, eventID, 1, "paid_out", 0, "dis-mock-first")
		pollFor(t, 20*time.Second, 200*time.Millisecond, func() bool {
			status, _, _ := env.payoutRow(t, eventID)
			return status == "paid_out"
		}, "first payout settled")
	})

	t.Run("established payout auto-withdraws", func(t *testing.T) {
		eventID, ttIDs := setupPublishedEventFor(t, env, eo)
		cust := newCustomer()
		env.bookAndConfirm(t, cust, eventID, ttIDs[0], 1) // 10000 < threshold
		env.endEvent(t, eventID)

		resp, body := env.requestPayout(t, eo, eventID)
		require.Equal(t, http.StatusAccepted, resp.StatusCode, "request payout: %s", body)
		var requested payoutRequestResp
		require.NoError(t, decodeDataPayload(body, &requested))
		assert.Equal(t, "pending", requested.Status,
			"no complaint, a settled payout before, below the threshold: withdraw")
		assert.Empty(t, requested.ReviewReasons)
		assert.Equal(t, 1, env.outboxCount(t, sdomain.TopicPayoutRequested, eventID),
			"an auto-withdrawn payout writes its payout.requested row")
	})

	t.Run("high amount forces review", func(t *testing.T) {
		ev := createEventRawWith(t, env, eo, "High Amount Event",
			time.Now().Add(-time.Hour), time.Now().Add(24*time.Hour),
			[]map[string]interface{}{
				{"name": "VIP", "price_rupiah": 60000, "quantity": 10, "max_per_order": 5},
			})
		detail := env.eventDetail(t, ev.ID)
		require.Len(t, detail.TicketTypes, 1)
		cust := newCustomer()
		env.bookAndConfirm(t, cust, ev.ID, detail.TicketTypes[0].ID, 2) // 120000 >= threshold
		env.endEvent(t, ev.ID)

		resp, body := env.requestPayout(t, eo, ev.ID)
		require.Equal(t, http.StatusAccepted, resp.StatusCode, "request payout: %s", body)
		var requested payoutRequestResp
		require.NoError(t, decodeDataPayload(body, &requested))
		assert.Equal(t, "needs_proof", requested.Status)
		assert.Contains(t, requested.ReviewReasons, "high_amount")
		assert.NotContains(t, requested.ReviewReasons, "first_payout")
		assert.Equal(t, 0, env.outboxCount(t, sdomain.TopicPayoutRequested, ev.ID))
	})

	t.Run("complaint ends in an admin rejection", func(t *testing.T) {
		eventID, ttIDs := setupPublishedEventFor(t, env, eo)
		booker := newCustomer()
		env.bookAndConfirm(t, booker, eventID, ttIDs[0], 1)
		stranger := newCustomer()

		// Only a confirmed booker may complain.
		resp, body := env.fileComplaint(t, stranger, eventID, "event_not_held", "I was not there")
		assert.Equal(t, http.StatusForbidden, resp.StatusCode,
			"a non-booker must not be able to complain: %s", body)

		resp, body = env.fileComplaint(t, booker, eventID, "event_not_held", "The event never happened")
		require.Equal(t, http.StatusCreated, resp.StatusCode, "file complaint: %s", body)
		var complaint payoutComplaintResp
		require.NoError(t, decodeDataPayload(body, &complaint))
		assert.Equal(t, "open", complaint.Status)
		assert.Equal(t, booker.id, complaint.UserID)

		// One complaint per event per buyer.
		resp, body = env.fileComplaint(t, booker, eventID, "event_not_held", "again")
		assert.Equal(t, http.StatusConflict, resp.StatusCode, "duplicate complaint: %s", body)

		// The buyer can read back their own complaint and the window.
		resp, body, err := doJSON(http.MethodGet,
			env.apiURL+"/api/events/"+eventID+"/complaints/mine", nil, booker.headers)
		require.NoError(t, err)
		require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
		var mine struct {
			Complaint *payoutComplaintResp `json:"complaint"`
		}
		require.NoError(t, decodeDataPayload(body, &mine))
		require.NotNil(t, mine.Complaint)
		assert.Equal(t, complaint.ID, mine.Complaint.ID)

		// The event ends; the open complaint is the only review trigger.
		env.endEvent(t, eventID)
		resp, body = env.requestPayout(t, eo, eventID)
		require.Equal(t, http.StatusAccepted, resp.StatusCode, "request payout: %s", body)
		var requested payoutRequestResp
		require.NoError(t, decodeDataPayload(body, &requested))
		assert.Equal(t, "needs_proof", requested.Status)
		assert.Contains(t, requested.ReviewReasons, "complaint")
		assert.NotContains(t, requested.ReviewReasons, "first_payout")
		assert.NotContains(t, requested.ReviewReasons, "high_amount")
		assert.Equal(t, 0, env.outboxCount(t, sdomain.TopicPayoutRequested, eventID))

		code, body := env.submitPayoutProof(t, eo, eventID, "The event did happen, here is the crowd", pngBytes)
		require.Equal(t, http.StatusOK, code, "submit proof: %s", body)

		// The admin sides with the buyer: payout rejected, complaint upheld,
		// event cancelled and event.cancelled queued for the refunds.
		code, body = env.adminPayoutAction(t, eventID, "reject",
			map[string]string{"reason": "Event did not take place"})
		require.Equal(t, http.StatusOK, code, "reject: %s", body)

		status, _, _ := env.payoutRow(t, eventID)
		assert.Equal(t, "rejected", status)

		var complaintStatus string
		require.NoError(t, env.pool.QueryRow(t.Context(),
			`SELECT status FROM event_complaints WHERE id = $1`, complaint.ID).Scan(&complaintStatus))
		assert.Equal(t, "upheld", complaintStatus)

		var eventStatus string
		require.NoError(t, env.pool.QueryRow(t.Context(),
			`SELECT status FROM events WHERE id = $1`, eventID).Scan(&eventStatus))
		assert.Equal(t, "cancelled", eventStatus)

		assert.Equal(t, 1, env.outboxCount(t, sdomain.TopicEventCancelled, eventID),
			"rejection publishes event.cancelled so bookers get refunded")

		// A rejected event can never be paid out again.
		resp, body = env.requestPayout(t, eo, eventID)
		assert.Equal(t, http.StatusConflict, resp.StatusCode,
			"a payout after rejection must be refused: %s", body)
	})
}

// TestPayoutReview_ComplaintAndFraudReject covers buyer complaint visibility
// from the organizer's side and what a fraudulent proof costs. The owning EO
// and an admin can read the event's complaints, nobody else can, the endpoint
// stays strictly read-only, and My Events surfaces the complaint counts so the
// organizer sees them before requesting a payout. The open complaint then holds
// the payout, and an admin rejection upholds it and cancels the event.
func TestPayoutReview_ComplaintAndFraudReject(t *testing.T) {
	env := getTestEnv()
	eo := newEO()
	env.setPayoutAccount(t, eo)

	eventID, ttIDs := setupPublishedEventFor(t, env, eo)
	booker := newCustomer()
	env.bookAndConfirm(t, booker, eventID, ttIDs[0], 1)

	// The buyer files a complaint about an event that never happened.
	resp, body := env.fileComplaint(t, booker, eventID, "event_not_held", "The event never happened")
	require.Equal(t, http.StatusCreated, resp.StatusCode, "file complaint: %s", body)
	var complaint payoutComplaintResp
	require.NoError(t, decodeDataPayload(body, &complaint))
	require.Equal(t, "open", complaint.Status)
	require.Equal(t, booker.id, complaint.UserID)

	// The buyer can read back their own complaint and the window.
	resp, body, err := doJSON(http.MethodGet,
		env.apiURL+"/api/events/"+eventID+"/complaints/mine", nil, booker.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "%s", body)
	var mine struct {
		Complaint *payoutComplaintResp `json:"complaint"`
	}
	require.NoError(t, decodeDataPayload(body, &mine))
	require.NotNil(t, mine.Complaint)
	assert.Equal(t, complaint.ID, mine.Complaint.ID)

	// EO complaint visibility is read-only and ownership-scoped: the owning
	// organizer and an admin can list the event's complaints, while a different
	// organizer or a customer is refused.
	complaintsURL := env.apiURL + "/api/events/" + eventID + "/complaints"

	resp, body, err = doJSON(http.MethodGet, complaintsURL, nil, eo.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "owning EO lists complaints: %s", body)
	var listed []payoutComplaintResp
	require.NoError(t, decodeDataPayload(body, &listed))
	require.Len(t, listed, 1, "the event has exactly one complaint: %s", body)
	assert.Equal(t, complaint.ID, listed[0].ID)
	assert.Equal(t, eventID, listed[0].EventID)
	assert.Equal(t, "open", listed[0].Status)
	assert.Equal(t, "event_not_held", listed[0].Reason)
	assert.Equal(t, "The event never happened", listed[0].Description)

	otherEO := newEO()
	resp, body, err = doJSON(http.MethodGet, complaintsURL, nil, otherEO.headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"a non-owning EO must not see another organizer's complaints: %s", body)

	resp, body, err = doJSON(http.MethodGet, complaintsURL, nil, booker.headers)
	require.NoError(t, err)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode,
		"a customer must not list the event's complaints: %s", body)

	resp, body, err = doJSON(http.MethodGet, complaintsURL, nil, adminActor().headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "admin lists complaints: %s", body)
	var adminListed []payoutComplaintResp
	require.NoError(t, decodeDataPayload(body, &adminListed))
	require.Len(t, adminListed, 1, "the admin sees the same complaint: %s", body)
	assert.Equal(t, complaint.ID, adminListed[0].ID)
	assert.Equal(t, "open", adminListed[0].Status)
	assert.Equal(t, "event_not_held", adminListed[0].Reason)

	// The endpoint stays strictly read-only for organizers: no write verb on the
	// collection may succeed, even for the owner.
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete} {
		resp, body, err = doJSON(method, complaintsURL, map[string]string{"status": "dismissed"}, eo.headers)
		require.NoError(t, err)
		assert.False(t, resp.StatusCode >= 200 && resp.StatusCode < 300,
			"%s on the complaints collection must not return 2xx: %s", method, body)
		assert.Contains(t, []int{http.StatusMethodNotAllowed, http.StatusNotFound, http.StatusForbidden},
			resp.StatusCode, "%s must be rejected at the router: %s", method, body)
	}

	// The complaint is still open after the rejected writes.
	var stillOpen string
	require.NoError(t, env.pool.QueryRow(t.Context(),
		`SELECT status FROM event_complaints WHERE id = $1`, complaint.ID).Scan(&stillOpen))
	assert.Equal(t, "open", stillOpen, "no write verb may change complaint state")

	// My Events surfaces the complaint counts so the organizer sees them before
	// requesting a payout.
	before := env.mineEventCounts(t, eo, eventID)
	require.Equal(t, 1, before.ComplaintsCount, "one complaint is visible from My Events")
	require.Equal(t, 1, before.OpenComplaintsCount, "the complaint is still open")

	// The event ends; the open complaint is a risk trigger, so the payout is
	// held for proof.
	env.endEvent(t, eventID)
	resp, body = env.requestPayout(t, eo, eventID)
	require.Equal(t, http.StatusAccepted, resp.StatusCode, "request payout: %s", body)
	var requested payoutRequestResp
	require.NoError(t, decodeDataPayload(body, &requested))
	assert.Equal(t, "needs_proof", requested.Status)
	assert.Contains(t, requested.ReviewReasons, "complaint")
	assert.Equal(t, 0, env.outboxCount(t, sdomain.TopicPayoutRequested, eventID),
		"a held payout must not reach the payment service")

	code, body := env.submitPayoutProof(t, eo, eventID,
		"The event did happen, here is the crowd", pngBytes)
	require.Equal(t, http.StatusOK, code, "submit proof: %s", body)

	// The admin rejects the proof as fraudulent: the complaint is upheld and the
	// event cancelled so its bookers can be refunded.
	code, body = env.adminPayoutAction(t, eventID, "reject",
		map[string]string{"reason": "The proof is fraudulent: stock images, not this venue"})
	require.Equal(t, http.StatusOK, code, "reject: %s", body)

	status, _, _ := env.payoutRow(t, eventID)
	assert.Equal(t, "rejected", status)

	var complaintStatus string
	require.NoError(t, env.pool.QueryRow(t.Context(),
		`SELECT status FROM event_complaints WHERE id = $1`, complaint.ID).Scan(&complaintStatus))
	assert.Equal(t, "upheld", complaintStatus)

	var eventStatus string
	require.NoError(t, env.pool.QueryRow(t.Context(),
		`SELECT status FROM events WHERE id = $1`, eventID).Scan(&eventStatus))
	assert.Equal(t, "cancelled", eventStatus)

	// The upheld complaint is resolved: My Events keeps the total but the open
	// count drops to zero.
	after := env.mineEventCounts(t, eo, eventID)
	assert.Equal(t, 1, after.ComplaintsCount, "the resolved complaint still counts")
	assert.Equal(t, 0, after.OpenComplaintsCount, "an upheld complaint is no longer open")
}

// mineEventCounts reads one event's row from GET /api/events/mine and returns
// its complaint counts.
func (env *TestEnv) mineEventCounts(t *testing.T, eo actor, eventID string) organizerEventRow {
	t.Helper()
	resp, body, err := doJSON(http.MethodGet, env.apiURL+"/api/events/mine", nil, eo.headers)
	require.NoError(t, err)
	require.Equal(t, http.StatusOK, resp.StatusCode, "list mine: %s", body)
	var page struct {
		Events []organizerEventRow `json:"events"`
	}
	require.NoError(t, decodeDataPayload(body, &page))
	for _, e := range page.Events {
		if e.ID == eventID {
			return e
		}
	}
	require.FailNow(t, "event missing from /api/events/mine", "event %s: %s", eventID, body)
	return organizerEventRow{}
}
