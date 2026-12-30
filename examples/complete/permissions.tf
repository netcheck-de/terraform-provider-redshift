# Column-level access on the consumer-local fixtures. The readers role and group hold no table-level SELECT or UPDATE
# on these relations, which would otherwise supersede the column grants.
resource "redshift_column_grant" "reader_events" {
  provider     = redshift.consumer
  database     = redshift_database.local.name
  schema       = "public"
  relation     = local.local_table_name
  grantee      = redshift_role.readers.name
  grantee_type = "ROLE"
  privileges = {
    SELECT = ["id", "label"]
    UPDATE = ["label"]
  }

  depends_on = [aws_redshiftdata_statement.local_table]
}

# Views accept only column-level SELECT.
resource "redshift_column_grant" "group_event_labels" {
  provider     = redshift.consumer
  database     = redshift_database.local.name
  schema       = "public"
  relation     = local.local_view_name
  grantee      = redshift_group.readers.name
  grantee_type = "GROUP"
  privileges = {
    SELECT = ["label"]
  }

  depends_on = [aws_redshiftdata_statement.local_view]
}

# The readers group sees every column of the managed orders table except the amount, including columns added later.
# It holds no table-level SELECT on the table, which would cover every column.
resource "redshift_column_grant" "group_orders" {
  provider     = redshift.consumer
  database     = redshift_table.orders.database
  schema       = redshift_table.orders.schema
  relation     = redshift_table.orders.name
  grantee      = redshift_group.readers.name
  grantee_type = "GROUP"
  privileges = {
    SELECT = [for column in redshift_table.orders.column : column.name if column.name != "amount"]
  }
}

# Operators may create stored procedures in the local database.
resource "redshift_language_grant" "operator_procedures" {
  provider     = redshift.consumer
  database     = redshift_database.local.name
  language     = "PLPGSQL"
  grantee      = redshift_role.operators.name
  grantee_type = "ROLE"
  privileges   = ["USAGE"]
}

# The loader may create SQL UDFs and pass that right on; only users can hold grant options.
resource "redshift_language_grant" "loader_sql" {
  provider                = redshift.consumer
  database                = redshift_database.local.name
  language                = "SQL"
  grantee                 = redshift_user.loader.name
  grantee_type            = "USER"
  privileges              = ["USAGE"]
  grant_option_privileges = ["USAGE"]
}

data "redshift_column_grant" "reader_events" {
  provider     = redshift.consumer
  database     = redshift_column_grant.reader_events.database
  schema       = redshift_column_grant.reader_events.schema
  relation     = redshift_column_grant.reader_events.relation
  grantee      = redshift_column_grant.reader_events.grantee
  grantee_type = redshift_column_grant.reader_events.grantee_type

  lifecycle {
    postcondition {
      condition     = self.privileges == redshift_column_grant.reader_events.privileges
      error_message = "The reader's catalog column privileges must match every configured privilege and column."
    }
  }
}

data "redshift_column_grant" "groups" {
  for_each = {
    event_labels = redshift_column_grant.group_event_labels
    orders       = redshift_column_grant.group_orders
  }
  provider     = redshift.consumer
  database     = each.value.database
  schema       = each.value.schema
  relation     = each.value.relation
  grantee      = each.value.grantee
  grantee_type = each.value.grantee_type

  lifecycle {
    postcondition {
      condition     = self.privileges == each.value.privileges
      error_message = "Each group's catalog column privileges must match exactly, without exposing excluded columns."
    }
  }
}

data "redshift_language_grant" "operator_procedures" {
  provider     = redshift.consumer
  database     = redshift_language_grant.operator_procedures.database
  language     = redshift_language_grant.operator_procedures.language
  grantee      = redshift_language_grant.operator_procedures.grantee
  grantee_type = redshift_language_grant.operator_procedures.grantee_type

  lifecycle {
    postcondition {
      condition     = self.privileges == redshift_language_grant.operator_procedures.privileges && length(self.grant_option_privileges) == 0
      error_message = "Operators must hold only the managed procedural-language privileges, without grant options."
    }
  }
}

data "redshift_language_grant" "loader_sql" {
  provider     = redshift.consumer
  database     = redshift_language_grant.loader_sql.database
  language     = redshift_language_grant.loader_sql.language
  grantee      = redshift_language_grant.loader_sql.grantee
  grantee_type = redshift_language_grant.loader_sql.grantee_type

  lifecycle {
    postcondition {
      condition = (
        self.privileges == redshift_language_grant.loader_sql.privileges &&
        self.grant_option_privileges == redshift_language_grant.loader_sql.grant_option_privileges
      )
      error_message = "The loader's SQL-language USAGE and grant option must both be present in the catalog."
    }
  }
}

# Every object grant on the local table, after the table-level and column-level grants exist.
data "redshift_object_grants" "local_events" {
  provider    = redshift.consumer
  database    = redshift_database.local.name
  object_type = "TABLE"
  schema      = "public"
  object      = local.local_table_name

  depends_on = [
    redshift_object_grant.loader_events,
    redshift_object_grant.reader_events_option,
    redshift_object_grant.operators_public_tables,
    redshift_column_grant.reader_events,
  ]
}

# Every object grant the loader holds in the local database.
data "redshift_object_grants" "loader" {
  provider     = redshift.consumer
  database     = redshift_database.local.name
  grantee      = redshift_user.loader.name
  grantee_type = "USER"

  depends_on = [redshift_object_grant.loader_events, redshift_object_grant.loader_schema]
}

data "redshift_column_grants" "local" {
  provider = redshift.consumer
  database = redshift_database.local.name
  schema   = "public"

  depends_on = [redshift_column_grant.reader_events, redshift_column_grant.group_event_labels]
}

data "redshift_language_grants" "local" {
  provider = redshift.consumer
  database = redshift_database.local.name

  depends_on = [redshift_language_grant.operator_procedures, redshift_language_grant.loader_sql]
}
