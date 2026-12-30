data "redshift_datashare_privilege" "share_admins" {
  database     = "warehouse"
  datashare    = "analytics"
  grantee_type = "ROLE"
  grantee      = "share_admins"
}
