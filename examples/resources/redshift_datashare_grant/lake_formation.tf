resource "redshift_datashare_grant" "lake_formation" {
  database         = redshift_datashare.producer.database
  datashare        = redshift_datashare.producer.name
  consumer_account = var.lake_formation_account_id
  via_data_catalog = true
}

resource "aws_redshift_data_share_authorization" "lake_formation" {
  provider            = aws.producer
  data_share_arn      = redshift_datashare.producer.arn
  consumer_identifier = "DataCatalog/${var.lake_formation_account_id}"

  depends_on = [redshift_datashare_grant.lake_formation]
}
