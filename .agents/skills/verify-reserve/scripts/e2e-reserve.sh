#!/usr/bin/env bash
# Verification helper for the reserve flow against the disposable e2e stack.
#
# Run from anywhere; the script locates the repo root from its own path.
# Requires: docker, curl, jq, make, openssl.
set -euo pipefail

ROOT=$(cd "$(dirname "${BASH_SOURCE[0]}")/../../../.." && pwd)
cd "$ROOT"

COMPOSE="docker/docker-compose.e2e.yml"
BASE=${E2E_BASE_URL:-http://localhost:8100}
FAKE_XENDIT=${E2E_FAKE_XENDIT_URL:-http://localhost:18090}
STATE_DIR=${VERIFY_RESERVE_STATE_DIR:-/tmp/opencode/verify-reserve}
STATE_FILE="$STATE_DIR/owned"
mkdir -p "$STATE_DIR"

die() { echo "error: $*" >&2; exit 1; }

need() {
  command -v "$1" >/dev/null 2>&1 || die "missing command: $1"
}

doctor() {
  need docker; need curl; need jq
  echo "== containers =="
  docker compose -f "$COMPOSE" ps --format '{{.Name}}\t{{.Status}}' || true
  echo "== gateway =="
  local health
  health=$(curl -fsS "$BASE/api/auth/health") || die "gateway/auth health failed at $BASE"
  echo "$health" | jq .
  local fake_health
  fake_health=$(curl -fsS "$FAKE_XENDIT/health") || die "fake-xendit health failed at $FAKE_XENDIT"
  echo "$fake_health" | jq .
  local running
  running=$(docker compose -f "$COMPOSE" ps --status running --format '{{.Name}}' | wc -l | tr -d ' ')
  [ "$running" -ge 10 ] || die "only $running e2e containers running; expected the full stack"
  echo "== ownership =="
  if [ -f "$STATE_FILE" ]; then
    echo "this verification workspace owns the stack marker at $STATE_FILE"
  else
    echo "no ownership marker; do not tear this stack down from this run"
  fi
  echo "doctor: ready"
}

up() {
  need docker; need make
  if docker compose -f "$COMPOSE" ps --status running --format '{{.Name}}' | grep -q .; then
    echo "e2e stack already running; leaving ownership to whoever started it"
    echo "run the journeys against it, but do not run '$0 down'"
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
  echo "stack torn down; evidence under docs/verification/reserve/artifacts/ was not touched"
}

fixture() {
  need curl; need jq
  local run_id out stamp cust_email eo_email password start end admin eo cust event avail tt price
  run_id=${RUN_ID:-$(date +%Y%m%d-%H%M%S)}
  out="$ROOT/docs/verification/reserve/artifacts/run-$run_id"
  mkdir -p "$out"
  stamp=$(date +%s)
  cust_email="verify-cust-$stamp@test.com"
  eo_email="verify-eo-$stamp@test.com"
  password='Test123!'

  curl -fsS "$BASE/api/auth/health" -o "$out/health.json"

  curl -fsS -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
    -d '{"email":"admin@test.com","password":"Admin123!"}' -o "$out/admin-login.json"
  admin=$(jq -r '.data.access_token' "$out/admin-login.json")
  [ "$admin" != "null" ] || die "admin login failed"

  curl -fsS -X POST "$BASE/api/auth/register/organizer" -H 'Content-Type: application/json' \
    -d "{\"email\":\"$eo_email\",\"password\":\"$password\",\"name\":\"Verify EO\",\"organizer_name\":\"Verify Org\",\"description\":\"reserve verification\",\"profile_link\":\"https://org.test\",\"contact_email\":\"$eo_email\"}" \
    -o "$out/eo-register.json"
  curl -fsS -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
    -d "{\"email\":\"$eo_email\",\"password\":\"$password\"}" -o "$out/eo-login.json"
  eo=$(jq -r '.data.access_token' "$out/eo-login.json")
  [ "$eo" != "null" ] || die "organizer login failed"

  curl -fsS -X POST "$BASE/api/auth/register" -H 'Content-Type: application/json' \
    -d "{\"email\":\"$cust_email\",\"password\":\"$password\",\"name\":\"Verify Customer\",\"role\":\"customer\"}" \
    -o "$out/customer-register.json"
  curl -fsS -X POST "$BASE/api/auth/login" -H 'Content-Type: application/json' \
    -d "{\"email\":\"$cust_email\",\"password\":\"$password\"}" -o "$out/customer-login.json"
  cust=$(jq -r '.data.access_token' "$out/customer-login.json")
  [ "$cust" != "null" ] || die "customer login failed"

  start=$(date -u -d '-1 hour' +%Y-%m-%dT%H:%M:%SZ)
  end=$(date -u -d '+30 days' +%Y-%m-%dT%H:%M:%SZ)
  curl -fsS -X POST "$BASE/api/events" -H "Authorization: Bearer $eo" -H 'Content-Type: application/json' \
    -d "{\"title\":\"Verify Reserve Event\",\"description\":\"reserve verification\",\"venue_name\":\"Verify Hall\",\"venue_address\":\"1 Verify St\",\"venue_capacity\":100,\"start_at\":\"$start\",\"end_at\":\"$end\",\"ticket_types\":[{\"name\":\"VIP\",\"price_rupiah\":10000,\"quantity\":20,\"max_per_order\":5},{\"name\":\"GA\",\"price_rupiah\":5000,\"quantity\":80,\"max_per_order\":10}]}" \
    -o "$out/event-create.json"
  event=$(jq -r '.data.id' "$out/event-create.json")
  [ "$event" != "null" ] || die "event create failed"

  curl -fsS -X POST "$BASE/api/events/$event/approve" -H "Authorization: Bearer $admin" \
    -o "$out/event-approve.json"

  avail=0
  for _ in $(seq 1 30); do
    curl -fsS "$BASE/api/events/$event" -o "$out/event-before.json"
    avail=$(jq -r '.data.ticket_types[] | select(.name=="VIP") | .available' "$out/event-before.json")
    [ "${avail:-0}" -gt 0 ] && break
    sleep 1
  done
  [ "${avail:-0}" -gt 0 ] || die "VIP seats did not initialise"

  # Ticket-type order is not stable. Always select by name and carry the ID.
  tt=$(jq -r '.data.ticket_types[] | select(.name=="VIP") | .id' "$out/event-before.json")
  price=$(jq -r '.data.ticket_types[] | select(.name=="VIP") | .price_rupiah' "$out/event-before.json")

  cat > "$out/env.sh" <<EOF
export RUN_ID='$run_id'
export OUT='$out'
export BASE='$BASE'
export FAKE_XENDIT='$FAKE_XENDIT'
export EVENT_ID='$event'
export VIP_ID='$tt'
export VIP_PRICE='$price'
export VIP_AVAILABLE_BEFORE='$avail'
export CUSTOMER_TOKEN='$cust'
export ADMIN_TOKEN='$admin'
export EO_TOKEN='$eo'
EOF

  {
    echo "run_id=$run_id"
    echo "artifact_dir=$out"
    echo "event_id=$event"
    echo "vip_ticket_type_id=$tt"
    echo "vip_price=$price"
    echo "vip_available_before=$avail"
    echo "customer=$cust_email"
    echo "organizer=$eo_email"
  } | tee "$out/fixture.txt"
}

load_env() {
  local out=$1
  [ -f "$out/env.sh" ] || die "missing $out/env.sh; run '$0 fixture' first or pass an artifact dir"
  # shellcheck disable=SC1090
  source "$out/env.sh"
}

latest_out() {
  local latest
  latest=$(ls -dt "$ROOT"/docs/verification/reserve/artifacts/run-* 2>/dev/null | head -1 || true)
  [ -n "$latest" ] || die "no run directory; run '$0 fixture' first"
  echo "$latest"
}

reserve() {
  local qty=${1:-2}
  local out=${2:-$(latest_out)}
  local code booking
  load_env "$out"
  code=$(curl -sS -o "$out/reserve.json" -w '%{http_code}' -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" -H 'Content-Type: application/json' \
    -H "Idempotency-Key: verify-reserve-$(date +%s%N)" \
    -d "{\"event_id\":\"$EVENT_ID\",\"items\":[{\"ticket_type_id\":\"$VIP_ID\",\"quantity\":$qty,\"unit_price_rupiah\":$VIP_PRICE}]}")
  [ "$code" = "201" ] || die "reserve returned $code: $(cat "$out/reserve.json")"
  booking=$(jq -r '.data.booking_id' "$out/reserve.json")
  echo "reserved $qty VIP; booking_id=$booking" >&2
  echo "$booking"
}

retry() {
  local qty=${1:-2}
  local out=${2:-$(latest_out)}
  local code
  load_env "$out"
  code=$(curl -sS -o "$out/retry-without-key.json" -w '%{http_code}' -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" -H 'Content-Type: application/json' \
    -d "{\"event_id\":\"$EVENT_ID\",\"items\":[{\"ticket_type_id\":\"$VIP_ID\",\"quantity\":$qty,\"unit_price_rupiah\":$VIP_PRICE}]}")
  [ "$code" = "400" ] || die "retry without Idempotency-Key returned $code, want 400"
  echo "retry without Idempotency-Key rejected with 400" >&2
}

idempotent() {
  local qty=${1:-2}
  local out=${2:-$(latest_out)}
  local key code1 code2 first second before after
  load_env "$out"
  key="verify-$(date +%s%N)"
  before=$(curl -fsS "$BASE/api/events/$EVENT_ID" | jq -r --arg id "$VIP_ID" '.data.ticket_types[] | select(.id==$id) | .available')

  code1=$(curl -sS -D "$out/idempotent-first.headers" -o "$out/idempotent-first.json" -w '%{http_code}' \
    -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" \
    -H 'Content-Type: application/json' \
    -H "Idempotency-Key: $key" \
    -d "{\"event_id\":\"$EVENT_ID\",\"items\":[{\"ticket_type_id\":\"$VIP_ID\",\"quantity\":$qty,\"unit_price_rupiah\":$VIP_PRICE}]}")
  [ "$code1" = "201" ] || die "first idempotent reserve returned $code1: $(cat "$out/idempotent-first.json")"
  first=$(jq -r '.data.booking_id' "$out/idempotent-first.json")

  code2=$(curl -sS -D "$out/idempotent-replay.headers" -o "$out/idempotent-replay.json" -w '%{http_code}' \
    -X POST "$BASE/api/bookings/reserve" \
    -H "Authorization: Bearer $CUSTOMER_TOKEN" \
    -H 'Content-Type: application/json' \
    -H "Idempotency-Key: $key" \
    -d "{\"event_id\":\"$EVENT_ID\",\"items\":[{\"ticket_type_id\":\"$VIP_ID\",\"quantity\":$qty,\"unit_price_rupiah\":$VIP_PRICE}]}")
  [ "$code2" = "200" ] || die "idempotent replay returned $code2: $(cat "$out/idempotent-replay.json")"
  second=$(jq -r '.data.booking_id' "$out/idempotent-replay.json")

  after=$(curl -fsS "$BASE/api/events/$EVENT_ID" | jq -r --arg id "$VIP_ID" '.data.ticket_types[] | select(.id==$id) | .available')
  [ "$first" = "$second" ] || die "replay returned $second, want $first"
  [ "$after" = "$((before - qty))" ] || die "replay changed availability: $before -> $after"
  grep -qi '^idempotency-replayed: true' "$out/idempotent-replay.headers" || die "missing Idempotency-Replayed header"

  echo "idempotent replay: booking_id=$first, available $before -> $after" >&2
  echo "$first"
}

status() {
  local out=${1:-$(latest_out)}
  load_env "$out"
  curl -fsS "$BASE/api/bookings" -H "Authorization: Bearer $CUSTOMER_TOKEN" -o "$out/bookings-list.json"
  curl -fsS "$BASE/api/events/$EVENT_ID" -o "$out/event-after.json"
  jq -r '.data[] | [.id,.status,.total_rupiah,.expires_at] | @tsv' "$out/bookings-list.json"
  jq -r --arg id "$VIP_ID" '.data.ticket_types[] | select(.id==$id) | [.name,.available,.quantity] | @tsv' "$out/event-after.json"
}

settle() {
  local booking=${1:?usage: settle <booking_id> [artifact_dir]}
  local out=${2:-$(latest_out)}
  local code st
  load_env "$out"
  for _ in $(seq 1 30); do
    code=$(curl -sS -o "$out/pay-start.json" -w '%{http_code}' -X POST "$BASE/api/payments/booking/$booking" \
      -H "Authorization: Bearer $CUSTOMER_TOKEN")
    [ "$code" = "200" ] && break
    [ "$code" = "404" ] || die "payment start returned $code: $(cat "$out/pay-start.json")"
    sleep 1
  done
  [ "$code" = "200" ] || die "payment start never became ready"
  curl -fsS -X POST "$FAKE_XENDIT/__test/sessions/$booking/complete" -o "$out/session-complete.json"
  for _ in $(seq 1 60); do
    curl -fsS "$BASE/api/bookings/$booking" -H "Authorization: Bearer $CUSTOMER_TOKEN" -o "$out/booking-settled.json"
    st=$(jq -r '.data.status' "$out/booking-settled.json")
    [ "$st" = "confirmed" ] && break
    sleep 1
  done
  [ "$st" = "confirmed" ] || die "booking $booking did not confirm; last status $st"
  curl -fsS "$BASE/api/payments/booking/$booking" -H "Authorization: Bearer $CUSTOMER_TOKEN" -o "$out/payment-status.json"
  echo "booking $booking confirmed; payment=$(jq -r '.data.status' "$out/payment-status.json")"
}

expire() {
  local booking=${1:?usage: expire <booking_id> [artifact_dir]}
  local out=${2:-$(latest_out)}
  local code st
  load_env "$out"
  for _ in $(seq 1 30); do
    code=$(curl -sS -o "$out/pay-start.json" -w '%{http_code}' -X POST "$BASE/api/payments/booking/$booking" \
      -H "Authorization: Bearer $CUSTOMER_TOKEN")
    [ "$code" = "200" ] && break
    [ "$code" = "404" ] || die "payment start returned $code: $(cat "$out/pay-start.json")"
    sleep 1
  done
  [ "$code" = "200" ] || die "payment start never became ready"
  curl -fsS -X POST "$FAKE_XENDIT/__test/sessions/$booking/expire" -o "$out/session-expired.json"
  for _ in $(seq 1 60); do
    curl -fsS "$BASE/api/bookings/$booking" -H "Authorization: Bearer $CUSTOMER_TOKEN" -o "$out/booking-expired.json"
    st=$(jq -r '.data.status' "$out/booking-expired.json")
    [ "$st" = "expired" ] && break
    sleep 1
  done
  [ "$st" = "expired" ] || die "booking $booking did not expire; last status $st"
  echo "booking $booking expired; seats should be back"
}

case "${1:-}" in
  doctor) doctor ;;
  up) up ;;
  down) down ;;
  fixture) shift; fixture "$@" ;;
  reserve) shift; reserve "$@" ;;
  retry) shift; retry "$@" ;;
  idempotent) shift; idempotent "$@" ;;
  status) shift; status "$@" ;;
  settle) shift; settle "$@" ;;
  expire) shift; expire "$@" ;;
  *)
    cat <<USAGE
usage: $0 <command> [args]

  doctor                 check the e2e stack and gateway
  up                     start the e2e stack if it is not running (claims ownership)
  fixture [run-id]       create admin/EO/customer, an approved event, and an env file
  reserve [qty] [dir]    reserve seats and print the booking id
  retry [qty] [dir]      repeat without a key (now rejected with 400)
  idempotent [qty] [dir] repeat with the same Idempotency-Key and replay the hold
  status [dir]           list this customer's bookings and VIP availability
  settle <booking> [dir] start the payment and complete the session in fake-xendit
  expire <booking> [dir] start the payment, expire the session, and wait for seat release
  down                   tear down only a stack this workspace started
USAGE
    exit 1
    ;;
esac
