import {
  to = redshift_object_grant.report
  id = jsonencode({
    database     = "analytics"
    schema       = "reporting"
    object       = "daily_summary"
    object_type  = "TABLE"
    grantee      = "report_readers"
    grantee_type = "GROUP"
  })
}
