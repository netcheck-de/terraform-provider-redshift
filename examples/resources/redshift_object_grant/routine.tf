resource "redshift_object_grant" "score" {
  database                = "analytics"
  schema                  = "reporting"
  object                  = "f_score"
  object_type             = "FUNCTION"
  arguments               = ["INTEGER", "VARCHAR"]
  grantee                 = redshift_user.analyst.name
  grantee_type            = "USER"
  privileges              = ["EXECUTE"]
  grant_option_privileges = ["EXECUTE"]
}

resource "redshift_object_grant" "reporting_tables" {
  database     = "analytics"
  schema       = "reporting"
  object_type  = "ALL TABLES"
  grantee      = redshift_role.readers.name
  grantee_type = "ROLE"
  privileges   = ["SELECT"]
}
