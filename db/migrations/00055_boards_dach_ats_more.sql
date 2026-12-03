-- Boards on umantis, d.vinci, concludis, coveto and heyrecruit (#678).

-- +goose Up
ALTER TABLE boards DROP CONSTRAINT boards_ats_check;
ALTER TABLE boards ADD CONSTRAINT boards_ats_check
  CHECK (ats IN ('greenhouse', 'ashby', 'lever', 'smartrecruiters', 'personio', 'recruitee', 'workable', 'workday',
                 'eightfold', 'sitemap', 'careers', 'softgarden', 'join', 'successfactors', 'teamtailor', 'rexx',
                 'umantis', 'dvinci', 'concludis', 'coveto', 'heyrecruit'));

-- +goose Down
DELETE FROM boards WHERE ats IN ('umantis', 'dvinci', 'concludis', 'coveto', 'heyrecruit');
ALTER TABLE boards DROP CONSTRAINT boards_ats_check;
ALTER TABLE boards ADD CONSTRAINT boards_ats_check
  CHECK (ats IN ('greenhouse', 'ashby', 'lever', 'smartrecruiters', 'personio', 'recruitee', 'workable', 'workday',
                 'eightfold', 'sitemap', 'careers', 'softgarden', 'join', 'successfactors', 'teamtailor', 'rexx'));
