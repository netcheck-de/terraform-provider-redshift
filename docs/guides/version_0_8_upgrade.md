---
subcategory: Upgrade Guides
page_title: Upgrading to version 0.8
description: Breaking changes in version 0.8 and how to update configurations and state.
---

# Upgrading to version 0.8

Version 0.8 names every argument the same way: `name` is an object's own name, and a reference to another object is
named after what it refers to, such as `database`, `role`, or `policy`. Upgrade in two steps:

1. Update the configuration as described below.
2. Run `terraform init -upgrade` and `terraform plan`. The plan must show no changes caused by the upgrade: existing
   state is upgraded automatically and no SQL runs.

## Renamed arguments

| Previous argument              | New argument                 | Resources and their data sources                                                                                                                                                                         |
|--------------------------------|------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| `database_name`                | `database`                   | `redshift_column_grant`, `redshift_comment`, `redshift_datashare_privilege`, `redshift_default_privilege`, `redshift_grant`, `redshift_language_grant`, `redshift_object_grant`, `redshift_policy_grant` |
| `schema_name`                  | `schema`                     | `redshift_column_grant`, `redshift_comment`, `redshift_default_privilege`, `redshift_grant`, `redshift_object_grant`, `redshift_policy_grant`                                                            |
| `object_name`                  | `object`                     | `redshift_comment`, `redshift_object_grant`                                                                                                                                                              |
| `object_name`                  | `relation`                   | `redshift_column_grant`                                                                                                                                                                                  |
| `object_name`                  | `table`                      | `redshift_policy_grant`                                                                                                                                                                                  |
| `column_name`                  | `column`                     | `redshift_comment`                                                                                                                                                                                       |
| `constraint_name`              | `constraint`                 | `redshift_comment`                                                                                                                                                                                       |
| `language_name`                | `language`                   | `redshift_language_grant`                                                                                                                                                                                |
| `datashare_name`               | `datashare`                  | `redshift_datashare_privilege`                                                                                                                                                                           |
| `share_name`                   | `datashare`                  | `redshift_database`                                                                                                                                                                                      |
| `policy_name`                  | `policy`                     | `redshift_policy_grant`                                                                                                                                                                                  |
| `account_id`                   | `consumer_account`           | `redshift_datashare_grant`                                                                                                                                                                               |
| `namespace_id`                 | `consumer_namespace`         | `redshift_datashare_grant`                                                                                                                                                                               |
| `kind`                         | `object_type`                | `redshift_datashare_membership`                                                                                                                                                                          |
| `share_id`                     | `datashare_id`               | `redshift_datashare`, `redshift_inbound_datashares` (data source)                                                                                                                                        |
| `role`, `user`, or `datashare` | `grantee` and `grantee_type` | `redshift_grant`                                                                                                                                                                                         |
| `table`                        | `relation`                   | `redshift_datashare_table`, `redshift_datashare_tables` and `redshift_columns` (data sources only)                                                                                                       |
| `iam_role`                     | `iam_role_arn`               | `redshift_copy_job`, `redshift_external_function`, `redshift_external_model`                                                                                                                             |
| `user_name`                    | `user`                       | `redshift_user_lockouts` (data source only)                                                                                                                                                              |
| `routine_name`                 | `routine`                    | `redshift_routine_parameters` (data source only)                                                                                                                                                         |
| `parameter_name`               | `name`                       | `redshift_routine_parameters` (data source only)                                                                                                                                                         |
| `data_type`                    | `type`                       | `redshift_columns`, `redshift_routine_parameters` (data sources only)                                                                                                                                    |
| `remarks`                      | `comment`                    | `redshift_columns` (data source only)                                                                                                                                                                    |
| `constraint_type`              | `type`                       | `redshift_constraints` (data source only)                                                                                                                                                                |
| `is_locked`                    | `locked`                     | `redshift_user_lockouts` (data source only)                                                                                                                                                              |

The paired lookup and listing data sources use the new names for their arguments, filters, and results, for example
`data.redshift_comments.this.comments[*].schema`. Update every reference to them, including outputs and `for_each`
expressions. Values keep their meaning: `iam_role_arn` still accepts `DEFAULT` and role chains where `iam_role` did.

```terraform
resource "redshift_object_grant" "orders" {
  database     = "warehouse" # was database_name
  schema       = "serving"   # was schema_name
  object_type  = "TABLE"
  object       = "orders"    # was object_name
  grantee      = "analysts"
  grantee_type = "ROLE"
  privileges   = ["SELECT"]
}
```

`redshift_grant` names its recipient like the other grants, so one pair of values now fits all of them:

```terraform
resource "redshift_grant" "readers" {
  database     = "warehouse"
  grantee      = "analysts" # was role
  grantee_type = "ROLE"     # ROLE, USER, or DATASHARE
  scope        = "TABLES"
  privileges   = ["SELECT"]
}
```

## Changed types and values

- `redshift_table.backup` is a Boolean, as in `redshift_materialized_view`: replace `"YES"` with `true` and `"NO"` with
  `false`.
- `redshift_object_grant.arguments` is a list, as in `redshift_function`: replace `"INTEGER, VARCHAR"` with
  `["INTEGER", "VARCHAR"]`, or pass the `arguments` of a `redshift_function` or `redshift_procedure` directly. The import
  ID keeps the comma-separated string.
- `redshift_materialized_view.backup` defaults to `true`, as in `redshift_table`, instead of being unset. Existing views
  are not replaced.
- `redshift_columns` reports the complete `type`, such as `CHARACTER VARYING(64)` instead of `CHARACTER VARYING`.
- `redshift_user_lockouts` reports `lock_reason` in uppercase: `AUTOMATIC` or `MANUAL`.

Keywords such as `grantee_type`, `object_type`, `volatility`, or `encoding` are now accepted in any case in every
resource and data source; privilege names stay uppercase. The documentation spells `database_type` of
`redshift_object_grant` as `SHARED`, which `redshift_database` also reports; `shared` still works.

## Stricter input

Values that were silently ignored, and could widen or revoke a grant, are now errors:

- `redshift_grant.schema` must not be empty. It selected the whole database before; omit it or use `null` for that.
- Lists and sets must not contain `null`, for example in `privileges`. Filter optional values with `compact()`.

## Import IDs

Import IDs use the argument names, so new imports of the renamed resources need the new keys:

```terraform
import {
  to = redshift_grant.reporting
  id = jsonencode({
    database     = "analytics"
    schema       = "reporting"
    grantee      = "readers"
    grantee_type = "ROLE"
    scope        = "SCHEMA"
  })
}
```

An ID with an unknown key, such as a retired name, is rejected: a grant imported without its schema would otherwise
cover the whole database. IDs in existing state are renamed automatically, and import blocks that were already applied
keep working.

## Column removal warnings

`redshift_table` now warns during planning when an in-place update drops columns and their data. Plans and SQL are
unchanged.
