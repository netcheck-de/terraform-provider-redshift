import {
  to = redshift_comment.column
  id = jsonencode({
    database    = "analytics"
    object_type = "COLUMN"
    schema      = "reporting"
    object      = "daily_summary"
    column      = "day"
  })
}
