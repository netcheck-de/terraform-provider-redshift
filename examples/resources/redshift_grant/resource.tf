resource "redshift_grant" "readers" {
  for_each = {
    DATABASE = ["USAGE"]
    SCHEMAS  = ["USAGE"]
    TABLES   = ["SELECT"]
  }

  database     = redshift_database.analytics.name
  grantee      = redshift_role.readers.name
  grantee_type = "ROLE"
  scope        = each.key
  privileges   = each.value
}
