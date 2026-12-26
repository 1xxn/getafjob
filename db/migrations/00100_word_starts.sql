-- A word a user excludes counts in the text of a posting only where a word starts: "SAP" is not in "ASAP", but
-- "Zeitarbeit" is in "Zeitarbeitsfirma". One rule for the job list and the page of a job.

-- +goose Up
-- +goose StatementBegin
CREATE FUNCTION word_starts(body text, word text) RETURNS boolean
LANGUAGE sql IMMUTABLE PARALLEL SAFE
RETURN word ~ '[[:alnum:]]' AND body ~* ('(^|[^[:alnum:]])' || regexp_replace(word, '([^[:alnum:][:space:]])', '\\\1', 'g'));
-- +goose StatementEnd

-- +goose Down
DROP FUNCTION IF EXISTS word_starts(text, text);
