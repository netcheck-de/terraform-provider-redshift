import {
  to = redshift_column_grant.events
  id = jsonencode({
    database     = "analytics"
    schema       = "reporting"
    relation     = "events"
    grantee      = "analysts"
    grantee_type = "ROLE"
  })
}
