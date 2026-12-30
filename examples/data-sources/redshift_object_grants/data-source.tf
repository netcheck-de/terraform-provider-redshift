# Every grant on one table, including group and PUBLIC grantees.
data "redshift_object_grants" "events" {
  database    = "analytics"
  object_type = "TABLE"
  schema      = "reporting"
  object      = "events"
}

# Every object grant one role holds in one database, narrowed to one schema.
data "redshift_object_grants" "analysts" {
  database     = "analytics"
  grantee      = "analysts"
  grantee_type = "ROLE"
  schema       = "reporting"
}

output "events_grants" {
  value = { for grant in data.redshift_object_grants.events.object_grants : "${grant.grantee_type} ${grant.grantee}" => grant.privileges }
}
