-- v38 (compatible with v10+): Move local pagination markers to Crychic's namespace
UPDATE room SET prev_batch = 'moe.crychic.pagination_complete' WHERE prev_batch = 'fi.mau.gomuks.pagination_complete';
UPDATE room SET prev_batch = 'moe.crychic.timeline_pruned' WHERE prev_batch = 'crychic.timeline_pruned';
