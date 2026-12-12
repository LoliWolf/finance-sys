-- FinanceSys operation alerts published to their own ntfy topic.
-- Apply to expert_trade_test first, then to expert_trade, before starting the release that writes it.
-- dedupe_key sends every alert at most once; FAILED deliveries are retried a few times.
-- detected_at is written by the application; created_at only records the insert.

CREATE TABLE operation_alerts (
  id BIGINT NOT NULL AUTO_INCREMENT,
  rule VARCHAR(32) NOT NULL,
  dedupe_key VARCHAR(160) NOT NULL,
  title VARCHAR(255) NOT NULL,
  body TEXT NOT NULL,
  status VARCHAR(16) NOT NULL DEFAULT 'PENDING',
  attempt_count INT NOT NULL DEFAULT 0,
  message_id VARCHAR(64) NOT NULL DEFAULT '',
  error_message VARCHAR(512) NOT NULL DEFAULT '',
  detected_at TIMESTAMP(3) NOT NULL,
  sent_at TIMESTAMP(3) NULL DEFAULT NULL,
  created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  updated_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3) ON UPDATE CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  UNIQUE KEY uk_operation_alerts_dedupe (dedupe_key),
  KEY idx_operation_alerts_detected (detected_at),
  KEY idx_operation_alerts_retry (status, attempt_count)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
