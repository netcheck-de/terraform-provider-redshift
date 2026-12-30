# Database-wide and scoped grants of one database.
data "redshift_grants" "analytics" {
  database = "analytics"
}

# Grants on one schema and the scoped grants limited to it, for one role.
data "redshift_grants" "reporting" {
  database     = "analytics"
  schema       = "reporting"
  grantee      = "analysts"
  grantee_type = "ROLE"
}

output "analytics_grants" {
  value = [for grant in data.redshift_grants.analytics.grants : "${coalesce(grant.role, grant.user, grant.datashare)} ${grant.scope}: ${join(", ", grant.privileges)}"]
}
