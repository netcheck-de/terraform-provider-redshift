data "redshift_column_grant" "events" {
  database     = "analytics"
  schema       = "reporting"
  relation     = "events"
  grantee      = "analysts"
  grantee_type = "ROLE"
}
