-- Blogger pool: the desk accounts (Tonghuashun, East Money, Xueqiu) FinanceSys
-- admits, tries out, keeps or proposes to drop. The desks still own the
-- subscriptions and blacklists; these tables hold FinanceSys's judgement and
-- its audit trail. Timestamps are written by the application in UTC.
-- Apply to expert_trade_test first, then to expert_trade, before starting the release that writes it.

-- One row per desk account FinanceSys has seen (source_type follows
-- external_document_ingestions: 2 Xueqiu, 3 Tonghuashun, 4 East Money).
-- push_eligible_from: NULL keeps the account's recommendations out of the
-- morning digests (candidates, trials, rejected and dropped accounts); the
-- signal replays compare it with each digest's cutoff.
CREATE TABLE blogger_pool_accounts (
  id BIGINT NOT NULL AUTO_INCREMENT,
  source_type SMALLINT UNSIGNED NOT NULL,
  user_id BIGINT NOT NULL,
  screen_name VARCHAR(128) NOT NULL DEFAULT '',
  followers_count BIGINT NULL,
  status VARCHAR(16) NOT NULL,
  status_reason VARCHAR(255) NOT NULL DEFAULT '',
  status_changed_at TIMESTAMP(3) NOT NULL,
  origin VARCHAR(16) NOT NULL,
  discovered_via VARCHAR(255) NOT NULL DEFAULT '',
  desk_subscription_id BIGINT NULL,
  subscribed_at TIMESTAMP(3) NULL,
  candidate_at TIMESTAMP(3) NULL,
  verified_at TIMESTAMP(3) NULL,
  trial_started_at TIMESTAMP(3) NULL,
  trial_ends_at TIMESTAMP(3) NULL,
  promoted_at TIMESTAMP(3) NULL,
  push_eligible_from TIMESTAMP(3) NULL,
  reject_until TIMESTAMP(3) NULL,
  proposal_action VARCHAR(16) NOT NULL DEFAULT '',
  proposal_rule VARCHAR(32) NOT NULL DEFAULT '',
  proposal_reason VARCHAR(255) NOT NULL DEFAULT '',
  proposal_evaluation_id BIGINT NULL,
  proposed_at TIMESTAMP(3) NULL,
  snoozed_until TIMESTAMP(3) NULL,
  note_rule VARCHAR(32) NOT NULL DEFAULT '',
  last_evaluation_id BIGINT NULL,
  created_at TIMESTAMP(3) NOT NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_blogger_pool_accounts_user (source_type, user_id),
  KEY idx_blogger_pool_accounts_status (status, source_type)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- Admission samples: recent original posts analysed without writing plans,
-- recommendation events or any statistic.
CREATE TABLE blogger_pool_samples (
  id BIGINT NOT NULL AUTO_INCREMENT,
  account_id BIGINT NOT NULL,
  desk_article_id BIGINT NOT NULL,
  status_id BIGINT NOT NULL,
  title VARCHAR(255) NOT NULL DEFAULT '',
  url VARCHAR(512) NOT NULL DEFAULT '',
  published_at TIMESTAMP(3) NULL,
  text_chars INT NOT NULL DEFAULT 0,
  outcome VARCHAR(16) NOT NULL,
  intent_count INT NOT NULL DEFAULT 0,
  target_count INT NOT NULL DEFAULT 0,
  targets_json JSON NULL,
  error_message VARCHAR(512) NOT NULL DEFAULT '',
  model VARCHAR(128) NOT NULL DEFAULT '',
  agent_version VARCHAR(128) NOT NULL DEFAULT '',
  config_version BIGINT NOT NULL,
  analyzed_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_blogger_pool_samples_account (account_id, analyzed_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- One evaluation of one account: trial checks (TRIAL) and weekly reviews
-- (REVIEW). win_rate is the shrunk article win rate, its bounds the 95%
-- posterior interval; pool_median is the reference the rules compared with.
CREATE TABLE blogger_pool_evaluations (
  id BIGINT NOT NULL AUTO_INCREMENT,
  account_id BIGINT NOT NULL,
  kind VARCHAR(16) NOT NULL,
  window_from DATE NOT NULL,
  window_to DATE NOT NULL,
  docs INT NOT NULL DEFAULT 0,
  analyzed_docs INT NOT NULL DEFAULT 0,
  recommended_docs INT NOT NULL DEFAULT 0,
  event_count INT NOT NULL DEFAULT 0,
  labelled_events INT NOT NULL DEFAULT 0,
  report_events INT NOT NULL DEFAULT 0,
  evaluated_articles INT NOT NULL DEFAULT 0,
  article_wins INT NOT NULL DEFAULT 0,
  win_rate DOUBLE NULL,
  win_rate_lower DOUBLE NULL,
  win_rate_upper DOUBLE NULL,
  pool_median DOUBLE NULL,
  avg_excess DOUBLE NULL,
  last_article_date DATE NULL,
  outcome VARCHAR(32) NOT NULL,
  rules_json JSON NOT NULL,
  config_version BIGINT NOT NULL,
  created_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_blogger_pool_evaluations_account (account_id, created_at),
  KEY idx_blogger_pool_evaluations_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;

-- Every status change and operator action, with the rule and evidence that
-- led to it; undone_at marks decisions reverted from the pool page.
CREATE TABLE blogger_pool_decisions (
  id BIGINT NOT NULL AUTO_INCREMENT,
  account_id BIGINT NOT NULL,
  action VARCHAR(32) NOT NULL,
  from_status VARCHAR(16) NOT NULL DEFAULT '',
  to_status VARCHAR(16) NOT NULL DEFAULT '',
  rule VARCHAR(32) NOT NULL DEFAULT '',
  reason VARCHAR(255) NOT NULL DEFAULT '',
  evaluation_id BIGINT NULL,
  decided_by VARCHAR(64) NOT NULL,
  desk_error VARCHAR(512) NOT NULL DEFAULT '',
  undone_at TIMESTAMP(3) NULL,
  created_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id),
  KEY idx_blogger_pool_decisions_account (account_id, created_at),
  KEY idx_blogger_pool_decisions_created (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
