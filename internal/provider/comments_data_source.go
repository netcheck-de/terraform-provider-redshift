package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/datasource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ = registerDataSource(newCommentsDataSource)

// newCommentsDataSource lists the annotated objects of one database.
func newCommentsDataSource() datasource.DataSource {
	return newCollectionDataSource(collectionSpec{
		name:          "comments",
		databaseField: "database",
		description: "Lists the comments on the database itself and on its schemas, tables, views, columns, and constraints, from `PG_DESCRIPTION` joined to the catalog of each object type. " +
			"Objects without a comment are not listed. With metadata security enabled, objects the connection may not access are hidden from the catalog and their comments are not listed. " + discoveryLocalScope,
		filters: map[string]schema.Attribute{
			"database": discoveryDatabaseFilter("comments"),
			"object_type": schema.StringAttribute{
				Optional: true, Validators: []validator.String{keywordOneOf(commentListKinds...)},
				MarkdownDescription: "Only comments on objects of this type: `DATABASE`, `SCHEMA`, `TABLE`, `VIEW`, `COLUMN`, or `CONSTRAINT`; every type when omitted.",
			},
			"schema": discoveryFilter("Only comments on tables, views, columns, and constraints in this schema; database and schema comments, which have no `schema`, are then left out."),
		},
		element: describedOutputs(collectionElement(newCommentResource, "database", "object_type", "schema", "object", "column", "constraint", "text"), map[string]string{
			"database":    "Database containing the annotated object.",
			"object_type": "`DATABASE`, `SCHEMA`, `TABLE`, `VIEW`, `COLUMN`, or `CONSTRAINT`.",
			"schema":      "Schema of the table, view, column, or constraint; `null` for database and schema comments.",
			"object":      "Name of the database or schema itself; for `TABLE` and `VIEW` the relation; for `COLUMN` and `CONSTRAINT` the table that holds it.",
			"column":      "Annotated column of a `COLUMN` comment; `null` otherwise.",
			"constraint":  "Annotated constraint of a `CONSTRAINT` comment; `null` otherwise.",
			"text":        "Comment text.",
		}),
		list: commentsList,
	})
}

// commentsList runs one query per selected object type in the selected database, at most one per supported type
// however many objects carry comments, and concatenates the results in type order.
func commentsList(ctx context.Context, client *resourceClient, filters types.Object) ([]map[string]attr.Value, error) {
	database, local, err := discoveryLocalDatabase(ctx, client, filters, "database")
	if err != nil || !local {
		return []map[string]attr.Value{}, err
	}

	schemaName := objectString(filters, "schema")

	kinds := commentListKinds
	if kind := objectString(filters, "object_type"); kind != "" {
		kinds = []string{kind}
	}

	items := []map[string]attr.Value{}

	for _, kind := range kinds {
		// Database and schema comments have no schema_name, so a schema filter never matches them.
		if schemaName != "" && (kind == "DATABASE" || kind == "SCHEMA") {
			continue
		}

		query, err := listCommentsQuery(kind, database, schemaName)
		if err != nil {
			return nil, err
		}

		rows, err := client.selectRows(ctx, database, query)
		if err != nil {
			return nil, err
		}

		for _, row := range rows {
			item := map[string]attr.Value{
				"database": types.StringValue(database), "object_type": types.StringValue(kind),
				"schema": types.StringNull(), "object": types.StringValue(row["object_name"]),
				"column": types.StringNull(), "constraint": types.StringNull(), "text": types.StringValue(row["text"]),
			}
			if kind != "DATABASE" && kind != "SCHEMA" {
				item["schema"] = types.StringValue(row["schema_name"])
			}

			if kind == "COLUMN" {
				item["column"] = types.StringValue(row["column_name"])
			}

			if kind == "CONSTRAINT" {
				item["constraint"] = types.StringValue(row["constraint_name"])
			}

			items = append(items, item)
		}
	}

	return items, nil
}
