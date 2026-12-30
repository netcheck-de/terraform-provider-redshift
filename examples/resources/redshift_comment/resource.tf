resource "redshift_comment" "schema" {
  database    = redshift_schema.reporting.database
  object_type = "SCHEMA"
  object      = redshift_schema.reporting.name
  text        = "Curated reporting objects."
}

resource "redshift_comment" "column" {
  database    = "analytics"
  object_type = "COLUMN"
  schema      = "reporting"
  object      = "daily_summary"
  column      = "day"
  text        = "UTC reporting date."
}

resource "redshift_comment" "primary_key" {
  database    = "analytics"
  object_type = "CONSTRAINT"
  schema      = "reporting"
  object      = "daily_summary"
  constraint  = "daily_summary_pkey"
  text        = "One row per reporting day."
}
