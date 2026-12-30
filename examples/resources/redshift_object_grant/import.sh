terraform import redshift_object_grant.report \
  '{"database":"analytics","schema":"reporting","object":"daily_summary","object_type":"TABLE","grantee":"report_readers","grantee_type":"GROUP"}'

# Function overload: comma-separated argument types
terraform import redshift_object_grant.score \
  '{"database":"analytics","schema":"reporting","object":"f_score","object_type":"FUNCTION","arguments":"INTEGER, VARCHAR","grantee":"analyst","grantee_type":"USER"}'
