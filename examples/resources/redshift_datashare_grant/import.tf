import {
  to = redshift_datashare_grant.consumer
  id = jsonencode({
    database         = "warehouse"
    datashare        = "analytics"
    consumer_account = "123456789012"
  })
}
