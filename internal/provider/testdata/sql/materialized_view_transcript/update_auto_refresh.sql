-- database: admin
SELECT schemaname, viewname, viewowner, definition FROM pg_views WHERE schemaname = :schema AND viewname = :name;
-- params: {"name":"sales_summary","schema":"serving"}

-- database: admin
SELECT RTRIM(schema_name) AS schema_name, RTRIM(name) AS name, autorefresh, autorefresh_interval, has_default_autorefresh_interval FROM svv_mv_info WHERE RTRIM(database_name) = :database AND RTRIM(schema_name) = :schema AND RTRIM(name) = :name;
-- params: {"database":"admin","name":"sales_summary","schema":"serving"}

-- database: admin
ALTER MATERIALIZED VIEW "serving"."sales_summary" AUTO REFRESH NO;
-- params: {}

-- database: admin
SELECT schemaname, viewname, viewowner, definition FROM pg_views WHERE schemaname = :schema AND viewname = :name;
-- params: {"name":"sales_summary","schema":"serving"}

-- database: admin
SELECT RTRIM(schema_name) AS schema_name, RTRIM(name) AS name, autorefresh, autorefresh_interval, has_default_autorefresh_interval FROM svv_mv_info WHERE RTRIM(database_name) = :database AND RTRIM(schema_name) = :schema AND RTRIM(name) = :name;
-- params: {"database":"admin","name":"sales_summary","schema":"serving"}
