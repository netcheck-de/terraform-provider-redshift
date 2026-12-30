import {
  to = redshift_policy_grant.exempt_lookup
  id = jsonencode({
    database    = "warehouse"
    schema      = "public"
    table       = "masking_exempt_emails"
    policy_type = "MASKING"
    policy      = "mask_email"
  })
}
