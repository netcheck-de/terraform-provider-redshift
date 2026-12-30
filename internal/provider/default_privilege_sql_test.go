package provider

import (
	"maps"
	"testing"

	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

// TestDefaultPrivilegeSQL pins the catalog read and ALTER DEFAULT PRIVILEGES statements for every object kind,
// with and without a schema.
func TestDefaultPrivilegeSQL(t *testing.T) {
	tables := map[string]string{"database": "warehouse", "owner": "loader", "schema": "serving", "object_type": "TABLES", "grantee_type": "ROLE", "grantee": "readers"}
	render := func(changes map[string]string, privilege sqlclient.Keyword) func() ([]string, error) {
		fields := maps.Clone(tables)
		maps.Copy(fields, changes)

		return privilegeTargetCase(t, newDefaultPrivilegeResource, fields, privilege)
	}
	checkSQL(t, "default_privilege", []sqlCase{
		{"tables_in_schema_role", render(nil, "SELECT")},
		{"tables_database_wide", render(map[string]string{"schema": ""}, "REFERENCES")},
		{"functions_user", render(map[string]string{"object_type": "FUNCTIONS", "grantee_type": "USER", "grantee": "analyst"}, "EXECUTE")},
		{"procedures_public", render(map[string]string{"schema": "", "object_type": "PROCEDURES", "grantee_type": "PUBLIC", "grantee": "public"}, "EXECUTE")},
		{"tables_group", render(map[string]string{"grantee_type": "GROUP"}, "TRUNCATE")},
		{"quoted_identifiers", render(map[string]string{"database": `Odd"Database`, "owner": `Odd"Owner`, "schema": `Odd"Schema`, "grantee": `Odd"Role`}, "SELECT")},
		{"unsupported_object_type", render(map[string]string{"object_type": "SEQUENCES"}, "SELECT")},
		{"unsupported_grantee_type", render(map[string]string{"grantee_type": "DATASHARE"}, "SELECT")},
		{"empty_owner", render(map[string]string{"owner": ""}, "SELECT")},
		{"current_user_database_wide", render(map[string]string{"owner": "", "schema": ""}, "INSERT")},
		{"functions_public_implicit", render(map[string]string{"schema": "", "object_type": "FUNCTIONS", "grantee_type": "PUBLIC", "grantee": "public"}, "EXECUTE")},
		{"functions_public_implicit_current_user", render(map[string]string{"owner": "", "schema": "", "object_type": "FUNCTIONS", "grantee_type": "PUBLIC", "grantee": "public"}, "EXECUTE")},
		{"functions_public_in_schema", render(map[string]string{"object_type": "FUNCTIONS", "grantee_type": "PUBLIC", "grantee": "public"}, "EXECUTE")},
		{"quoted_implicit_owner", render(map[string]string{"database": `Odd"Database`, "owner": `Odd"Owner`, "schema": "", "object_type": "FUNCTIONS", "grantee_type": "PUBLIC", "grantee": "public"}, "EXECUTE")},
		{"option_user", func() ([]string, error) {
			r := newDefaultPrivilegeResource().(*privilegeResource)
			fields := map[string]string{"database": "warehouse", "owner": `Odd"Owner`, "schema": "serving", "object_type": "TABLES", "grantee_type": "USER", "grantee": `Odd"User`}

			target, err := r.prepare(privilegeObject(t, r, fields))
			if err != nil {
				return nil, err
			}

			return privilegeOptionStatements(target.grant, target.allowed, privilegeSets{privileges: []string{"SELECT"}, options: []string{"SELECT"}}, privilegeSets{privileges: []string{"INSERT", "SELECT"}, options: []string{"INSERT"}})
		}},
	})
}
