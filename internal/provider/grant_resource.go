package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// grantResource owns an exact role, user, or datashare privilege set for a database or schema scope.
type grantResource struct {
	// resourceClient provides SQL execution and warehouse ownership checks.
	resourceClient
}

// grantModel is the Terraform state for one recipient/database/scope permission tuple.
type grantModel struct {
	// ID records the permission tuple within the configured warehouse.
	ID types.String `tfsdk:"id"`
	// Database receives the scoped permissions.
	Database types.String `tfsdk:"database"`
	// Schema optionally narrows the scope to one schema.
	Schema types.String `tfsdk:"schema"`
	// Grantee is the receiving role, user, or producer datashare.
	Grantee types.String `tfsdk:"grantee"`
	// GranteeType is ROLE, USER, or DATASHARE; only a user may hold grant options.
	GranteeType types.String `tfsdk:"grantee_type"`
	// Scope selects the ON DATABASE or ON SCHEMA object, or a FOR … IN object class.
	Scope types.String `tfsdk:"scope"`
	// Privileges is the authoritative explicit privilege set for this tuple.
	Privileges types.Set `tfsdk:"privileges"`
	// GrantOptionPrivileges is the subset a user grantee holds WITH GRANT OPTION.
	GrantOptionPrivileges types.Set `tfsdk:"grant_option_privileges"`
}

var _ = registerResource(newGrantResource)

// newGrantResource constructs an authoritative scoped grant handler.
func newGrantResource() resource.Resource { return &grantResource{} }

// grantRecipientAttributes adds the shared grantee and grantee_type attributes, keeping their validators, with
// descriptions that carry the replacement note of permission tuples.
func grantRecipientAttributes(attributes map[string]schema.Attribute) {
	granteeAttributes(attributes)
	attributes["grantee"] = privilegeString("Receiving identity name; use `public` with `grantee_type = \"PUBLIC\"`.", false)
	attributes["grantee_type"] = privilegeString("`ROLE`, `USER`, `GROUP`, or `PUBLIC`.", false, "ROLE", "USER", "GROUP", "PUBLIC")
}

// grantPrivilegesAttribute defines the authoritative privilege set with a type-specific description.
func grantPrivilegesAttribute(description string) schema.SetAttribute {
	return schema.SetAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.NoNullValues()}, MarkdownDescription: description}
}

// Metadata identifies the scoped grant resource to Terraform.
func (r *grantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_grant"
}

// Schema defines the recipient/database/scope tuple and desired privilege set.
func (r *grantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version:             stateVersion,
		MarkdownDescription: "Owns the exact privilege set for one grantee (a role, user, or producer datashare), database, and scope. Other scopes and grantees are independent. `grant_option_privileges` owns which of them a user holds `WITH GRANT OPTION`.",
		Attributes: map[string]schema.Attribute{
			"id": idAttribute(),
			"database": schema.StringAttribute{
				Required: true, MarkdownDescription: "Local or shared database receiving scoped grants.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"schema": schema.StringAttribute{
				Optional: true, MarkdownDescription: "Required for `SCHEMA`; optional for `TABLES`, `FUNCTIONS`, `PROCEDURES`, and `TEMPLATES` to limit the grant to one schema. Omit for `DATABASE`, `SCHEMAS`, `LANGUAGES`, and `COPY JOBS`.",
				PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()},
			},
			"grantee":      privilegeString("Receiving identity name.", false),
			"grantee_type": privilegeString("`ROLE`; `USER`, the only recipient that can hold grant options; or `DATASHARE`, a producer datashare that can receive `SCHEMA` `USAGE` or schema-scoped `TABLES` `SELECT` and requires a local database and `schema`. A datashare grant conflicts with datashare membership resources for the same tuple.", false, grantRecipientKinds...),
			"scope": schema.StringAttribute{
				Required: true, MarkdownDescription: "`DATABASE` or `SCHEMA` for the database or schema itself, or the object class of a scoped grant that covers current and future objects: `SCHEMAS`, `TABLES`, `FUNCTIONS`, `PROCEDURES`, `LANGUAGES`, `COPY JOBS`, or `TEMPLATES`. `FUNCTIONS` and `PROCEDURES` share one Redshift catalog scope.",
				PlanModifiers: []planmodifier.String{replaceKeyword()},
				Validators:    []validator.String{keywordOneOf(grantScopes...)},
			},
			"privileges": schema.SetAttribute{
				Required: true, ElementType: types.StringType,
				MarkdownDescription: "Desired uppercase SQL privileges; updated in place. An empty set revokes all grants for this tuple. `DATABASE`: `CREATE`, `USAGE`, `TEMPORARY`, `ALTER`. `SCHEMAS` and `SCHEMA`: `CREATE`, `USAGE`, `ALTER`, `DROP`. `TABLES`: `SELECT`, `INSERT`, `UPDATE`, `DELETE`, `DROP`, `ALTER`, `TRUNCATE`, `REFERENCES`. `FUNCTIONS` and `PROCEDURES`: `EXECUTE`. `LANGUAGES`: `USAGE`. `COPY JOBS`: `CREATE`, `ALTER`, `DROP`. `TEMPLATES`: `ALTER`, `DROP`, `USAGE`.",
				Validators:          []validator.Set{setvalidator.NoNullValues(), setvalidator.ValueStringsAre(stringvalidator.OneOf(grantScopeNames()...))},
			},
			"grant_option_privileges": grantOptionAttribute(),
		},
	}
	foldNames(&resp.Schema, "database", "schema")
}

// validate checks scope, recipient, privilege, and grant option rules without issuing SQL.
func (data grantModel) validate() error {
	schemaName, scope := knownString(data.Schema), data.Scope.ValueString()
	if _, ok := grantScopePrivileges[scope]; !ok && !data.Scope.IsUnknown() {
		return fmt.Errorf("unsupported scope %q", scope)
	}

	if !data.Scope.IsUnknown() && !data.Schema.IsUnknown() && ((scope == "SCHEMA" && schemaName == "") || (schemaName != "" && !slices.Contains(grantSchemaScopes, scope))) {
		return fmt.Errorf("schema is required for SCHEMA and only valid with SCHEMA, TABLES, FUNCTIONS, PROCEDURES, or TEMPLATES scope")
	}

	// An empty schema reads like an omitted one but selects the whole database, which a lookup default can cause.
	if !data.Schema.IsNull() && !data.Schema.IsUnknown() && schemaName == "" {
		return fmt.Errorf("schema must not be empty; omit it or set it to null for a database-wide grant")
	}

	kind := data.GranteeType.ValueString()
	recipientKnown := !data.GranteeType.IsUnknown()

	if recipientKnown && !data.Grantee.IsUnknown() {
		if _, _, err := data.recipient(); err != nil {
			return err
		}
	}

	if kind == grantDatashare && ((!data.Schema.IsUnknown() && schemaName == "") || (!data.Scope.IsUnknown() && scope != "SCHEMA" && scope != "TABLES")) {
		return fmt.Errorf("datashare grants require a local database, schema, and SCHEMA or TABLES scope")
	}

	allowed := data.allowed()

	privileges := knownStrings(data.Privileges)
	for _, privilege := range privileges {
		if !data.Scope.IsUnknown() && !privilegeAllowed(allowed, privilege) {
			if kind == grantDatashare {
				return fmt.Errorf("datashare %s grants support only %s", scope, allowed[0])
			}

			return fmt.Errorf("%s grants support only %s, not %q", scope, strings.Join(privilegeNames(allowed), ", "), privilege)
		}
	}

	return validateGrantOptions(data.Privileges, data.GrantOptionPrivileges, recipientKnown, kind == grantUser)
}

// read refreshes explicit scoped privileges and grant options, routing local grants to their database and shared
// grants to admin. It returns the database that grants for this tuple run in.
func (r *grantResource) read(ctx context.Context, data *grantModel) (string, bool, error) {
	schemaName := knownString(data.Schema)
	if err := data.validateTuple(); err != nil {
		return "", false, err
	}

	admin := r.database.ValueString()

	rows, err := r.selectRows(ctx, admin, grantDatabaseTypeQuery(data.Database.ValueString()))
	if err != nil || len(rows) == 0 {
		return admin, false, err
	}

	target := admin

	switch rows[0]["database_type"] {
	case "local":
		target = data.Database.ValueString()
	case "shared":
	default:
		return target, false, fmt.Errorf("scoped grants require a local or shared database")
	}

	kind, identity, _ := data.recipient()
	parentDatabase := admin

	if kind == grantDatashare {
		if rows[0]["database_type"] != "local" {
			return target, false, fmt.Errorf("datashare grants require a local database, schema, and SCHEMA or TABLES scope")
		}

		identity, parentDatabase = "ds:"+identity, target
	}

	parents, err := r.selectRows(ctx, parentDatabase, grantRecipientQuery(*data))
	if err != nil || len(parents) == 0 {
		return target, false, err
	}

	if schemaName != "" && rows[0]["database_type"] == "local" {
		// A schema dropped outside Terraform removes the grant instead of failing every refresh.
		schemas, err := r.selectRows(ctx, admin, privilegeSchemaQuery(data.Database.ValueString(), schemaName))
		if err != nil || len(schemas) == 0 {
			return target, false, err
		}
	}

	rows, err = r.queryDatabase(ctx, target, readGrantStatement(*data), nil)
	if err != nil {
		return target, false, err
	}

	var fold privilegeFold

	for _, row := range rows {
		if data.grantRowMatches(row, identity) {
			fold.add(row)
		}
	}

	data.Privileges, data.GrantOptionPrivileges = fold.privilegeSet(), fold.optionSet()

	return target, true, nil
}

// validateTuple checks the identity attributes only, so refreshes of a valid tuple ignore the desired sets.
func (data grantModel) validateTuple() error {
	tuple := data
	tuple.Privileges, tuple.GrantOptionPrivileges = types.SetNull(types.StringType), types.SetNull(types.StringType)

	return tuple.validate()
}

// reconcile revokes unexpected privileges and options, adds missing ones, and verifies the exact sets.
func (r *grantResource) reconcile(ctx context.Context, data grantModel) error {
	if err := data.validate(); err != nil {
		return err
	}

	actual := data

	target, found, err := r.read(ctx, &actual)
	if err != nil {
		return err
	}

	if !found {
		return fmt.Errorf("target database or receiving identity does not exist")
	}

	allowed := data.allowed()

	current := knownStrings(actual.Privileges)
	for _, name := range current {
		if !privilegeAllowed(allowed, name) {
			return fmt.Errorf("unsupported catalog privilege %q", name)
		}
	}

	spec, err := data.spec()
	if err != nil {
		return err
	}

	desiredOptions := knownStrings(data.GrantOptionPrivileges)
	// Removals run before additions; each operation is retryable.
	statements, err := privilegeOptionStatements(spec, allowed,
		privilegeSets{privileges: current, options: knownStrings(actual.GrantOptionPrivileges)},
		privilegeSets{privileges: knownStrings(data.Privileges), options: desiredOptions})
	if err != nil {
		return err
	}

	if err := r.exec(ctx, target, statements...); err != nil {
		return err
	}

	_, found, err = r.read(ctx, &actual)
	if err == nil && (!found || !slices.Equal(knownStrings(actual.Privileges), knownStrings(data.Privileges)) || !slices.Equal(knownStrings(actual.GrantOptionPrivileges), desiredOptions)) {
		err = fmt.Errorf("scoped privileges did not converge after reconciliation")
	}

	return err
}

// Create retains tuple ownership before reconciling idempotent grants.
func (r *grantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data grantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}
	// Invalid tuples must fail before ownership is recorded, or Read and Delete could never succeed.
	if err := data.validate(); err != nil {
		resp.Diagnostics.AddError("Create scoped grant", err.Error())
		return
	}

	// Grants are idempotent; retain ownership even after a partially applied set.
	fields := map[string]string{"database": data.Database.ValueString(), "scope": data.Scope.ValueString(), "grantee": data.Grantee.ValueString(), "grantee_type": data.GranteeType.ValueString()}
	if schemaName := knownString(data.Schema); schemaName != "" {
		fields["schema"] = schemaName
	}

	data.ID = identity(fields)
	data.GrantOptionPrivileges = types.SetValueMust(types.StringType, grantStringValues(knownStrings(data.GrantOptionPrivileges)))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)

	if err := r.reconcile(ctx, data); err != nil {
		resp.Diagnostics.AddError("Create scoped grant", err.Error())
	}
}

// grantStringValues converts names to framework values.
func grantStringValues(names []string) []attr.Value {
	values := make([]attr.Value, 0, len(names))
	for _, name := range names {
		values = append(values, types.StringValue(name))
	}

	return values
}

// ValidateConfig reports invalid scope, recipient, privilege, and grant option combinations during planning.
func (r *grantResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data grantModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	if err := data.validate(); err != nil {
		resp.Diagnostics.AddError("Invalid scoped grant", err.Error())
	}
}

// Read refreshes explicit privileges or removes a grant whose parent is absent.
func (r *grantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data grantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, found, err := r.read(ctx, &data)
	if err != nil {
		resp.Diagnostics.AddError("Read scoped grant", err.Error())
		return
	}

	if !found {
		resp.State.RemoveResource(ctx)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Update reconciles the desired privilege set within the existing tuple.
func (r *grantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data grantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.reconcile(ctx, data); err != nil {
		resp.Diagnostics.AddError("Update scoped grant", err.Error())
		return
	}

	data.GrantOptionPrivileges = types.SetValueMust(types.StringType, grantStringValues(knownStrings(data.GrantOptionPrivileges)))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
}

// Delete revokes privileges owned by this scope without touching other tuples.
func (r *grantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data grantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, found, err := r.read(ctx, &data)
	if err != nil {
		resp.Diagnostics.AddError("Read scoped grant", err.Error())
		return
	}

	if !found {
		return
	}

	data.Privileges, data.GrantOptionPrivileges = types.SetValueMust(types.StringType, nil), types.SetValueMust(types.StringType, nil)
	if err := r.reconcile(ctx, data); err != nil {
		resp.Diagnostics.AddError("Delete scoped grant", err.Error())
	}
}

// ImportState restores a scoped grant from the JSON identity Create records, with an optional schema.
func (r *grantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	values := importFields(ctx, req, resp, importContract{required: []string{"database", "grantee", "grantee_type", "scope"}, optional: []string{"schema"}})
	if schemaName := values["schema"]; schemaName != "" {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("schema"), schemaName)...)
	}
}

// UpgradeState upgrades version 0 state, which named each kind of recipient in an attribute of its own.
func (r *grantResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return stateUpgraders(renamedAttributes, grantUpgradeRecipient)
}

// grantRecipientAttribute maps the recipient attributes and ID keys that version 0.8 retired to their grantee_type.
var grantRecipientAttribute = map[string]string{"role": grantRole, "user": grantUser, "datashare": grantDatashare}

// grantUpgradeRecipient moves the recipient of version 0 state to grantee and grantee_type and records an empty schema,
// which selected the whole database like an omitted one, as null.
func grantUpgradeRecipient(attributes map[string]json.RawMessage) error {
	for attribute, kind := range grantRecipientAttribute {
		var name *string
		if recorded, present := attributes[attribute]; present {
			if err := json.Unmarshal(recorded, &name); err != nil {
				return fmt.Errorf("decode the recorded %s: %w", attribute, err)
			}
		}

		if name != nil && *name != "" {
			attributes["grantee"], attributes["grantee_type"] = attributes[attribute], json.RawMessage(strconv.Quote(kind))
		}

		delete(attributes, attribute)
	}

	if string(attributes["schema"]) == `""` {
		delete(attributes, "schema")
	}

	return updateStateID(attributes, func(fields map[string]string) {
		for attribute, kind := range grantRecipientAttribute {
			if name := fields[attribute]; name != "" {
				fields["grantee"], fields["grantee_type"] = name, kind
			}

			delete(fields, attribute)
		}
	})
}
