-- Target governance: what the operator decided for one untrackable target name.
-- Apply to expert_trade_test first, then to expert_trade, before starting the release that writes it.
-- ALIAS maps the name to a security through a GOVERNANCE alias in security_aliases;
-- NON_TARGET hides a word that names no tradable security. One row per name.
-- Times are written by the application in UTC.

CREATE TABLE target_governance_decisions (
  id BIGINT NOT NULL AUTO_INCREMENT,
  normalized_target VARCHAR(255) NOT NULL,
  raw_target VARCHAR(255) NOT NULL,
  decision VARCHAR(16) NOT NULL,
  security_master_id BIGINT NULL DEFAULT NULL,
  ts_code VARCHAR(32) NOT NULL DEFAULT '',
  security_name VARCHAR(128) NOT NULL DEFAULT '',
  supplement_task_run_id BIGINT NULL DEFAULT NULL,
  created_at TIMESTAMP(3) NOT NULL,
  updated_at TIMESTAMP(3) NOT NULL,
  PRIMARY KEY (id),
  UNIQUE KEY uk_target_governance_decisions_target (normalized_target)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4 COLLATE=utf8mb4_general_ci;
