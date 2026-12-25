-- Whether the agent may create accounts with employers' sites for the user, where a form wants one.

-- +goose Up
ALTER TABLE autonomy_settings ADD COLUMN accounts boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE autonomy_settings DROP COLUMN accounts;
