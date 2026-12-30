package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
)

var _ = registerResource(newDefaultPrivilegeResource)

// newDefaultPrivilegeResource defines creator-specific future object permission tuples.
func newDefaultPrivilegeResource() resource.Resource {
	attributes := privilegeAttributes()
	attributes["restore_default_on_destroy"] = restoreDefaultAttribute()
	grantRecipientAttributes(attributes)
	attributes["privileges"] = grantPrivilegesAttribute("Exact explicit default privilege set; updated in place. `TABLES`: `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `DROP`, `REFERENCES`, `TRUNCATE`. `FUNCTIONS` and `PROCEDURES`: `EXECUTE`. Redshift grants `EXECUTE` on new functions to `PUBLIC` without being asked; the database-wide `PUBLIC` `FUNCTIONS` tuple reports it, an empty set revokes it, and deleting that tuple leaves it revoked unless `restore_default_on_destroy` is `true`.")
	attributes["database"] = privilegeString("Local database receiving default privileges.", false)
	attributes["owner"] = privilegeString("User whose future objects receive the privileges (`FOR USER`). Omit it to define the defaults of the user the provider connects as, which is what Redshift applies without `FOR USER`; the tuple then follows that connection user.", true)
	attributes["schema"] = privilegeString("Schema whose future objects receive the privileges (`IN SCHEMA`); omit it for database-wide defaults. Schema defaults add to the database-wide ones and cannot remove them.", true)
	attributes["object_type"] = privilegeString("`TABLES` (tables and views), `FUNCTIONS`, or `PROCEDURES`.", false, "TABLES", "FUNCTIONS", "PROCEDURES")

	return &privilegeResource{name: "default_privilege", attributes: attributes, fields: []string{"database", "owner", "schema", "object_type", "grantee", "grantee_type"}, prepare: defaultPrivilegeTarget, grantOptions: true, destroyPrivileges: defaultPrivilegeDestroyPrivileges, partialAllowed: defaultPrivilegeConfigAllowed, folded: []string{"database", "schema"}, previousNames: []string{"default_privileges"}}
}
