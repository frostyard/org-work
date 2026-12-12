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
