CREATE TABLE IF NOT EXISTS requests(
 id BIGSERIAL PRIMARY KEY, started BIGINT NOT NULL, provider TEXT NOT NULL, account TEXT NOT NULL, region TEXT NOT NULL,
 action TEXT NOT NULL, route VARCHAR(256) NOT NULL, retry BIGINT NOT NULL, qcodec TEXT, request BYTEA,
 status VARCHAR(32) NOT NULL DEFAULT 'started', http BIGINT, code TEXT, request_id TEXT, latency_ms BIGINT,
 codec TEXT, response BYTEA, meta BYTEA, raw_bytes BIGINT DEFAULT 0);
CREATE INDEX IF NOT EXISTS req_time ON requests(started);
CREATE TABLE IF NOT EXISTS stage(request_id BIGINT PRIMARY KEY REFERENCES requests(id),state VARCHAR(32) NOT NULL,changed BIGINT NOT NULL);
CREATE INDEX IF NOT EXISTS stage_state ON stage(state,request_id);
CREATE TABLE IF NOT EXISTS series(id BIGSERIAL PRIMARY KEY, labels TEXT NOT NULL,dimensions TEXT NOT NULL,period BIGINT NOT NULL,latest BIGINT,fingerprint CHAR(64) NOT NULL UNIQUE);
CREATE TABLE IF NOT EXISTS samples(id BIGSERIAL PRIMARY KEY, series BIGINT NOT NULL REFERENCES series(id),
 ts BIGINT NOT NULL, value DOUBLE PRECISION NOT NULL,origin BIGINT NOT NULL REFERENCES requests(id),converted BIGINT NOT NULL,
 version BIGINT NOT NULL DEFAULT 1, last_observed BIGINT);
CREATE INDEX IF NOT EXISTS sample_key ON samples(series,ts,id);
CREATE INDEX IF NOT EXISTS sample_ts ON samples(ts);
CREATE INDEX IF NOT EXISTS sample_origin ON samples(origin);
CREATE TABLE IF NOT EXISTS coverage(target CHAR(64) PRIMARY KEY, catalog BYTEA NOT NULL, cursor_ts BIGINT NOT NULL DEFAULT 0,
 state VARCHAR(32) NOT NULL, checked BIGINT NOT NULL, observations BIGINT NOT NULL DEFAULT 0, resume_from BIGINT);
CREATE TABLE IF NOT EXISTS queue(route VARCHAR(256) NOT NULL,sample BIGINT NOT NULL REFERENCES samples(id),batch BIGINT,PRIMARY KEY(route,sample));
CREATE INDEX IF NOT EXISTS queue_sample ON queue(sample);
CREATE INDEX IF NOT EXISTS queue_batch ON queue(route,batch,sample);
CREATE TABLE IF NOT EXISTS batches(id BIGSERIAL PRIMARY KEY,route VARCHAR(256) NOT NULL, created BIGINT NOT NULL,state VARCHAR(32) NOT NULL,
 payload BYTEA, digest TEXT NOT NULL,tries BIGINT NOT NULL DEFAULT 0,due BIGINT NOT NULL DEFAULT 0);
CREATE INDEX IF NOT EXISTS batches_due ON batches(route,state,id);
CREATE TABLE IF NOT EXISTS sent(route VARCHAR(256) NOT NULL,series BIGINT NOT NULL,ts BIGINT NOT NULL,PRIMARY KEY(route,series));
CREATE TABLE IF NOT EXISTS manifests(id CHAR(64) PRIMARY KEY,codec TEXT NOT NULL,members BYTEA NOT NULL);
CREATE TABLE IF NOT EXISTS manifest_samples(manifest CHAR(64) NOT NULL REFERENCES manifests(id) ON DELETE CASCADE,
 sample BIGINT NOT NULL REFERENCES samples(id),PRIMARY KEY(manifest,sample));
CREATE INDEX IF NOT EXISTS manifest_sample ON manifest_samples(sample);
CREATE TABLE IF NOT EXISTS deliveries(id BIGSERIAL PRIMARY KEY,kind TEXT NOT NULL,peer TEXT NOT NULL,batch BIGINT,
 started BIGINT NOT NULL,finished BIGINT,status BIGINT,bytes BIGINT,count BIGINT,manifest CHAR(64) REFERENCES manifests(id),reason TEXT);
CREATE INDEX IF NOT EXISTS delivery_manifest ON deliveries(manifest);
CREATE INDEX IF NOT EXISTS delivery_time ON deliveries(started);
CREATE TABLE IF NOT EXISTS web_settings(id BIGINT PRIMARY KEY CHECK(id=1), settings BYTEA NOT NULL);
