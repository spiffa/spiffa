-- host is the quick tunnel's address a device paired on: its cookie works
-- there only, since a new address means every device pairs again (spec
-- section 2 item 14). A device paired before hosts were kept has none, so it
-- pairs again too.

-- +goose Up
ALTER TABLE devices ADD COLUMN host TEXT;
