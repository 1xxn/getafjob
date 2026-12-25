-- "Show me the first ones": how many applications the user still wants to see before getafjob sends alone.

-- +goose Up
ALTER TABLE autonomy_settings ADD COLUMN first_look smallint NOT NULL DEFAULT 0 CHECK (first_look BETWEEN 0 AND 100);

-- +goose Down
ALTER TABLE autonomy_settings DROP COLUMN first_look;
