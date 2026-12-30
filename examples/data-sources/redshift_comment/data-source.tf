data "redshift_comment" "column" {
  database    = "analytics"
  object_type = "COLUMN"
  object      = "daily_summary"
  schema      = "reporting"
  column      = "day"
}
