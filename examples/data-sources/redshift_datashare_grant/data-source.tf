data "redshift_datashare_grant" "consumer" {
  database         = "analytics"
  datashare        = "reports"
  consumer_account = "123456789012"
}

data "redshift_datashare_grant" "namespace" {
  database           = "analytics"
  datashare          = "reports"
  consumer_namespace = "12345678-1234-1234-1234-123456789abc"
}
