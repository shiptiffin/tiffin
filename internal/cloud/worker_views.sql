-- Automatically updatable views. Even the provisioner cannot queue a Stripe
-- action or claim that the website's monitor and outbox crons are healthy.
create or replace view cloud_worker_mail as
  select box_id, kind, key, params, status, last_error, done_at from cloud_outbox
  where kind in ('backup_overdue', 'ready', 'attention', 'server_off', 'extras_paused', 'extras_resumed',
    'payment_failed', 'dns_soon', 'dns_removed', 'parked', 'silent', 'down', 'up', 'setup_failed', 'deleted')
  with local check option;
create or replace view cloud_worker_readiness as
  select service, healthy, checked_at from cloud_readiness
  where service in ('provisioner', 'storage')
  with local check option;
