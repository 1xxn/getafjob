-- Boards on Rippling's applicant tracking system (#768).

-- +goose Up
ALTER TABLE boards DROP CONSTRAINT boards_ats_check;
ALTER TABLE boards ADD CONSTRAINT boards_ats_check
  CHECK (ats IN ('greenhouse', 'ashby', 'lever', 'smartrecruiters', 'personio', 'recruitee', 'workable', 'workday',
                 'eightfold', 'sitemap', 'careers', 'softgarden', 'join', 'successfactors', 'teamtailor', 'rexx',
                 'umantis', 'dvinci', 'concludis', 'coveto', 'heyrecruit', 'onlyfy', 'oracle', 'rippling'));

-- +goose Down
DELETE FROM boards WHERE ats = 'rippling';
ALTER TABLE boards DROP CONSTRAINT boards_ats_check;
ALTER TABLE boards ADD CONSTRAINT boards_ats_check
  CHECK (ats IN ('greenhouse', 'ashby', 'lever', 'smartrecruiters', 'personio', 'recruitee', 'workable', 'workday',
                 'eightfold', 'sitemap', 'careers', 'softgarden', 'join', 'successfactors', 'teamtailor', 'rexx',
                 'umantis', 'dvinci', 'concludis', 'coveto', 'heyrecruit', 'onlyfy', 'oracle'));
