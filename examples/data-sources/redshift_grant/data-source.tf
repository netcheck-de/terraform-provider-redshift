data "redshift_grant" "readers" {
  database = "analytics"
  role     = "report_readers"
  scope    = "TABLES"
  schema   = "reporting"
}
