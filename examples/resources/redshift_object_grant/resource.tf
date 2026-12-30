resource "redshift_object_grant" "report" {
  database     = "analytics"
  schema       = "reporting"
  object       = "daily_summary"
  object_type  = "TABLE"
  grantee      = redshift_group.readers.name
  grantee_type = "GROUP"
  privileges   = ["SELECT"]
}
