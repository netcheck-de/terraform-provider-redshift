# Role grant
terraform import 'redshift_grant.readers["TABLES"]' \
  '{"database":"analytics","grantee":"ncidc:analytics-readers","grantee_type":"ROLE","scope":"TABLES"}'

# User grant limited to one schema
terraform import redshift_grant.analyst_tables \
  '{"database":"analytics","grantee":"analyst","grantee_type":"USER","schema":"serving","scope":"TABLES"}'

# Datashare grant, which always names a schema
terraform import redshift_grant.share_tables \
  '{"database":"analytics","grantee":"analytics_share","grantee_type":"DATASHARE","schema":"serving","scope":"TABLES"}'
