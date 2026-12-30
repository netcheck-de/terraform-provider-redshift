data "redshift_default_privilege" "reports" {
  database     = "analytics"
  owner        = "report_loader"
  schema       = "reporting"
  object_type  = "TABLES"
  grantee      = "report_readers"
  grantee_type = "GROUP"
}
