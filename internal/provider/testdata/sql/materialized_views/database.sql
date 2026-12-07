-- database: admin
SELECT schemaname, viewname, viewowner, definition FROM pg_views WHERE schemaname !~ '^pg_' AND schemaname <> 'information_schema' ORDER BY schemaname, viewname;
-- params: {}

-- database: admin
SELECT RTRIM(schema_name) AS schema_name, RTRIM(name) AS name, autorefresh, autorefresh_interval, has_default_autorefresh_interval FROM svv_mv_info WHERE RTRIM(database_name) = :database;
-- params: {"database":"admin"}
