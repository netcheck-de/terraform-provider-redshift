resource "redshift_datashare_grant" "namespace" {
  database           = redshift_datashare.producer.database
  datashare          = redshift_datashare.producer.name
  consumer_namespace = aws_redshift_cluster.consumer.cluster_namespace_arn
}
