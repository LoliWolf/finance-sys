-- FinanceSys ex-rights adjusted evaluation, benchmark excess return and the ntfy delivery ledger.
-- Apply to expert_trade_test first, validate, then apply to expert_trade, before starting the
-- release that writes these columns. Existing metrics keep NULL until the next evaluation run.

ALTER TABLE recommendation_event_window_metrics
  ADD COLUMN adjustment_factor DECIMAL(20,10) NULL DEFAULT NULL AFTER exit_close_price,
  ADD COLUMN benchmark_ts_code VARCHAR(16) NOT NULL DEFAULT '' AFTER worst_trade_date,
  ADD COLUMN benchmark_return_ratio DECIMAL(18,8) NULL DEFAULT NULL AFTER benchmark_ts_code,
  ADD COLUMN excess_return_ratio DECIMAL(18,8) NULL DEFAULT NULL AFTER benchmark_return_ratio;

-- One row per pushed item. CONSENSUS rows are keyed by symbol and re-push after the cooldown;
-- TOP_BLOGGER rows are keyed by the recommendation dedupe key and never re-push.
CREATE TABLE notification_deliveries (
  id BIGINT NOT NULL AUTO_INCREMENT,
  scheduled_task_run_id BIGINT NOT NULL DEFAULT 0,
  channel VARCHAR(16) NOT NULL,
  kind VARCHAR(32) NOT NULL,
  item_key VARCHAR(128) NOT NULL,
  symbol VARCHAR(32) NOT NULL DEFAULT '',
  blogger_id BIGINT NOT NULL DEFAULT 0,
  recommendation_event_id BIGINT NOT NULL DEFAULT 0,
  blogger_count INT NOT NULL DEFAULT 0,
  message_id VARCHAR(64) NOT NULL DEFAULT '',
  created_at TIMESTAMP(3) NOT NULL DEFAULT CURRENT_TIMESTAMP(3),
  PRIMARY KEY (id),
  KEY idx_notification_delivery_item (kind, item_key, created_at),
  KEY idx_notification_delivery_run (scheduled_task_run_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
