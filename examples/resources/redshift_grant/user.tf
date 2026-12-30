resource "redshift_grant" "analyst_tables" {
  database                = "analytics"
  schema                  = "serving"
  grantee                 = redshift_user.analyst.name
  grantee_type            = "USER"
  scope                   = "TABLES"
  privileges              = ["SELECT", "INSERT"]
  grant_option_privileges = ["SELECT"]
}

resource "redshift_grant" "developer_languages" {
  database     = "analytics"
  grantee      = redshift_role.developers.name
  grantee_type = "ROLE"
  scope        = "LANGUAGES"
  privileges   = ["USAGE"]
}

resource "redshift_grant" "loader_copy_jobs" {
  database     = "analytics"
  grantee      = redshift_user.loader.name
  grantee_type = "USER"
  scope        = "COPY JOBS"
  privileges   = ["CREATE", "ALTER", "DROP"]
}

resource "redshift_grant" "reader_templates" {
  database     = "analytics"
  schema       = "serving"
  grantee      = redshift_role.readers.name
  grantee_type = "ROLE"
  scope        = "TEMPLATES"
  privileges   = ["USAGE"]
}
