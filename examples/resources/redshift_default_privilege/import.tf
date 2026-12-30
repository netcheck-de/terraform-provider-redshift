import {
  to = redshift_default_privilege.reports
  id = jsonencode({
    database     = "analytics"
    owner        = "loader"
    schema       = "reporting"
    object_type  = "TABLES"
    grantee      = "report_readers"
    grantee_type = "GROUP"
  })
}
