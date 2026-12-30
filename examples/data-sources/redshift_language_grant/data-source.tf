data "redshift_language_grant" "developers_plpgsql" {
  database     = "analytics"
  language     = "PLPGSQL"
  grantee      = "developers"
  grantee_type = "ROLE"
}
