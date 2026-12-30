resource "redshift_default_privilege" "reports" {
  database     = "analytics"
  owner        = redshift_user.loader.name
  schema       = "reporting"
  object_type  = "TABLES"
  grantee      = redshift_group.readers.name
  grantee_type = "GROUP"
  privileges   = ["SELECT"]
}
