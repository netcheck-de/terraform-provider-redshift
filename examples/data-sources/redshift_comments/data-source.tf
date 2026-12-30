data "redshift_comments" "serving_columns" {
  database    = "analytics"
  schema      = "serving"
  object_type = "COLUMN"
}

output "column_comments" {
  value = { for comment in data.redshift_comments.serving_columns.comments : "${comment.object}.${comment.column}" => comment.text }
}
