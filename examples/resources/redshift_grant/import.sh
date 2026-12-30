# Role grant
terraform import 'redshift_grant.readers["TABLES"]' \
  '{"database":"analytics","role":"ncidc:analytics-readers","scope":"TABLES"}'

# User grant: uses user in place of role and includes schema when set
terraform import redshift_grant.analyst_tables \
  '{"database":"analytics","user":"analyst","schema":"serving","scope":"TABLES"}'

# Datashare grant: uses datashare in place of role and includes schema
terraform import redshift_grant.share_tables \
  '{"database":"analytics","datashare":"analytics_share","schema":"serving","scope":"TABLES"}'
