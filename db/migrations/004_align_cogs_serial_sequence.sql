-- Existing seeds assigned serials directly, without advancing the sequence.
BEGIN;
LOCK TABLE cogs_requests IN SHARE MODE;
WITH issued AS (
    SELECT MAX(RIGHT(certificate_serial, 5)::int) AS last_serial
    FROM cogs_requests
    WHERE certificate_serial LIKE 'COGS-' || EXTRACT(YEAR FROM NOW())::text || '-%'
)
SELECT setval('cogs_certificate_serial_seq', issued.last_serial)
FROM issued, cogs_certificate_serial_seq
WHERE issued.last_serial >= last_value;
COMMIT;
