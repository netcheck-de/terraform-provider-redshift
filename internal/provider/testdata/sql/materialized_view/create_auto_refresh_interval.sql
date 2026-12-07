CREATE MATERIALIZED VIEW "serving"."sales_summary" AUTO REFRESH YES INTERVAL 600 AS SELECT label, COUNT(*) AS sales FROM serving.sales GROUP BY label;

ALTER TABLE "serving"."sales_summary" OWNER TO "analyst";
