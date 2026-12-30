data "redshift_object_grant" "report" {
  database     = "analytics"
  schema       = "reporting"
  object       = "daily_summary"
  object_type  = "TABLE"
  grantee      = "report_readers"
  grantee_type = "GROUP"
}
