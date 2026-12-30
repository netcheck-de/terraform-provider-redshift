import {
  to = redshift_grant.readers["TABLES"]
  id = jsonencode({
    database     = "analytics"
    grantee      = "ncidc:analytics-readers"
    grantee_type = "ROLE"
    scope        = "TABLES"
  })
}
