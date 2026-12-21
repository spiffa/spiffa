-- client_id is the page's id for a verdict or a pick, as for threads and
-- comments, so a retried POST whose first answer was lost finds the one
-- recorded rather than recording a second. ADD COLUMN takes no UNIQUE, so
-- a unique index keeps it once.

-- +goose Up
ALTER TABLE reviews ADD COLUMN client_id TEXT;
CREATE UNIQUE INDEX reviews_client_id ON reviews(client_id);
ALTER TABLE picks ADD COLUMN client_id TEXT;
CREATE UNIQUE INDEX picks_client_id ON picks(client_id);
