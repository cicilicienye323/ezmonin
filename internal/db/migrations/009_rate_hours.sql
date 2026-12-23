-- The partner rate per hour for the back office chart: lowest, highest and last, at scale 4.
-- The API writes at most once a minute from a fresh rate.
CREATE TABLE rate_hours (
    hour       timestamptz PRIMARY KEY CHECK (hour = date_trunc('hour', hour, 'UTC')),
    low        bigint NOT NULL CHECK (low > 0),
    high       bigint NOT NULL CHECK (high >= low),
    last       bigint NOT NULL CHECK (last BETWEEN low AND high),
    updated_at timestamptz NOT NULL
);
