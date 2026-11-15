#!/usr/bin/env bash
# Verification harness for the shared disbursement engine: organizer payouts and
# customer refunds through the disposable e2e stack.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../.." && pwd)
cd "$ROOT"

COMPOSE="docker/docker-compose.e2e.yml"
BASE=${E2E_BASE_URL:-http://localhost:8100}
STATE_DIR=${VERIFY_PAYOUTS_STATE_DIR:-/tmp/opencode/verify-payouts}
STATE_FILE="$STATE_DIR/owned"
mkdir -p "$STATE_DIR"

die() { echo "error: $*" >&2; exit 1; }
need() { command -v "$1" >/dev/null 2>&1 || die "missing command: $1"; }

doctor() {
  need docker; need curl; need jq
  echo "== containers =="
  docker compose -f "$COMPOSE" ps --format '{{.Name}}\t{{.Status}}' || true
  echo "== gateway =="
  curl -fsS "$BASE/api/auth/health" | jq . || die "gateway/auth health failed at $BASE"
  local running
  running=$(docker compose -f "$COMPOSE" ps --status running --format '{{.Name}}' | wc -l | tr -d ' ')
  [ "$running" -ge 10 ] || die "only $running e2e containers running; expected the full stack"
  echo "== ownership =="
  if [ -f "$STATE_FILE" ]; then
    echo "this workspace owns the stack marker at $STATE_FILE"
  else
    echo "no ownership marker; run journeys but do not tear this stack down"
  fi
  echo "doctor: ready"
}

up() {
  need docker; need make
  if docker compose -f "$COMPOSE" ps --status running --format '{{.Name}}' | grep -q .; then
    echo "e2e stack already running; leaving ownership to whoever started it"
    echo "run the journeys, but do not run '$0 down'"
    return 0
  fi
  make e2e-keys
  docker compose -f "$COMPOSE" up -d --wait --no-build
  touch "$STATE_FILE"
  echo "stack started; marker: $STATE_FILE"
}

down() {
  need docker
  [ -f "$STATE_FILE" ] || die "refusing to tear down a stack this workspace did not start (no $STATE_FILE)"
  docker compose -f "$COMPOSE" down -v
  rm -f "$STATE_FILE"
  echo "stack torn down; evidence under docs/verification/payouts/artifacts/ was not touched"
}

latest_out() {
  local latest
  latest=$(ls -dt "$ROOT"/docs/verification/payouts/artifacts/run-* 2>/dev/null | head -1 || true)
  [ -n "$latest" ] || die "no run directory; run a journey first"
  echo "$latest"
}

run_e2e() {
  local test_name=$1
  local run_id=${2:-$(date +%Y%m%d-%H%M%S)}
  local out="$ROOT/docs/verification/payouts/artifacts/run-$run_id"
  mkdir -p "$out"
  echo "running $test_name; artifacts in $out" >&2
  if ! go -C tests/e2e test -tags=e2e -count=1 -v -run "^${test_name}$" ./... \
      > "$out/${test_name}.log" 2>&1; then
    tail -40 "$out/${test_name}.log" >&2
    die "$test_name failed; full log: $out/${test_name}.log"
  fi
  tail -20 "$out/${test_name}.log" >&2
  echo "$out"
}

db() {
  need docker
  local out=${1:-$(latest_out)}
  {
    echo "== payment.payouts =="
    docker exec e2e-postgres-payment psql -U ticketbus -d payment_db -tAc \
      "select event_id, attempt, status, amount_rupiah, coalesce(provider_ref,'') from payouts order by created_at desc limit 10"
    echo "== payment.refund_requests =="
    docker exec e2e-postgres-payment psql -U ticketbus -d payment_db -tAc \
      "select event_id, reason, status, attempt, amount_rupiah, coalesce(provider_ref,'') from refund_requests order by created_at desc limit 10"
    echo "== ticketing.event_payout_attempts =="
    docker exec e2e-postgres-ticketing psql -U ticketbus -d ticketing_db -tAc \
      "select event_id, attempt, status, amount_rupiah, coalesce(provider_ref,'') from event_payout_attempts order by requested_at desc limit 10"
    echo "== payment.transactions (payout/refund mirrors) =="
    docker exec e2e-postgres-payment psql -U ticketbus -d payment_db -tAc \
      "select booking_id, status, payout_status, refund_status from transactions order by created_at desc limit 10"
  } | tee "$out/db.txt"
}

wait_payout_settled() {
  local out=$1
  for _ in $(seq 1 60); do
    local pending
    pending=$(docker exec e2e-postgres-ticketing psql -U ticketbus -d ticketing_db -tAc \
      "select count(*) from event_payout_attempts where event_id=(select event_id from event_payout_attempts order by requested_at desc limit 1) and status='pending'" | tr -d ' ')
    [ "$pending" = "0" ] && return 0
    sleep 1
  done
  die "payout attempts still pending after 60s; see $out"
}

wait_refund_settled() {
  local out=$1
  for _ in $(seq 1 60); do
    local open
    open=$(docker exec e2e-postgres-payment psql -U ticketbus -d payment_db -tAc \
      "select count(*) from refund_requests where event_id=(select event_id from refund_requests order by created_at desc limit 1) and status in ('pending','processing')" | tr -d ' ')
    [ "$open" = "0" ] && return 0
    sleep 1
  done
  die "refunds still open after 60s; see $out"
}

payout() {
  local run_id=${1:-$(date +%Y%m%d-%H%M%S)}
  local out
  out=$(run_e2e TestE2E_Payout_FullFlow "$run_id")
  wait_payout_settled "$out"
  db "$out"
}

payout_failure() {
  local run_id=${1:-$(date +%Y%m%d-%H%M%S)}
  local out
  out=$(run_e2e TestE2E_Payout_WebhookFailed "$run_id")
  wait_payout_settled "$out"
  db "$out"
}

refund() {
  local run_id=${1:-$(date +%Y%m%d-%H%M%S)}
  local out
  out=$(run_e2e TestE2E_EventCancelCascade "$run_id")
  wait_refund_settled "$out"
  db "$out"
}

refund_idempotent() {
  local run_id=${1:-$(date +%Y%m%d-%H%M%S)}
  local out
  out=$(run_e2e TestE2E_EventCancel_Idempotent "$run_id")
  wait_refund_settled "$out"
  db "$out"
}

case "${1:-}" in
  doctor) doctor ;;
  up) up ;;
  down) down ;;
  payout) shift; payout "$@" ;;
  payout-failure) shift; payout_failure "$@" ;;
  refund) shift; refund "$@" ;;
  refund-idempotent) shift; refund_idempotent "$@" ;;
  db) shift; db "$@" ;;
  *)
    cat <<USAGE
usage: $0 <command> [run-id]

  doctor                 check the e2e stack, gateway, and ownership
  up                     start the e2e stack if it is not running (claims ownership)
  payout [run-id]        run the organizer payout full-flow e2e test and dump ledgers
  payout-failure [id]    run the organizer payout failed-confirmation e2e test
  refund [run-id]        run the event-cancellation refund cascade e2e test
  refund-idempotent [id] run the duplicate cancellation/refund e2e test
  db [dir]               dump payout, refund, attempt, and transaction state
  down                   tear down only a stack this workspace started
USAGE
    exit 1
    ;;
esac
