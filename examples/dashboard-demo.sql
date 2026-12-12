-- Demo only: load into a new disposable database initialized by org-work board.
BEGIN;
INSERT INTO plans(id,title,evidence,state,revision) VALUES
  (1,'Customer report delivery','Report specs and acceptance notes','approved','https://example.org/plans/report/v2'),
  (2,'Quarterly handoff checklist','Proposal: agree who owns support and rollback.','proposed',NULL),
  (3,'Refresh the sample catalog','Design brief reviewed by operations.','accepted',NULL);
INSERT INTO steps(plan,key,repo,brief,done,deps,kind,state,coder,provider,sha,pr) VALUES
  (1,'data-contract','demo/report-service','Agree field names and a stable version for downstream consumers.','Versioned schema checked in and signed off.','[]','manual','done',NULL,NULL,NULL,NULL),
  (1,'sample-export','demo/report-service','Build a repeatable export against the new contract.','Example output matches the published contract.','["data-contract"]','code','coding','builder-river','demo',NULL,NULL),
  (1,'publish-report','demo/report-ui','Wire up delivery once both inputs are ready.','Report is visible to the customer support team.','["data-contract","sample-export"]','code','queued',NULL,NULL,NULL,NULL),
  (1,'release-notes','demo/report-docs','Give support a short summary of the change.','Notes reviewed; checks green and ready for staff merge.','[]','code','ready-for-human','builder-moss','legacy','aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa','https://github.com/demo/report-docs/pull/12'),
  (1,'validate-copy','demo/report-docs','Confirm the report wording with a support lead.','Record the confirmation in the ledger.','[]','manual','queued',NULL,NULL,NULL,NULL),
  (1,'review-mobile-copy','demo/report-docs','Check long captions in narrow report panels.','Captions wrap at phone widths.','[]','code','queued',NULL,NULL,NULL,NULL);
INSERT INTO assignments VALUES
  (1,'sample-export','{"actor":"builder-river","provider":"demo","model":"demo/workbench","reason":"Owns the exporter","assigned_by":"dispatch"}');
UPDATE assignment_policy SET required=1 WHERE id=1;
INSERT INTO events(stamp,plan,step,action,actor,evidence) VALUES
  ('2026-11-18T13:00:00Z',1,NULL,'approved','operator','https://example.org/plans/report/v2'),
  ('2026-11-18T13:15:00Z',1,'data-contract','verified','operator','Sample reviewed with the integration team.'),
  ('2026-11-18T13:30:00Z',1,'sample-export','assigned','dispatch','{"actor":"builder-river","provider":"demo","model":"demo/workbench","reason":"Owns the exporter","assigned_by":"dispatch"}'),
  ('2026-11-18T13:40:00Z',1,'sample-export','claimed','builder-river','demo'),
  ('2026-11-18T14:00:00Z',1,'release-notes','green','checks','["aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","Documentation checks passed"]'),
  ('2026-11-18T14:30:00Z',2,NULL,'proposed','operator','Handoff checklist for support and rollback.');
COMMIT;
