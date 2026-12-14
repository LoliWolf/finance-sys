-- Participation type: how the author takes part in each recommended target
-- (BUY, HOLD, RECOMMEND, WATCH, REPORT), labelled by the extraction model.
-- '' is unlabelled: every row analysed before this release keeps ''.
-- Apply to expert_trade_test first, then to expert_trade, before starting the release that writes it.
-- MySQL 8 adds both columns in place (ALGORITHM=INSTANT), without copying the tables.

ALTER TABLE trade_candidate_plans
  ADD COLUMN participation_type VARCHAR(16) NOT NULL DEFAULT '' AFTER confidence,
  ALGORITHM=INSTANT;

ALTER TABLE recommendation_events
  ADD COLUMN participation_type VARCHAR(16) NOT NULL DEFAULT '' AFTER confidence,
  ALGORITHM=INSTANT;
