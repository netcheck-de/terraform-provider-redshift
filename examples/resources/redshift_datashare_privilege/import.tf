import {
  to = redshift_datashare_privilege.share_admins
  id = jsonencode({
    database     = "warehouse"
    datashare    = "analytics"
    grantee      = "share_admins"
    grantee_type = "ROLE"
  })
}
