terraform import redshift_default_privilege.reports \
  '{"database":"analytics","owner":"loader","schema":"reporting","object_type":"TABLES","grantee":"report_readers","grantee_type":"GROUP"}'

# Defaults of the connection user: no owner key
terraform import redshift_default_privilege.mine \
  '{"database":"analytics","object_type":"TABLES","grantee":"analyst","grantee_type":"USER"}'
