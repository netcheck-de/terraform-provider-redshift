SELECT RTRIM(schema_name) AS schema_name, RTRIM(name) AS name, autorefresh, autorefresh_interval, has_default_autorefresh_interval FROM svv_mv_info WHERE RTRIM(database_name) = :database;
