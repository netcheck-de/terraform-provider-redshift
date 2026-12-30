package provider

import (
	"github.com/hashicorp/terraform-plugin-framework-validators/listvalidator"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/listplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ = registerResource(newObjectGrantResource)

// newObjectGrantResource defines explicit local object privileges for a SQL grantee.
func newObjectGrantResource() resource.Resource {
	attributes := privilegeAttributes()
	grantRecipientAttributes(attributes)

	databaseType := privilegeString("Type of the database, as `redshift_database.database_type` reports it: `SHARED` for a consumer database created from a datashare, or `LOCAL`, the default. Shared grants run from the administration database. Shared routines and snapshots require a SQL superuser to prove complete catalog visibility. Routines have name-wide ACLs, so `FUNCTION` and `PROCEDURE` require arguments to be omitted; producer routine kinds distinguish their identities. Shared procedures use the verified `FUNCTION` ACL syntax, and `ALL PROCEDURES` enumerates current procedure names instead of issuing unsupported native bulk syntax. `ALL FUNCTIONS` covers all shared routine names, including procedures. Object-level access requires `WITH PERMISSIONS`.", true, databaseTypeLocal, databaseTypeShared)
	databaseType.PlanModifiers = []planmodifier.String{stringplanmodifier.RequiresReplaceIf(objectGrantDatabaseTypeChanged, "Changing it replaces the grant.", "Changing it replaces the grant.")}
	attributes["database_type"] = databaseType
	attributes["database"] = privilegeString("Database containing the object; local unless `database_type = \"SHARED\"`.", false)
	attributes["schema"] = privilegeString("Schema containing the object, or whose objects an `ALL …` snapshot covers; required for every type except `DATABASE`.", true)
	attributes["object"] = privilegeString("Table, view, function, procedure, model, or template name; required for `TABLE`, `FUNCTION`, `PROCEDURE`, `MODEL`, and `TEMPLATE` only.", true)
	attributes["object_type"] = privilegeString("`DATABASE`, `SCHEMA`, `TABLE` (including views), `FUNCTION`, `PROCEDURE`, `MODEL` (a machine learning model, whose prediction or inference function is granted through it), `TEMPLATE` (a `COPY` template), or a snapshot of a schema's current objects: `ALL TABLES`, `ALL FUNCTIONS`, or `ALL PROCEDURES`.", false, objectGrantKinds...)
	attributes["arguments"] = schema.ListAttribute{
		Optional: true, ElementType: types.StringType,
		MarkdownDescription: "Input argument types of a local `FUNCTION` or `PROCEDURE` in order, such as `[\"INTEGER\", \"VARCHAR\"]`, which select one overload; omit it for a routine without arguments. Shared routine permissions cover every overload of the name, so shared grants must omit this argument. Types are canonicalized and lengths dropped, because Redshift identifies local overloads by type names only; another spelling of the same types is recorded in place.",
		PlanModifiers:       []planmodifier.List{listplanmodifier.RequiresReplaceIf(objectGrantArgumentsChanged, "Changing the argument types replaces the grant.", "Changing the argument types replaces the grant.")},
		Validators:          []validator.List{listvalidator.SizeAtMost(routineMaxArguments), listvalidator.NoNullValues()},
	}
	attributes["privileges"] = grantPrivilegesAttribute("Exact explicit privilege set; updated in place. An empty set revokes owned privileges. `DATABASE`: `CREATE`, `USAGE`, `TEMPORARY`, `ALTER`. `SCHEMA`: `CREATE`, `USAGE`, `ALTER`, `DROP`. `TABLE`: `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `DROP`, `REFERENCES`, `ALTER`, `TRUNCATE`. `FUNCTION`, `PROCEDURE`, `MODEL`, `ALL FUNCTIONS`, and `ALL PROCEDURES`: `EXECUTE`. `TEMPLATE`: `USAGE`, `ALTER`, `DROP`. `ALL TABLES`: `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `DROP`, `REFERENCES`. A snapshot reports only the privileges every current object holds.")

	return &privilegeResource{
		name: "object_grant", upgrade: objectGrantUpgradeArguments, canonical: objectGrantCanonical, attributes: attributes, grantOptions: true, prepare: objectGrantTarget, partialAllowed: objectGrantConfigAllowed,
		fields: []string{"database", "database_type", "schema", "object", "object_type", "arguments", "grantee", "grantee_type"},
		folded: []string{"database", "schema", "object"},
	}
}
