data "redshift_datashare_table" "report" {
  database  = "analytics"
  datashare = "reports"
  schema    = "reporting"
  relation  = "daily_summary"
}
