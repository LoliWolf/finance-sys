-- One row per account and request from the blogger report's batch blacklist.
-- Apply to expert_trade_test first, then to expert_trade, before starting the release that writes it.
-- The desks keep the blacklist itself; this table records who asked FinanceSys
-- to list whom, why, and what each desk answered (batch_id groups one click).
-- created_at is written by the application in UTC.

CREATE TABLE blogger_blacklist_operations (
  id BIGINT NOT NULL AUTO_INCREMENT,
  batch_id CHAR(32) NOT NULL,
  source VARCHAR(16) NOT NULL,
  user_id VARCHAR(32) NOT NULL,
  screen_name VARCHAR(128) NOT NULL DEFAULT '',
  reason VARCHAR(255) NOT NULL,
  status VARCHAR(16) NOT NULL,
  error_message VARCHAR(512) NOT NULL DEFAULT '',
  created_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_blogger_blacklist_operations_user (source, user_id),
  KEY idx_blogger_blacklist_operations_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
