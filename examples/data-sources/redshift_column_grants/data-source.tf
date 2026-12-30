data "redshift_column_grants" "events" {
  database = "analytics"
  schema   = "reporting"
  relation = "events"
}

output "events_column_grants" {
  value = { for grant in data.redshift_column_grants.events.column_grants : "${grant.grantee_type} ${grant.grantee}" => grant.privileges }
}
