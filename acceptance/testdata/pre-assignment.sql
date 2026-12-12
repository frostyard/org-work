-- SQLite dump from the pre-assignment org-work binary, after propose/accept/approve.
-- Keep this fixture independent of the current schema so it exercises upgrades.
BEGIN TRANSACTION;
CREATE TABLE plans (
  id INTEGER PRIMARY KEY,
  title TEXT NOT NULL,
  evidence TEXT NOT NULL,
  state TEXT NOT NULL CHECK(state IN ('proposed','accepted','approved','completed')),
  revision TEXT
);
INSERT INTO plans VALUES(1,'Release','design reviewed','approved','https://github.com/acme/plans/blob/0123456789abcdef0123456789abcdef01234567/roadmap.md');
CREATE TABLE steps (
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
INSERT INTO steps VALUES(1,'build','acme/lib','Implement build','Verify build','[]','code','queued',NULL,NULL,NULL,NULL,NULL);
CREATE TABLE limits (
  id INTEGER PRIMARY KEY CHECK(id=1),
  active INTEGER NOT NULL CHECK(active>0),
  branches INTEGER NOT NULL CHECK(branches>0),
  human INTEGER NOT NULL CHECK(human>0)
);
INSERT INTO limits VALUES(1,3,1,3);
CREATE TABLE events (
  id INTEGER PRIMARY KEY,
  stamp TEXT NOT NULL,
  plan INTEGER NOT NULL REFERENCES plans(id),
  step TEXT,
  action TEXT NOT NULL,
  actor TEXT NOT NULL,
  evidence TEXT NOT NULL,
  FOREIGN KEY(plan,step) REFERENCES steps(plan,key)
);
INSERT INTO events VALUES(1,'2026-12-11T03:08:52.05868Z',1,NULL,'proposed','operator','design reviewed');
INSERT INTO events VALUES(2,'2026-12-11T03:08:52.06964Z',1,NULL,'accepted','operator','');
INSERT INTO events VALUES(3,'2026-12-11T03:08:52.079751Z',1,NULL,'approved','operator','https://github.com/acme/plans/blob/0123456789abcdef0123456789abcdef01234567/roadmap.md');
CREATE INDEX events_by_plan ON events(plan,id);
COMMIT;
