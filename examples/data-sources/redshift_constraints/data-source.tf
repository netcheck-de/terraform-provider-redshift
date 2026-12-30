data "redshift_constraints" "orders_keys" {
  database = "analytics"
  schema   = "reporting"
  table    = "orders"
  type     = "PRIMARY KEY"
}

resource "redshift_comment" "orders_key" {
  for_each = { for key in data.redshift_constraints.orders_keys.constraints : key.name => key }

  database    = each.value.database
  object_type = "CONSTRAINT"
  schema      = each.value.schema
  object      = each.value.table
  constraint  = each.value.name
  text        = "Business key: ${join(", ", each.value.columns)}."
}
