-- What people want to hear at certain times.

CREATE TABLE schedules (
    id         TEXT PRIMARY KEY,
    plan       TEXT NOT NULL,            -- JSON of model.SchedulePlan
    label      TEXT NOT NULL,            -- the name of what it plays, as of the last change
    handled_at INTEGER NOT NULL,         -- starts up to this time were done, skipped, or reported
    skip       TEXT NOT NULL DEFAULT '', -- the local date of the start to leave out, such as 2026-12-31
    created_at INTEGER NOT NULL
) STRICT;

-- Schedules that play now, so that they end after a restart, too. A schedule can be deleted meanwhile, so this doesn't
-- refer to it.
CREATE TABLE schedule_runs (
    id    TEXT PRIMARY KEY,
    state TEXT NOT NULL -- JSON of internal/schedule
) STRICT;
