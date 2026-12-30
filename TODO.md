# Provider improvements

Open work on the provider. Implemented types and their ownership boundaries are listed in the
[provider documentation](docs/index.md#resources); development rules live in [DEVELOPMENT.md](DEVELOPMENT.md).

## Backlog

### Deferred

- **`redshift_system_setting`:** [ALTER SYSTEM](https://docs.aws.amazon.com/redshift/latest/dg/r_ALTER_SYSTEM.html) has
  no readback of the persisted value and no reset. `redshift_configuration` reads the session value.
- **`redshift_connect_grant`:**
  [CONNECT](https://docs.aws.amazon.com/redshift/latest/dg/r_GRANT.html#grant-connection-permissions) on a workgroup or
  cluster has no documented `REVOKE` form and no catalog readback.
- **`redshift_copy_job_grant`:** no catalog view or `SHOW` command reports `ALTER` or `DROP` on a COPY job.
- **`redshift_datashare_function`:** catalog rows omit overload signatures; same-name overloads are
  indistinguishable. Use exclusive schema-kind membership until overload-specific readback exists.
- **`redshift_debug_grant` on remote databases:** `SHOW GRANTS ON DATABASE "db@catalog"` can return no rows despite an
  existing ACCOUNT grant, and there is no reliable ACCOUNT-scoped alternative. Manage the grant through a producer-local
  provider.
- **`redshift_external_models`:** `SHOW MODEL ALL`, `SVV_ML_MODEL_INFO`, and `STV_ML_MODEL_INFO` report no model type,
  so only one `SHOW MODEL` per model tells external from trained models. Until a catalog reports the type,
  `redshift_models` lists all models as the listing of `redshift_external_model`.
- **`redshift_external_schema` Kinesis `ALTER`:** patch 199 allows changing `IAM_ROLE` and `REGION` of a Kinesis schema,
  but the `ALTER EXTERNAL SCHEMA` reference documents only Data Catalog, Kafka, and MSK and has no `REGION` option.
  Verify the form on a live warehouse, then make both arguments in-place updates.
- **Datashare stored procedures:** `GRANT EXECUTE ON PROCEDURE name(args) TO DATASHARE name` works, but
  `SVV_DATASHARE_OBJECTS` lists every overload as the same `schema.name` row, so overloads are indistinguishable, as for
  `redshift_datashare_function`. Add a resource once a catalog reports the signature.
- **`SHOW` readers:** `SHOW COLUMNS` splits the type from its length and precision (`character varying` plus
  `character_maximum_length`) where `svv_redshift_columns` returns `character varying(10)`, so it is no drop-in for
  `redshift_columns`. Check the `SHOW CONSTRAINTS`, `SHOW PROCEDURES`, and `SHOW FUNCTIONS` syntax and output against the
  current `pg_constraint` and `svv_redshift_functions` readers before switching.
- **Multidimensional data layout and Iceberg:** patch 193's sort layout has no documented `CREATE TABLE` syntax, and
  Iceberg tables and materialized views (`USING ICEBERG`) are unsupported. Decide ownership before adding either.

### Not planned

- **`redshift_table_as`:** tables created by `CREATE TABLE AS` or `SELECT INTO` own data, not a definition.
- **`redshift_library`:** Python UDFs and their libraries reach end of support after June 30, 2026.
- **`redshift_compression_analysis`:** `ANALYZE COMPRESSION` takes an exclusive table lock, which a refresh must not
  do.
- **`redshift_query_plan`:** `EXPLAIN` is a diagnostic, not infrastructure state.
- **`redshift_external_grant`:** Lake Formation permissions overlap `aws_lakeformation_permissions`.
- **`redshift_external_view`:** Glue Data Catalog views belong to the Glue and Lake Formation side.
- **`redshift_model` training:** `CREATE MODEL` trains asynchronously in Amazon SageMaker, at cost, on every
  replacement.
- **`redshift_sql`:** no generic SQL resource. Transactions, cursors, prepared statements, `SET`/`RESET`/`USE`,
  queries and `CALL`, row mutation, one-time `COPY`/`UNLOAD`, and maintenance (`ANALYZE`, `VACUUM`,
  `REFRESH MATERIALIZED VIEW`, `CANCEL`, `LOCK`) are transport internals or pipeline actions.
- **`redshift_integration_refresh`:** `ALTER DATABASE ... INTEGRATION REFRESH` and per-table `HISTORY_MODE ... FOR TABLE`
  are zero-ETL actions, not state.

## Follow-ups

### 1.0 preparation

- **Provider index (`templates/index.md.tmpl`):** remove the preview notice and the sentence that minor releases before
  1.0 may contain breaking changes.
- **Former upgrade guides:** remove `version_0_5_upgrade.md.tmpl` and `version_0_8_upgrade.md.tmpl` from
  `templates/guides/` and their rows in the index. The Registry keeps them in the documentation of the 0.x releases;
  link to the 0.8 guide there from the 1.0 upgrade guide, for upgrades from an earlier version. State from any earlier
  version is converted directly.

### Testing

- **Terraform nested-attribute mocks:** native `mock_provider` and `override_data` cannot populate nonempty computed
  nested lists/sets (verified with Terraform 1.17.2;
  [hashicorp/terraform#38369](https://github.com/hashicorp/terraform/issues/38369)). Complete-example readback
  postconditions therefore prevent ordinary mocked applies as well as negative runs from executing reliably.
  - **Temporary skip:** `Taskfile.yml`'s `terraform-check` prints an explicit skip instead of invoking
    `terraform -chdir=examples/complete test`. All suites and shared fixtures under `examples/complete/tests/` remain
    as restoration sources, not executed coverage. There is no custom fake-backend adapter or verification bypass.
  - **Retained checks and gap:** formatting, initialization, validation, provider Go contracts, and native mocks in
    `tests/acceptance/infra/tests/` still run. Normal local and release-example applies retain blocking AWS/catalog
    postconditions and behavioral SQL checks, but default deployments do not cover optional SSO, cross-account/model
    scenarios, negative fixture cases, or in-place update scenarios. Failures may surface only during live CI.
  - **Switch back:** first prove native mocks can populate nested lists/sets and nullable nested objects, and that both
    positive and negative postcondition runs pass on every supported Terraform version, updating retained fixtures as
    needed. Replace the skip in `Taskfile.yml` with `terraform -chdir=examples/complete test`, document the restored test
    command in `DEVELOPMENT.md`, and remove this limitation entry. Keep live postconditions intact.

### Features

- **`redshift_user_lockouts`:** Redshift 1.0.613398 (patch 208) still rejects `SHOW USER LOCKOUT` ("account lockout
  security is not supported") on Serverless; 1.0.485645 also rejected it on provisioned. The complete example gates
  the listing behind `user_lockouts`. AWS
  [announces lockouts](https://docs.aws.amazon.com/redshift/latest/mgmt/behavior-changes.html) for patch 210; recheck
  when it rolls out.

### Dependencies

- **`go.yaml.in/yaml/v4` held at v4.0.0-rc.3:** v4.0.0 removes the error types `actionlint` v1.7.12 (the latest
  release) uses, so `go tool actionlint` fails to build. Upgrade once a newer `actionlint` supports yaml v4.0.0.
- **`github.com/gohugoio/hugo` held at v0.169.0:** v0.170.0 and later require yaml v4.0.0, so they wait for the same
  `actionlint` release. The two Dependabot alerts fixed in v0.170.0 do not affect the provider: only the Markdown
  formatter `mdox` uses `hugo`, and only its front matter parser.
