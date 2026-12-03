CREATE UNIQUE INDEX notification_service_retry_key
ON notification_service_logs (complaint_id, channel, provider_message_id);
