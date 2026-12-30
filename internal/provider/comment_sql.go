package provider

import (
	"fmt"

	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

// commentKinds maps each supported object_type to its COMMENT ON keyword. Lookup is case-sensitive, matching the
// schema validator, so an unsupported spelling fails instead of being normalized.
var commentKinds = map[string]sqlclient.Keyword{"DATABASE": "DATABASE", "SCHEMA": "SCHEMA", "TABLE": "TABLE", "VIEW": "VIEW", "COLUMN": "COLUMN", "CONSTRAINT": "CONSTRAINT"}

// Annotation sources per target kind. The LEFT JOIN keeps a row for an existing object without a comment, so read
// can tell a missing object from an empty annotation.
const (
	// commentText reports an absent annotation as the empty string that clears it.
	commentText sqlclient.Keyword = "COALESCE(d.description, '') AS text"
	// commentDatabaseSource joins database comments.
	commentDatabaseSource sqlclient.Keyword = "pg_database o LEFT JOIN pg_description d ON d.objoid = o.oid AND d.classoid = 'pg_database'::regclass AND d.objsubid = 0"
	// commentSchemaSource joins schema comments.
	commentSchemaSource sqlclient.Keyword = "pg_namespace o LEFT JOIN pg_description d ON d.objoid = o.oid AND d.classoid = 'pg_namespace'::regclass AND d.objsubid = 0"
	// commentRelationSource joins table and view comments, which pg_description stores with objsubid 0.
	commentRelationSource sqlclient.Keyword = "pg_class o JOIN pg_namespace n ON n.oid = o.relnamespace LEFT JOIN pg_description d ON d.objoid = o.oid AND d.classoid = 'pg_class'::regclass AND d.objsubid = 0"
	// commentColumnSource joins column comments, which pg_description stores under the column's attnum.
	commentColumnSource sqlclient.Keyword = "pg_class o JOIN pg_namespace n ON n.oid = o.relnamespace JOIN pg_attribute a ON a.attrelid = o.oid AND a.attnum > 0 AND NOT a.attisdropped LEFT JOIN pg_description d ON d.objoid = o.oid AND d.classoid = 'pg_class'::regclass AND d.objsubid = a.attnum"
	// commentConstraintSource joins constraint comments, which pg_description stores against the pg_constraint row
	// rather than its table, so the constraint name alone does not identify them.
	commentConstraintSource sqlclient.Keyword = "pg_constraint k JOIN pg_class o ON o.oid = k.conrelid JOIN pg_namespace n ON n.oid = o.relnamespace LEFT JOIN pg_description d ON d.objoid = k.oid AND d.classoid = 'pg_constraint'::regclass AND d.objsubid = 0"
	// commentTableKinds selects the relations a TABLE comment targets.
	commentTableKinds sqlclient.Keyword = "o.relkind IN ('r', 'm')"
	// commentViewKind selects the relations a VIEW comment targets.
	commentViewKind sqlclient.Keyword = "o.relkind = 'v'"
	// commentAnnotated keeps only objects that carry an annotation.
	commentAnnotated sqlclient.Keyword = "d.description IS NOT NULL"
)

// commentKnownTarget checks target constraints as soon as their dependent inputs are known.
func commentKnownTarget(data commentModel) error {
	if data.ObjectType.IsUnknown() {
		return nil
	}

	kind := data.ObjectType.ValueString()
	if _, supported := commentKinds[kind]; !supported {
		return fmt.Errorf("unsupported comment object_type %q", kind)
	}

	if kind == "DATABASE" || kind == "SCHEMA" {
		if knownString(data.Schema) != "" || knownString(data.Column) != "" {
			return fmt.Errorf("%s does not accept schema or column", kind)
		}

		if knownString(data.Constraint) != "" {
			return fmt.Errorf("constraint is required only for CONSTRAINT")
		}

		if kind == "DATABASE" && !data.Object.IsUnknown() && !data.Database.IsUnknown() && !data.Object.Equal(data.Database) {
			return fmt.Errorf("DATABASE object must equal database")
		}

		return nil
	}

	if !data.Schema.IsUnknown() && data.Schema.ValueString() == "" {
		return fmt.Errorf("schema is required for %s", kind)
	}

	if !data.Column.IsUnknown() && (kind == "COLUMN") != (data.Column.ValueString() != "") {
		return fmt.Errorf("column is required only for COLUMN")
	}

	if !data.Constraint.IsUnknown() && (kind == "CONSTRAINT") != (data.Constraint.ValueString() != "") {
		return fmt.Errorf("constraint is required only for CONSTRAINT")
	}

	if !data.Object.IsUnknown() && data.Object.ValueString() == "" {
		return fmt.Errorf("object is required for %s", kind)
	}

	return nil
}

// commentTarget validates and renders the same target for both COMMENT ON and catalog reads.
func commentTarget(data commentModel) (sqlclient.Statement, sqlclient.Query, error) {
	kind, name, schemaName, column := data.ObjectType.ValueString(), data.Object.ValueString(), data.Schema.ValueString(), data.Column.ValueString()
	constraint := data.Constraint.ValueString()

	keyword, supported := commentKinds[kind]
	if !supported {
		return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("unsupported comment object_type %q", kind)
	}

	statement, query := sqlclient.Stmt("COMMENT ON").Kw(keyword), sqlclient.Select(commentText)
	nameBinding := sqlclient.Bind("name", name)

	switch kind {
	case "DATABASE", "SCHEMA":
		if schemaName != "" || column != "" {
			return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("%s does not accept schema or column", kind)
		}

		if constraint != "" {
			return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("constraint is required only for CONSTRAINT")
		}

		if kind == "SCHEMA" {
			return statement.Ident(name), query.From(commentSchemaSource).Where("o.nspname = :name", nameBinding), nil
		}

		if name != data.Database.ValueString() {
			return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("DATABASE object must equal database")
		}

		return statement.Ident(name), query.From(commentDatabaseSource).Where("o.datname = :name", nameBinding), nil
	}

	if schemaName == "" {
		return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("schema is required for %s", kind)
	}

	if (kind == "COLUMN") != (column != "") {
		return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("column is required only for COLUMN")
	}

	if (kind == "CONSTRAINT") != (constraint != "") {
		return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("constraint is required only for CONSTRAINT")
	}

	if name == "" {
		// Qualified omits empty qualifiers, which would turn schema.""."column" into a different column.
		return sqlclient.Statement{}, sqlclient.Query{}, fmt.Errorf("object is required for %s", kind)
	}

	schemaBinding := sqlclient.Bind("schema", schemaName)
	if kind == "CONSTRAINT" {
		// Constraint names are unique only per table, so both the statement and the read name the table.
		statement = statement.Ident(constraint).Kw("ON").Qualified(schemaName, name)
		query = query.From(commentConstraintSource).
			Where("k.conname = :constraint", sqlclient.Bind("constraint", constraint)).
			Where("o.relname = :name", nameBinding).Where("n.nspname = :schema", schemaBinding)

		return statement, query, nil
	}

	if kind == "COLUMN" {
		statement = statement.Qualified(schemaName, name, column)
		query = query.From(commentColumnSource).Where("a.attname = :column", sqlclient.Bind("column", column))
	} else {
		statement = statement.Qualified(schemaName, name)
		query = query.From(commentRelationSource)
	}

	query = query.Where("o.relname = :name", nameBinding).Where("n.nspname = :schema", schemaBinding).
		WhereIf(kind == "VIEW", commentViewKind).
		WhereIf(kind == "TABLE", commentTableKinds)

	return statement, query, nil
}

// commentStatement sets text on the target. Empty text renders IS NULL, because Redshift removes an annotation
// only that way.
func commentStatement(data commentModel, text string) (string, error) {
	target, _, err := commentTarget(data)
	if err != nil {
		return "", err
	}

	if text == "" {
		return target.Kw("IS NULL").String(), nil
	}

	return target.KwLit("IS", text).String(), nil
}

// readCommentQuery reads the target's annotation in the target database.
func readCommentQuery(data commentModel) (sqlclient.Query, error) {
	_, query, err := commentTarget(data)
	return query, err
}

// commentDatabaseQuery checks in the administration database that the target database is local, because the
// annotation query must run inside it.
func commentDatabaseQuery(data commentModel) sqlclient.Query {
	return sqlclient.Select("database_name").
		From("svv_redshift_databases").
		Where("database_name = :database", sqlclient.Bind("database", data.Database.ValueString())).
		Where("database_type = 'local'")
}

// commentListKinds are the object types a comment listing reads, in listing order, one catalog query each.
var commentListKinds = []string{"DATABASE", "SCHEMA", "TABLE", "VIEW", "COLUMN", "CONSTRAINT"}

// listCommentsQuery lists the annotated objects of one kind in the connected database, from the same sources the
// resource reads. database names the connected database, whose own comment is the only DATABASE annotation a
// redshift_comment there manages; schemaName, when set, narrows the relation kinds to one schema.
func listCommentsQuery(kind, database, schemaName string) (sqlclient.Query, error) {
	relation := func(source sqlclient.Keyword, extra ...sqlclient.Keyword) sqlclient.Query {
		columns := append([]sqlclient.Keyword{"n.nspname AS schema_name", "o.relname AS object_name"}, extra...)

		return sqlclient.Select(append(columns, commentText)...).
			From(source).Where(commentAnnotated).OptEq("n.nspname", "schema", schemaName)
	}

	switch kind {
	case "DATABASE":
		return sqlclient.Select("o.datname AS object_name", commentText).From(commentDatabaseSource).
			Where("o.datname = :database", sqlclient.Bind("database", database)).Where(commentAnnotated), nil
	case "SCHEMA":
		return sqlclient.Select("o.nspname AS object_name", commentText).From(commentSchemaSource).
			Where(commentAnnotated).OrderBy("o.nspname"), nil
	case "TABLE":
		return relation(commentRelationSource).Where(commentTableKinds).OrderBy("n.nspname", "o.relname"), nil
	case "VIEW":
		return relation(commentRelationSource).Where(commentViewKind).OrderBy("n.nspname", "o.relname"), nil
	case "COLUMN":
		return relation(commentColumnSource, "a.attname AS column_name").OrderBy("n.nspname", "o.relname", "a.attnum"), nil
	case "CONSTRAINT":
		return relation(commentConstraintSource, "k.conname AS constraint_name").OrderBy("n.nspname", "o.relname", "k.conname"), nil
	default:
		return sqlclient.Query{}, fmt.Errorf("unsupported comment object_type %q", kind)
	}
}
