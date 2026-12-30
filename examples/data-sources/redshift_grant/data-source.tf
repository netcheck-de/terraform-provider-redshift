data "redshift_grant" "readers" {
  database     = "analytics"
  grantee      = "report_readers"
  grantee_type = "ROLE"
  scope        = "TABLES"
  schema       = "reporting"
}
