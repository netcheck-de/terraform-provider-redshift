resource "redshift_column_grant" "events" {
  database     = "analytics"
  schema       = "reporting"
  relation     = "events"
  grantee      = redshift_role.analysts.name
  grantee_type = "ROLE"
  privileges = {
    SELECT = ["id", "label", "created_at"]
    UPDATE = ["label"]
  }
}
