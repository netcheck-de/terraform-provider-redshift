resource "redshift_grant" "share_schema" {
  database   = "analytics"
  schema     = "serving"
  datashare  = "analytics_share"
  scope      = "SCHEMA"
  privileges = ["USAGE"]
}

resource "redshift_grant" "share_tables" {
  database   = "analytics"
  schema     = "serving"
  datashare  = "analytics_share"
  scope      = "TABLES"
  privileges = ["SELECT"]
  depends_on = [redshift_grant.share_schema]
}
