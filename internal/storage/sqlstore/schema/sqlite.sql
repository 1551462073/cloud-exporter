CREATE TABLE IF NOT EXISTS requests(
 id INTEGER PRIMARY KEY AUTOINCREMENT, started INTEGER NOT NULL, provider TEXT NOT NULL, account TEXT NOT NULL, region TEXT NOT NULL,
 action TEXT NOT NULL, route TEXT NOT NULL, retry INTEGER NOT NULL, qcodec TEXT, request BLOB,
 status TEXT NOT NULL DEFAULT 'started', http INTEGER, code TEXT, request_id TEXT, latency_ms INTEGER,
 codec TEXT, response BLOB, meta BLOB, raw_bytes INTEGER DEFAULT 0);
CREATE INDEX IF NOT EXISTS req_time ON requests(started);
CREATE TABLE IF NOT EXISTS stage(request_id INTEGER PRIMARY KEY REFERENCES requests(id),state TEXT NOT NULL,changed INTEGER NOT NULL);
CREATE INDEX IF NOT EXISTS stage_state ON stage(state,request_id);
CREATE TABLE IF NOT EXISTS series(id INTEGER PRIMARY KEY, labels TEXT NOT NULL,dimensions TEXT NOT NULL,period INTEGER NOT NULL,latest INTEGER,UNIQUE(labels,dimensions));
CREATE TABLE IF NOT EXISTS samples(id INTEGER PRIMARY KEY AUTOINCREMENT, series INTEGER NOT NULL REFERENCES series(id),
 ts INTEGER NOT NULL, value REAL NOT NULL,origin INTEGER NOT NULL REFERENCES requests(id),converted INTEGER NOT NULL,
 version INTEGER NOT NULL DEFAULT 1, last_observed INTEGER);
CREATE INDEX IF NOT EXISTS sample_key ON samples(series,ts,id);
CREATE INDEX IF NOT EXISTS sample_ts ON samples(ts);
CREATE INDEX IF NOT EXISTS sample_origin ON samples(origin);
CREATE TABLE IF NOT EXISTS coverage(target TEXT PRIMARY KEY, catalog BLOB NOT NULL, cursor INTEGER NOT NULL DEFAULT 0,
 state TEXT NOT NULL, checked INTEGER NOT NULL, observations INTEGER NOT NULL DEFAULT 0, resume_from INTEGER);
CREATE TABLE IF NOT EXISTS queue(route TEXT NOT NULL,sample INTEGER NOT NULL REFERENCES samples(id),batch INTEGER,PRIMARY KEY(route,sample));
CREATE INDEX IF NOT EXISTS queue_sample ON queue(sample);
CREATE INDEX IF NOT EXISTS queue_batch ON queue(route,batch,sample);
CREATE TABLE IF NOT EXISTS batches(id INTEGER PRIMARY KEY AUTOINCREMENT,route TEXT NOT NULL, created INTEGER NOT NULL,state TEXT NOT NULL,
 payload BLOB, digest TEXT NOT NULL,tries INTEGER NOT NULL DEFAULT 0,due INTEGER NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS batches_due ON batches(route,state,id);
CREATE TABLE IF NOT EXISTS sent(route TEXT NOT NULL,series INTEGER NOT NULL,ts INTEGER NOT NULL,PRIMARY KEY(route,series));
CREATE TABLE IF NOT EXISTS manifests(id TEXT PRIMARY KEY,codec TEXT NOT NULL,members BLOB NOT NULL);
CREATE TABLE IF NOT EXISTS manifest_samples(manifest TEXT NOT NULL REFERENCES manifests(id) ON DELETE CASCADE,
 sample INTEGER NOT NULL REFERENCES samples(id),PRIMARY KEY(manifest,sample)) WITHOUT ROWID;
CREATE INDEX IF NOT EXISTS manifest_sample ON manifest_samples(sample);
CREATE TABLE IF NOT EXISTS deliveries(id INTEGER PRIMARY KEY AUTOINCREMENT,kind TEXT NOT NULL,peer TEXT NOT NULL,batch INTEGER,
 started INTEGER NOT NULL,finished INTEGER,status INTEGER,bytes INTEGER,count INTEGER,manifest TEXT REFERENCES manifests(id),reason TEXT);
CREATE INDEX IF NOT EXISTS delivery_manifest ON deliveries(manifest);
CREATE INDEX IF NOT EXISTS delivery_time ON deliveries(started);
CREATE TABLE IF NOT EXISTS web_settings(id INTEGER PRIMARY KEY CHECK(id=1), settings BLOB NOT NULL);
PRAGMA application_id=1128418629;
PRAGMA user_version=2;
