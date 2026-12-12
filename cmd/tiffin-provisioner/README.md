# Provisioner database access

Without `CONTROL_DATABASE_MODE`, the worker still applies migrations on startup using
`CONTROL_DATABASE_URL`. To keep schema ownership out of the running worker, use
the restricted mode below.

1. Use a dedicated existing PostgreSQL login for this worker. It needs no owner
   membership, role administration, schema creation, or unrelated project access.
   For Tiffin's PgBouncer, use a permitted `p_` login such as `p_ship_worker`
   with its own credentials. Ensure the pooler can authenticate the role.
2. From a trusted migration environment, inject the website database owner's
   connection URL as `CONTROL_MIGRATION_DATABASE_URL`. Keep that secret out of
   the worker project and its builds. Use the release's binary to run

   ```sh
   tiffin-provisioner migrate p_ship_worker
   ```

   This applies the schema and views in `public`, grants database connection,
   then applies [the worker grants](../../internal/cloud/worker_grants.sql).
   Omitting the role applies only the migrations. Repeat before upgrading the
   worker. If the grant step fails, correct the role and run the command again.
   Grants are additive. Review existing and inherited rights before use.
3. Set the provisioner's `CONTROL_DATABASE_URL` to the worker login's URL for
   the same database and set `CONTROL_DATABASE_MODE=restricted`. Deploy the
   worker. Confirm fresh provisioner and storage checks in the website's admin
   panel. The worker refuses owner credentials or a missing migration and
   retries without applying DDL.

The role can process jobs, manage selected box fields and ACME challenges, append
provider call records, queue operational mail, and update worker readiness.
Filtered views separate those last two operations from Stripe actions and website
cron health. PostgreSQL 18 generates the identity keys on insert without granting
direct sequence access. The restricted role remains trusted to manage servers
and open queued provisioning credentials.

The grant regression runs only against the disposable PostgreSQL test cluster.

```sh
env -u TIFFIN_CLOUD_TEST_PG go test ./internal/cloud -run TestRestrictedWorker -count=1
```
