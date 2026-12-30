import {
  to = redshift_language_grant.procedures
  id = jsonencode({
    database     = "analytics"
    language     = "PLPGSQL"
    grantee      = "developers"
    grantee_type = "ROLE"
  })
}
