CREATE TABLE IF NOT EXISTS plans (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL,
  evidence TEXT NOT NULL,
  state TEXT NOT NULL CHECK(state IN ('proposed','accepted','approved','completed')),
  revision TEXT
);
CREATE TABLE IF NOT EXISTS steps (
  plan INTEGER NOT NULL REFERENCES plans(id),
  key TEXT NOT NULL,
  repo TEXT NOT NULL,
  brief TEXT NOT NULL,
  done TEXT NOT NULL,
  deps TEXT NOT NULL,
  kind TEXT NOT NULL CHECK(kind IN ('code','manual')),
  state TEXT NOT NULL CHECK(state IN ('queued','coding','review','reviewed','ci','ready-for-human','done')),
  coder TEXT, provider TEXT, sha TEXT, pr TEXT,
  integration TEXT,
  PRIMARY KEY(plan,key)
);
CREATE TABLE IF NOT EXISTS limits (
  id INTEGER PRIMARY KEY CHECK(id=1),
  active INTEGER NOT NULL CHECK(active>0),
  branches INTEGER NOT NULL CHECK(branches>0),
  human INTEGER NOT NULL CHECK(human>0)
);
INSERT INTO limits VALUES(1,3,1,3) ON CONFLICT(id) DO NOTHING;
CREATE TABLE IF NOT EXISTS events (
  id INTEGER PRIMARY KEY,
  stamp TEXT NOT NULL,
  plan INTEGER NOT NULL REFERENCES plans(id),
  step TEXT,
  action TEXT NOT NULL,
  actor TEXT NOT NULL,
  evidence TEXT NOT NULL,
  FOREIGN KEY(plan,step) REFERENCES steps(plan,key)
);
CREATE INDEX IF NOT EXISTS events_by_plan ON events(plan,id);
CREATE INDEX IF NOT EXISTS events_by_step ON events(plan,step,id);

-- A blocked review is evidence, not a new steps.state. A legacy reviewer
-- writes the verdict state first and cannot distinguish two attempts on the
-- same SHA. Only an attempt-aware writer can record the verdict first, in
-- the same transaction. A changed head is still a normal submission.
CREATE TRIGGER IF NOT EXISTS review_block_step BEFORE UPDATE OF state ON steps
WHEN OLD.state='review' AND NEW.state!='review'
 AND EXISTS (SELECT 1 FROM events WHERE plan=OLD.plan AND step=OLD.key
             AND action='review-blocked' AND json_extract(evidence,'$.sha')=OLD.sha)
 AND (SELECT action FROM events WHERE plan=OLD.plan AND step=OLD.key ORDER BY id DESC LIMIT 1) IS NOT NEW.state
BEGIN SELECT RAISE(ABORT,'attempt-aware review required for blocked head'); END;
CREATE TRIGGER IF NOT EXISTS review_block_event BEFORE INSERT ON events
WHEN NEW.action IN ('reviewed','coding','review-blocked')
 AND (SELECT action FROM events WHERE plan=NEW.plan AND step=NEW.step ORDER BY id DESC LIMIT 1)='review-blocked'
BEGIN SELECT RAISE(ABORT,'review attempt already blocked'); END;

-- Selection is separate from steps.coder/provider, which bind only at claim.
CREATE TABLE IF NOT EXISTS assignments (
  plan INTEGER NOT NULL,
  key TEXT NOT NULL,
  selection TEXT NOT NULL,
  PRIMARY KEY(plan,key),
  FOREIGN KEY(plan,key) REFERENCES steps(plan,key)
);
CREATE TABLE IF NOT EXISTS assignment_policy (
  id INTEGER PRIMARY KEY CHECK(id=1),
  required INTEGER NOT NULL CHECK(required IN (0,1))
);
INSERT INTO assignment_policy VALUES(1,0) ON CONFLICT(id) DO NOTHING;

-- Parked is a projection over queued, not a new steps.state. Keep the latest
-- operator decision (including the cumulative retired list) after a new claim.
CREATE TABLE IF NOT EXISTS recoveries (
  plan INTEGER NOT NULL,
  key TEXT NOT NULL,
  recovery TEXT NOT NULL CHECK(json_valid(recovery)),
  PRIMARY KEY(plan,key),
  FOREIGN KEY(plan,key) REFERENCES steps(plan,key)
);

-- Older brokers may keep writing during an upgrade. They see a queued row,
-- but only a fresh selection consistent with the operator decision can bind.
CREATE VIEW IF NOT EXISTS recovery_bindings AS
SELECT plan,key,json_extract(selection,'$.actor') AS actor,
       json_extract(selection,'$.provider') AS provider
FROM recoveries JOIN assignments USING(plan,key)
WHERE (json_extract(recovery,'$.action')='release' OR
      (json_extract(recovery,'$.action')='reassign' AND
       json_extract(recovery,'$.preferred')=json_extract(selection,'$.actor')))
  AND json_extract(selection,'$.actor') IS NOT NULL
  AND NOT EXISTS (SELECT 1 FROM json_each(recovery,'$.retired')
                  WHERE value=json_extract(selection,'$.actor') COLLATE NOCASE);

CREATE TRIGGER IF NOT EXISTS recovery_assign AFTER INSERT ON assignments
WHEN EXISTS (SELECT 1 FROM recoveries WHERE plan=NEW.plan AND key=NEW.key)
 AND NOT EXISTS (SELECT 1 FROM recovery_bindings WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'assignment blocked by operator recovery'); END;

CREATE TRIGGER IF NOT EXISTS recovery_replace AFTER UPDATE ON assignments
WHEN EXISTS (SELECT 1 FROM recoveries WHERE plan=NEW.plan AND key=NEW.key)
 AND NOT EXISTS (SELECT 1 FROM recovery_bindings WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'replacement blocked by operator recovery'); END;

-- A reset clears every binding. No direct queued -> review (stale submit),
-- unselected claim, or write under a retired or held binding can proceed.
CREATE TRIGGER IF NOT EXISTS recovery_step BEFORE UPDATE ON steps
WHEN EXISTS (SELECT 1 FROM recoveries WHERE plan=OLD.plan AND key=OLD.key)
 AND (NEW.state!='queued' OR NEW.coder IS NOT NULL OR NEW.provider IS NOT NULL
      OR NEW.sha IS NOT NULL OR NEW.pr IS NOT NULL)
 AND ((OLD.state='queued' AND (NEW.state!='coding' OR NEW.sha IS NOT NULL OR NEW.pr IS NOT NULL))
      OR NOT EXISTS (SELECT 1 FROM recovery_bindings WHERE plan=OLD.plan AND key=OLD.key
                     AND actor=NEW.coder AND provider=NEW.provider))
BEGIN SELECT RAISE(ABORT,'step write blocked by operator recovery'); END;

-- The submit UPDATE does not carry the caller's identity. Validate the event
-- in the same transaction too, including after a replacement coder claims.
CREATE TRIGGER IF NOT EXISTS recovery_actor BEFORE INSERT ON events
WHEN NEW.action IN ('claimed','submitted')
 AND EXISTS (SELECT 1 FROM recoveries WHERE plan=NEW.plan AND key=NEW.step)
 AND NOT EXISTS (SELECT 1 FROM recovery_bindings JOIN steps USING(plan,key)
                 WHERE plan=NEW.plan AND key=NEW.step AND actor=NEW.actor
                   AND coder=NEW.actor AND steps.provider=recovery_bindings.provider)
BEGIN SELECT RAISE(ABORT,'actor blocked by operator recovery'); END;

-- A queue wait never rewrites the underlying queued/ci step or its selection.
-- Old writers do not know about the projection. Fence even ci-rework: only
-- the new submit path removes its fence inside the same write transaction.
CREATE TABLE IF NOT EXISTS queue_waits (
  plan INTEGER NOT NULL,
  key TEXT NOT NULL,
  phase TEXT NOT NULL CHECK(phase IN ('assignment-held','ci-held','ci-rework')),
  details TEXT NOT NULL CHECK(json_valid(details)),
  PRIMARY KEY(plan,key),
  FOREIGN KEY(plan,key) REFERENCES steps(plan,key)
);
CREATE TRIGGER IF NOT EXISTS wait_step BEFORE UPDATE ON steps
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'step blocked by operator wait'); END;
CREATE TRIGGER IF NOT EXISTS wait_step_insert BEFORE INSERT ON steps
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'step replacement blocked by operator wait'); END;
CREATE TRIGGER IF NOT EXISTS wait_step_delete BEFORE DELETE ON steps
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'step deletion blocked by operator wait'); END;
CREATE TRIGGER IF NOT EXISTS wait_assign BEFORE INSERT ON assignments
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'assignment blocked by operator wait'); END;
CREATE TRIGGER IF NOT EXISTS wait_replace BEFORE UPDATE ON assignments
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'replacement blocked by operator wait'); END;
CREATE TRIGGER IF NOT EXISTS wait_unassign BEFORE DELETE ON assignments
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'unassignment blocked by operator wait'); END;
-- Pause overlays (rather than replaces) the original binding, including
-- any CI rework receipt. Never reset a step or retire an actor to pause it.
CREATE TABLE IF NOT EXISTS pauses (
  plan INTEGER NOT NULL,
  key TEXT NOT NULL,
  snapshot TEXT NOT NULL CHECK(json_valid(snapshot)),
  PRIMARY KEY(plan,key),
  FOREIGN KEY(plan,key) REFERENCES steps(plan,key)
);
CREATE TRIGGER IF NOT EXISTS wait_event BEFORE INSERT ON events
WHEN EXISTS (SELECT 1 FROM queue_waits WHERE plan=NEW.plan AND key=NEW.step)
 AND NOT (NEW.actor='operator' AND (NEW.action IN ('hold-assignment','hold-ci','resume-held') OR
          (NEW.action IN ('paused','unpaused') AND EXISTS (
             SELECT 1 FROM queue_waits WHERE plan=NEW.plan AND key=NEW.step AND phase='ci-rework'))))
BEGIN SELECT RAISE(ABORT,'event blocked by operator wait'); END;
-- An older broker sees ci, not a busy coder, when claiming another step.
CREATE TRIGGER IF NOT EXISTS wait_busy BEFORE UPDATE ON steps
WHEN OLD.state='queued' AND NEW.state='coding' AND EXISTS (
  SELECT 1 FROM queue_waits JOIN steps USING(plan,key) LEFT JOIN pauses USING(plan,key)
  WHERE phase='ci-rework' AND snapshot IS NULL AND coder=NEW.coder)
BEGIN SELECT RAISE(ABORT,'coder busy with CI rework'); END;

-- Fence old writers as well as the current API. The pause event is recorded
-- just before installing the fence, unpause just after lifting it, under the
-- same immediate transaction. A stale rework submit must not erase its wait.
CREATE TRIGGER IF NOT EXISTS pause_step BEFORE UPDATE ON steps
WHEN EXISTS (SELECT 1 FROM pauses WHERE (plan,key) IN ((OLD.plan,OLD.key),(NEW.plan,NEW.key)))
BEGIN SELECT RAISE(ABORT,'step blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_step_insert BEFORE INSERT ON steps
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'step replacement blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_step_delete BEFORE DELETE ON steps
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'step deletion blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_assign BEFORE INSERT ON assignments
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'assignment blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_replace BEFORE UPDATE ON assignments
WHEN EXISTS (SELECT 1 FROM pauses WHERE (plan,key) IN ((OLD.plan,OLD.key),(NEW.plan,NEW.key)))
BEGIN SELECT RAISE(ABORT,'replacement blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_unassign BEFORE DELETE ON assignments
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'unassignment blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_wait_insert BEFORE INSERT ON queue_waits
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'wait blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_wait_update BEFORE UPDATE ON queue_waits
WHEN EXISTS (SELECT 1 FROM pauses WHERE (plan,key) IN ((OLD.plan,OLD.key),(NEW.plan,NEW.key)))
BEGIN SELECT RAISE(ABORT,'wait update blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_wait_delete BEFORE DELETE ON queue_waits
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'wait deletion blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_recovery_insert BEFORE INSERT ON recoveries
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=NEW.plan AND key=NEW.key)
BEGIN SELECT RAISE(ABORT,'recovery blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_recovery_update BEFORE UPDATE ON recoveries
WHEN EXISTS (SELECT 1 FROM pauses WHERE (plan,key) IN ((OLD.plan,OLD.key),(NEW.plan,NEW.key)))
BEGIN SELECT RAISE(ABORT,'recovery update blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_recovery_delete BEFORE DELETE ON recoveries
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=OLD.plan AND key=OLD.key)
BEGIN SELECT RAISE(ABORT,'recovery deletion blocked by operator pause'); END;
CREATE TRIGGER IF NOT EXISTS pause_event BEFORE INSERT ON events
WHEN EXISTS (SELECT 1 FROM pauses WHERE plan=NEW.plan AND key=NEW.step)
BEGIN SELECT RAISE(ABORT,'event blocked by operator pause'); END;
