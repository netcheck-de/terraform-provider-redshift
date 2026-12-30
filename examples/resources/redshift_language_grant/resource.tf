# Stored procedure authors in the analytics database.
resource "redshift_language_grant" "procedures" {
  database     = "analytics"
  language     = "PLPGSQL"
  grantee      = redshift_role.developers.name
  grantee_type = "ROLE"
  privileges   = ["USAGE"]
}

# A user who may create SQL UDFs and pass that right on.
resource "redshift_language_grant" "sql_udfs" {
  database                = "analytics"
  language                = "SQL"
  grantee                 = redshift_user.udf_owner.name
  grantee_type            = "USER"
  privileges              = ["USAGE"]
  grant_option_privileges = ["USAGE"]
}

# Only the grantees above may create stored procedures: this revokes the built-in USAGE that PUBLIC holds.
resource "redshift_language_grant" "public_procedures" {
  # Opt in only if removal should let everyone create procedures again.
  restore_default_on_destroy = true
  database                   = "analytics"
  language                   = "PLPGSQL"
  grantee                    = "public"
  grantee_type               = "PUBLIC"
  privileges                 = []
}
