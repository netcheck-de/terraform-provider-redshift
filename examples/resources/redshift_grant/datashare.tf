resource "redshift_grant" "share_schema" {
  database     = "analytics"
  schema       = "serving"
  grantee      = "analytics_share"
  grantee_type = "DATASHARE"
  scope        = "SCHEMA"
  privileges   = ["USAGE"]
}

resource "redshift_grant" "share_tables" {
  database     = "analytics"
  schema       = "serving"
  grantee      = "analytics_share"
  grantee_type = "DATASHARE"
  scope        = "TABLES"
  privileges   = ["SELECT"]
  depends_on   = [redshift_grant.share_schema]
}
