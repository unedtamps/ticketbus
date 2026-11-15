UPDATE ticket_types tt
SET available_seat = tt.quantity
FROM events e
WHERE tt.event_id = e.id
  AND e.status <> 'published'
  AND tt.available_seat = 0;
