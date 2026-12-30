# The masking expression reads a lookup table, which the policy itself needs SELECT on.
resource "redshift_policy_grant" "exempt_lookup" {
  database    = redshift_masking_policy.email.database
  schema      = "public"
  table       = "masking_exempt_emails"
  policy_type = "MASKING"
  policy      = redshift_masking_policy.email.name
  privileges  = ["SELECT"]
}
