package provider

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

var _ = registerFakeFamily("view", func() fakeFamily { return &viewFamily{relations: map[string]*fakeViewRelation{}} })

// fakeViewRelation is one view or materialized view in the fake catalog.
type fakeViewRelation struct {
	// schema and name identify the relation as the catalog reports them.
	schema, name string
	// query is the definition body after AS.
	query string
	// owner is the pg_views owner.
	owner string
	// lateBinding records WITH NO SCHEMA BINDING.
	lateBinding bool
	// materialized marks a materialized view.
	materialized bool
	// autoRefresh is the SVV_MV_INFO setting of a materialized view.
	autoRefresh bool
	// autoRefreshInterval is the explicit AUTO REFRESH interval in seconds; zero means the cluster default.
	autoRefreshInterval int64
	// storage lists the ALTER DISTSTYLE and ALTER SORTKEY clauses applied to a materialized view, in order.
	storage []string
}

// definition mimics pg_get_viewdef: Redshift re-renders an ordinary view's SELECT and prints the complete CREATE
// statement of late-binding and materialized views.
func (v *fakeViewRelation) definition() string {
	relation := sqlclient.Identifier(v.schema) + "." + sqlclient.Identifier(v.name)
	switch {
	case v.materialized:
		return "create materialized view " + relation + " as " + v.query + ";"
	case v.lateBinding:
		return "create view " + relation + " as " + v.query + " with no schema binding;"
	default:
		return " " + strings.Join(strings.Fields(v.query), "\n") + ";"
	}
}

// viewFamily emulates views and materialized views keyed by schema and name.
type viewFamily struct {
	// relations maps schema.name to the relation.
	relations map[string]*fakeViewRelation
}

// Representative relations that fullCatalog populates and the lifecycle cases manage.
const (
	fakeViewSchema           = "serving"
	fakeViewName             = "sales_view"
	fakeMaterializedViewName = "sales_summary"
	fakeViewOwner            = "analyst"
	fakeViewQuery            = "SELECT id, label FROM serving.sales"
	fakeMaterializedQuery    = "SELECT label, COUNT(*) AS sales FROM serving.sales GROUP BY label"
)

// fakeViewKey joins the unquoted schema and name.
func fakeViewKey(schema, name string) string {
	return schema + "\x00" + name
}

// populate adds the representative view and materialized view.
func (f *viewFamily) populate() {
	f.relations[fakeViewKey(fakeViewSchema, fakeViewName)] = &fakeViewRelation{schema: fakeViewSchema, name: fakeViewName, query: fakeViewQuery, owner: fakeViewOwner}
	f.relations[fakeViewKey(fakeViewSchema, fakeMaterializedViewName)] = &fakeViewRelation{schema: fakeViewSchema, name: fakeMaterializedViewName, query: fakeMaterializedQuery, owner: fakeViewOwner, materialized: true, autoRefresh: true}
}

// remove deletes a relation, as an outside DROP would.
func (f *viewFamily) remove(name string) {
	delete(f.relations, fakeViewKey(fakeViewSchema, name))
}

// get returns a relation for test setup and assertions.
func (f *viewFamily) get(name string) *fakeViewRelation {
	return f.relations[fakeViewKey(fakeViewSchema, name)]
}

// matching returns the relations a catalog read selects, in schema and name order; an absent schema or name
// parameter matches every relation, as the optional predicates do.
func (f *viewFamily) matching(parameters map[string]string) []*fakeViewRelation {
	var relations []*fakeViewRelation

	for _, key := range slices.Sorted(maps.Keys(f.relations)) {
		relation := f.relations[key]
		if schema, ok := parameters["schema"]; ok && relation.schema != schema {
			continue
		}

		if name, ok := parameters["name"]; ok && relation.name != name {
			continue
		}

		relations = append(relations, relation)
	}

	return relations
}

// fakeViewRelationPattern matches a leading "schema"."name" pair with doubled-quote escapes.
var fakeViewRelationPattern = regexp.MustCompile(`^"((?:[^"]|"")*)"\."((?:[^"]|"")*)"\s*`)

// fakeMaterializedViewStoragePattern matches the documented ALTER MATERIALIZED VIEW storage clauses the resource
// renders.
var fakeMaterializedViewStoragePattern = regexp.MustCompile(`^ALTER (DISTSTYLE (ALL|EVEN|KEY DISTKEY "(?:[^"]|"")+")|COMPOUND SORTKEY \("(?:[^"]|"")+"(, "(?:[^"]|"")+")*\)|SORTKEY NONE)$`)

// fakeViewTarget parses the relation after a statement prefix and returns the remaining text.
func fakeViewTarget(rest string) (schema, name, tail string, err error) {
	match := fakeViewRelationPattern.FindStringSubmatch(rest)
	if match == nil {
		return "", "", "", fmt.Errorf("fake view catalog cannot parse relation in %q", rest)
	}

	unquote := func(text string) string { return strings.ReplaceAll(text, `""`, `"`) }

	return unquote(match[1]), unquote(match[2]), rest[len(match[0]):], nil
}

// query applies view DDL and answers pg_views and SVV_MV_INFO reads.
func (f *viewFamily) query(_ *catalog, _ sqlclient.Connection, sql string, parameters map[string]string) ([]sqlclient.Row, bool, error) {
	switch {
	case strings.HasPrefix(sql, "SELECT schemaname, viewname, viewowner, definition FROM pg_views"):
		var rows []sqlclient.Row
		for _, relation := range f.matching(parameters) {
			rows = append(rows, sqlclient.Row{"schemaname": relation.schema, "viewname": relation.name, "viewowner": relation.owner, "definition": relation.definition()})
		}

		return rows, true, nil
	case strings.HasPrefix(sql, "SELECT RTRIM(schema_name) AS schema_name, RTRIM(name) AS name, autorefresh, autorefresh_interval, has_default_autorefresh_interval FROM svv_mv_info"):
		var rows []sqlclient.Row

		for _, relation := range f.matching(parameters) {
			if relation.materialized {
				interval, isDefault := "300", "t"

				switch {
				case !relation.autoRefresh:
					interval, isDefault = "", "f"
				case relation.autoRefreshInterval != 0:
					interval, isDefault = strconv.FormatInt(relation.autoRefreshInterval, 10), "f"
				}

				rows = append(rows, sqlclient.Row{
					"schema_name": relation.schema, "name": relation.name, "autorefresh": map[bool]string{true: "t", false: "f"}[relation.autoRefresh],
					"autorefresh_interval": interval, "has_default_autorefresh_interval": isDefault,
				})
			}
		}

		return rows, true, nil
	case strings.HasPrefix(sql, "CREATE VIEW "), strings.HasPrefix(sql, "CREATE OR REPLACE VIEW "):
		replace := strings.HasPrefix(sql, "CREATE OR REPLACE VIEW ")

		schema, name, tail, err := fakeViewTarget(strings.TrimPrefix(strings.TrimPrefix(sql, "CREATE OR REPLACE VIEW "), "CREATE VIEW "))
		if err != nil {
			return nil, true, err
		}

		existing := f.relations[fakeViewKey(schema, name)]
		switch {
		case existing != nil && (!replace || existing.materialized):
			return nil, true, fmt.Errorf("relation %q already exists", name)
		case !strings.HasPrefix(tail, "AS "):
			return nil, true, fmt.Errorf("fake view catalog expected AS in %q", sql)
		}

		body, late := strings.CutSuffix(strings.TrimPrefix(tail, "AS "), " WITH NO SCHEMA BINDING")

		relation := &fakeViewRelation{schema: schema, name: name, query: body, owner: "admin", lateBinding: late}
		if existing != nil {
			// CREATE OR REPLACE VIEW keeps ownership and grants.
			relation.owner = existing.owner
		}

		f.relations[fakeViewKey(schema, name)] = relation

		return nil, true, nil
	case strings.HasPrefix(sql, "CREATE MATERIALIZED VIEW "):
		schema, name, tail, err := fakeViewTarget(strings.TrimPrefix(sql, "CREATE MATERIALIZED VIEW "))
		if err != nil {
			return nil, true, err
		}

		if f.relations[fakeViewKey(schema, name)] != nil {
			return nil, true, fmt.Errorf("relation %q already exists", name)
		}

		options, body, found := strings.Cut(tail, "AS ")
		if !found {
			return nil, true, fmt.Errorf("fake view catalog expected AS in %q", sql)
		}

		f.relations[fakeViewKey(schema, name)] = &fakeViewRelation{schema: schema, name: name, query: body, owner: "admin", materialized: true, autoRefresh: strings.Contains(options, "AUTO REFRESH YES"), autoRefreshInterval: fakeRefreshInterval(options)}

		return nil, true, nil
	case strings.HasPrefix(sql, "ALTER TABLE "):
		var relation *fakeViewRelation

		schema, name, tail, parseErr := fakeViewTarget(strings.TrimPrefix(sql, "ALTER TABLE "))
		if parseErr == nil {
			relation = f.relations[fakeViewKey(schema, name)]
		}

		if relation == nil {
			// Tables belong to other families or the legacy switch.
			return nil, false, nil
		}

		owner, found := strings.CutPrefix(tail, "OWNER TO ")
		if !found {
			return nil, true, fmt.Errorf("fake view catalog supports only OWNER TO in %q", sql)
		}

		relation.owner = strings.ReplaceAll(strings.Trim(owner, `"`), `""`, `"`)

		return nil, true, nil
	case strings.HasPrefix(sql, "ALTER MATERIALIZED VIEW "):
		schema, name, tail, err := fakeViewTarget(strings.TrimPrefix(sql, "ALTER MATERIALIZED VIEW "))
		if err != nil {
			return nil, true, err
		}

		relation := f.relations[fakeViewKey(schema, name)]
		if relation == nil || !relation.materialized {
			return nil, true, errors.New("materialized view does not exist")
		}

		switch {
		case strings.HasPrefix(tail, "AUTO REFRESH YES"), tail == "AUTO REFRESH NO":
			relation.autoRefresh, relation.autoRefreshInterval = strings.HasPrefix(tail, "AUTO REFRESH YES"), fakeRefreshInterval(tail)
		case fakeMaterializedViewStoragePattern.MatchString(tail):
			relation.storage = append(relation.storage, tail)
		default:
			return nil, true, fmt.Errorf("fake view catalog does not support %q", sql)
		}

		return nil, true, nil
	case strings.HasPrefix(sql, "DROP VIEW "), strings.HasPrefix(sql, "DROP MATERIALIZED VIEW "):
		materialized := strings.HasPrefix(sql, "DROP MATERIALIZED VIEW ")

		schema, name, _, err := fakeViewTarget(strings.TrimPrefix(strings.TrimPrefix(sql, "DROP MATERIALIZED VIEW "), "DROP VIEW "))
		if err != nil {
			return nil, true, err
		}

		relation := f.relations[fakeViewKey(schema, name)]
		if relation == nil || relation.materialized != materialized {
			return nil, true, fmt.Errorf("view %q does not exist", name)
		}

		delete(f.relations, fakeViewKey(schema, name))

		return nil, true, nil
	}

	return nil, false, nil
}

// fakeRefreshInterval extracts the seconds of AUTO REFRESH YES INTERVAL n; zero means no explicit interval.
func fakeRefreshInterval(clause string) int64 {
	_, seconds, found := strings.Cut(clause, "INTERVAL ")
	if !found {
		return 0
	}

	number, _, _ := strings.Cut(seconds, " ")
	value, _ := strconv.ParseInt(number, 10, 64)

	return value
}
