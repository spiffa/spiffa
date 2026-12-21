-- A build's attempts are how many of its runs ended with the server going
-- away mid-build, killed or crashed: a server that starts counts one for
-- each build it finds running. A build left running on its second fails
-- ("stopped mid-build twice"), so that a build that takes the server down
-- does so at most twice, as a derived file does.

-- +goose Up
ALTER TABLE profile_builds ADD COLUMN attempts INTEGER NOT NULL DEFAULT 0;
