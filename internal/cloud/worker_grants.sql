-- Applied by tiffin-provisioner migrate for an existing dedicated login.
-- Identity columns generate keys automatically; no sequence grants needed.
grant usage on schema public to :"worker";
grant select (id, name, status, plan_status, first_paid_at, extras_paused_at, server_type, location, ipv4, ipv6,
  addr_mac, generation, hetzner_server_id, hetzner_volume_id, hetzner_firewall_id, hetzner_ssh_key_id,
  dns_state, killed_at, last_heartbeat_at, ready_at, installed_at, attention, provider, enroll_ip,
  volume_gb, deleted_at, offsite_purge_after, offsite_purged_at, https_checked_at, signin_code,
  signin_expires_at, backup_key, offsite_sealed, offsite_expires_at, plan_ended_at),
  update (generation, ssh_keys, host_keys, ssh_open, updated_at, status, enroll_config, hetzner_server_id,
  ipv4, ipv6, server_type, location, volume_gb, addr_mac, hetzner_volume_id, hetzner_firewall_id,
  hetzner_ssh_key_id, dns_state, dns_changed_at, token_fingerprint, signin_code, signin_expires_at,
  signin_requested_at, attention, attention_at, deleted_at, data_deleted, offsite_sealed, offsite_expires_at,
  offsite_purge_after, offsite_purged_at, https_checked_at, ready_at, installed_at)
  on public.cloud_boxes to :"worker";
grant select, insert (box_id, kind, args, token_sealed, token_expires_at),
  update (status, started_at, lease_until, lease_gen, attempts, steps, checkpoint, error, token_sealed, finished_at, not_before)
  on public.cloud_jobs to :"worker";
grant select, update (claimed_at, updated_at, state, error), delete on public.cloud_acme to :"worker";
grant insert (box_id, job_id, purpose, at, method, path, status, ms, error)
  on public.cloud_hetzner_calls to :"worker";
grant select (box_id, status, kind), insert (box_id, kind, key, params), update (status, last_error, done_at)
  on public.cloud_worker_mail to :"worker";
grant select (service, healthy), insert (service, healthy), update (healthy, checked_at)
  on public.cloud_worker_readiness to :"worker";
