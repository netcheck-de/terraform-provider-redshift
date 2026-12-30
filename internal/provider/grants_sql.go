package provider

import (
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

// listGrantsStatement lists every identity's grants on the database, or on one of its schemas. Both forms report
// scoped grants with their privilege_scope and admin_option, which SHOW GRANTS FOR omits.
// https://docs.aws.amazon.com/redshift/latest/dg/r_SHOW_GRANTS.html
func listGrantsStatement(database, schema string) string {
	if schema != "" {
		return sqlclient.Stmt("SHOW GRANTS ON SCHEMA").Qualified(database, schema).String()
	}

	return sqlclient.Stmt("SHOW GRANTS ON DATABASE").Ident(database).String()
}

// grantsRecipient builds the redshift_grant tuple a SHOW GRANTS row belongs to, with the identity name its rows
// carry, or reports false for rows of other identity types. Datashares appear as ds:<name>.
func grantsRecipient(database, schema string, row sqlclient.Row) (grantModel, string, bool) {
	data := grantModel{
		Database: types.StringValue(database), Schema: grantsNullable(schema), Scope: types.StringValue(row["privilege_scope"]),
	}
	name, kind := row["identity_name"], strings.ToLower(row["identity_type"])

	switch share, datashare := strings.CutPrefix(name, "ds:"); {
	case datashare && share != "" && kind != "user" && kind != "group" && kind != "public":
		// SHOW GRANTS reports a producer datashare as the synthetic role ds:<name>, not always as type datashare.
		data.Grantee, data.GranteeType = types.StringValue(share), types.StringValue(grantDatashare)
	case kind == "role":
		data.Grantee, data.GranteeType = types.StringValue(name), types.StringValue(grantRole)
	case kind == "user":
		data.Grantee, data.GranteeType = types.StringValue(name), types.StringValue(grantUser)
	default:
		return data, "", false
	}

	return data, name, true
}

// grantsItems folds SHOW GRANTS rows into one element per recipient and scope, keeping only the rows the matching
// redshift_grant tuple reads: valid scopes for the database or schema, as grantRowMatches selects them, narrowed by
// the grantee and grantee_type filters.
func grantsItems(database, schema, grantee, granteeType string, rows []sqlclient.Row) []map[string]attr.Value {
	models := map[string]grantModel{}
	groups := groupPrivilegeRows(rows, func(row sqlclient.Row) []string {
		data, identity, ok := grantsRecipient(database, schema, row)
		if !ok || !slices.Contains(grantScopes, data.Scope.ValueString()) || data.validateTuple() != nil || !data.grantRowMatches(row, identity) {
			return nil
		}

		name, kind := data.Grantee.ValueString(), data.GranteeType.ValueString()
		if (grantee != "" && name != grantee) || (granteeType != "" && kind != granteeType) {
			return nil
		}

		key := []string{data.Scope.ValueString(), kind, name}
		models[strings.Join(key, "\x00")] = data

		return key
	})

	items := make([]map[string]attr.Value, 0, len(groups))
	for _, group := range groups {
		data := models[strings.Join(group.key, "\x00")]
		items = append(items, map[string]attr.Value{
			"database": data.Database, "schema": data.Schema, "scope": data.Scope,
			"grantee": data.Grantee, "grantee_type": data.GranteeType,
			"privileges": group.fold.privilegeSet(), "grant_option_privileges": group.fold.optionSet(),
		})
	}

	return items
}
