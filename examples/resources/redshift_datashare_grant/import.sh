# Account grant
terraform import redshift_datashare_grant.consumer \
  '{"database":"warehouse","datashare":"analytics","consumer_account":"123456789012"}'

# Namespace grant: uses consumer_namespace instead of consumer_account
terraform import redshift_datashare_grant.namespace \
  '{"database":"warehouse","datashare":"analytics","consumer_namespace":"12345678-1234-1234-1234-123456789abc"}'

# Lake Formation account grant: adds via_data_catalog
terraform import redshift_datashare_grant.lake_formation \
  '{"database":"warehouse","datashare":"analytics","consumer_account":"123456789012","via_data_catalog":"true"}'
