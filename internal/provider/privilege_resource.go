package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/setvalidator"
	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/setdefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

// privilegeResource shares exact-set reconciliation, while each grant supplies its SQL/catalog contract.
type privilegeResource struct {
	// resourceClient provides SQL execution and warehouse ownership checks.
	resourceClient

	// name is the Terraform resource suffix for this concrete permission contract.
	name string
	// attributes defines this contract's identity fields and privilege set.
	attributes map[string]schema.Attribute
	// fields lists identity attributes persisted in JSON import IDs.
	fields []string
	// canonical rewrites identity fields that configuration may spell in several ways, such as a keyword in any
	// case, to the one spelling identities record, so a lookup and an import agree with Create.
	canonical func(map[string]string)
	// prepare validates the tuple and supplies its catalog and mutation contract.
	prepare func(types.Object) (privilegeTarget, error)
	// grantOptions adds grant_option_privileges, so a user grantee can hold privileges WITH GRANT OPTION.
	// Without it, catalog grant options are rejected as unmanaged, because REVOKE would silently drop them.
	grantOptions bool
	// recipient renders the grantee for contracts whose recipient is not a SQL identity, such as RLS POLICY "p";
	// it replaces the grantee that prepare rendered, and such recipients never hold grant options.
	recipient func(types.Object) (sqlclient.Statement, error)
	// optionRecipient reports whether the tuple names a user, the only recipient Redshift grants options to, for
	// contracts that identify users by another attribute than grantee_type; nil checks grantee_type = USER.
	optionRecipient func(types.Object) bool
	// destroyPrivileges optionally restores a documented built-in default instead of revoking the tuple.
	destroyPrivileges func(types.Object) ([]string, error)
	// partialAllowed validates known selectors and supplies their allowlist without requiring generated names.
	partialAllowed func(types.Object) ([]sqlclient.Keyword, error)
	// folded lists the identity attributes that name objects Redshift folds to lowercase.
	folded []string
	// previousNames lists earlier resource suffixes of this contract, whose state a moved block transfers.
	previousNames []string
	// renamed overrides renamedAttributes for a contract whose object_name has a more specific name.
	renamed map[string]string
	// upgrade optionally converts version 0 values whose type changed.
	upgrade func(map[string]json.RawMessage) error
}

// catalogCheck is a parameterized statement used for parent existence or permission reads.
type catalogCheck struct {
	// sql is a trusted catalog statement containing named parameter placeholders.
	sql string
	// parameters binds values without interpolating them into catalog SQL.
	parameters map[string]string
	// local runs the check in the tuple's database instead of the administration database, for catalogs such as
	// SHOW TEMPLATES that cannot reach another database.
	local bool
}

// privilegeTarget describes catalog discovery and SQL mutation for one authoritative permission tuple.
type privilegeTarget struct {
	// database overrides the admin connection for database-local permission operations.
	database string
	// checks confirms parent objects and identities still exist.
	checks []catalogCheck
	// query reads the explicit privilege set owned by this tuple.
	query catalogCheck
	// grant renders the GRANT and REVOKE statements for this tuple.
	grant grantSpec
	// allowed is the privilege allowlist used before emitting mutation SQL.
	allowed []sqlclient.Keyword
	// filter optionally excludes rows belonging to other grantees or scopes.
	filter func(sqlclient.Row) bool
	// implicit lists owned privileges a read may not expose, such as PUBLIC's language defaults or privileges held
	// by only some snapshot members; reconciliation revokes each undesired one even when observation cannot see it.
	implicit []string
	// mutationGuard detects catalog overlaps that reads can observe but individual grants cannot safely reconcile.
	mutationGuard *catalogCheck
	// mutationConflict explains how to resolve a nonempty mutationGuard result without cascading other ownership.
	mutationConflict string
	// snapshot intersects per-object catalog reads when no database-local privilege view reaches the target.
	snapshot *privilegeSnapshot
	// implicitOptions revokes the grant option of every desired privilege configured without one, because the read
	// cannot see an option held on only some snapshot members.
	implicitOptions bool
	// scopeWide marks a grant on a schema's current objects, which resources applied in parallel can add to between
	// its write and its verification.
	scopeWide bool
	// completeCatalog requires proof that metadata enumeration and absence checks cannot be privilege-filtered.
	completeCatalog bool
}

// privilegeString defines an immutable nonempty permission identity field. With choices it is a keyword, which
// configuration may spell in any case.
func privilegeString(description string, optional bool, choices ...string) schema.StringAttribute {
	attribute := schema.StringAttribute{
		Required: !optional, Optional: optional, MarkdownDescription: description,
		PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, Validators: []validator.String{stringvalidator.LengthAtLeast(1)},
	}

	if len(choices) != 0 {
		attribute.PlanModifiers, attribute.Validators = []planmodifier.String{replaceKeyword()}, []validator.String{keywordOneOf(choices...)}
	}

	return attribute
}

// objectString retrieves a string field, treating absent or null fields as empty.
func objectString(data types.Object, key string) string {
	value, ok := data.Attributes()[key]
	if !ok {
		return ""
	}

	return value.(types.String).ValueString()
}

// withPrivileges copies an object with a deterministic Terraform privilege set.
func withPrivileges(data types.Object, privileges []string) types.Object {
	return withPrivilegeSet(data, "privileges", privileges)
}

// withGrantOptions copies an object with a deterministic grant option set; types without grant options keep theirs.
func withGrantOptions(data types.Object, options []string) types.Object {
	if _, ok := data.Attributes()["grant_option_privileges"]; !ok {
		return data
	}

	return withPrivilegeSet(data, "grant_option_privileges", options)
}

// withPrivilegeSet copies an object with key set to the sorted values.
func withPrivilegeSet(data types.Object, key string, privileges []string) types.Object {
	sort.Strings(privileges)

	values := make([]attr.Value, 0, len(privileges))
	for _, privilege := range privileges {
		values = append(values, types.StringValue(privilege))
	}

	attributes := data.Attributes()
	attributes[key] = types.SetValueMust(types.StringType, values)

	return types.ObjectValueMust(data.AttributeTypes(context.Background()), attributes)
}

// grantOptionPrivileges returns the sorted grant option set, or nil for types without grant options.
func grantOptionPrivileges(data types.Object) []string {
	value, ok := data.Attributes()["grant_option_privileges"].(types.Set)
	if !ok {
		return nil
	}

	return knownStrings(value)
}

// providerSourceAddress ends every registry address of this provider, whatever host serves it.
const providerSourceAddress = "netcheck-de/redshift"

// MoveState transfers state recorded under one of the contract's previous type names of this provider, so a moved
// block renames the resource without reimporting it. Those types were retired before the attributes were renamed, so
// their state always needs the version 0 upgrade too.
func (r *privilegeResource) MoveState(context.Context) []resource.StateMover {
	if len(r.previousNames) == 0 {
		return nil
	}

	return []resource.StateMover{{
		StateMover: func(ctx context.Context, req resource.MoveStateRequest, resp *resource.MoveStateResponse) {
			if !strings.HasSuffix(req.SourceProviderAddress, providerSourceAddress) ||
				!slices.Contains(r.previousNames, strings.TrimPrefix(req.SourceTypeName, "redshift_")) {
				// Leaving the target state unset lets Terraform report that no mover accepts the source.
				return
			}

			value, err := convertState(req.SourceRawState, resp.TargetState.Schema.Type().TerraformType(ctx), renamedAttributes, r.upgrade)
			if err != nil {
				resp.Diagnostics.AddError("Move resource state", err.Error())
				return
			}

			resp.TargetState.Raw = value
		},
	}}
}

// UpgradeState upgrades version 0 state with the contract's own names and value conversion.
func (r *privilegeResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	if r.renamed == nil {
		return stateUpgraders(renamedAttributes, r.upgrade)
	}

	return stateUpgraders(r.renamed, r.upgrade)
}

// Metadata identifies the concrete permission resource selected by its SQL contract.
func (r *privilegeResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_" + r.name
}

// Schema exposes this grant's identity fields and authoritative privilege set.
func (r *privilegeResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	description := "Owns the exact explicit privilege set for one permission tuple. Empty privileges revoke the owned grants."

	attributes := r.attributes
	if r.grantOptions {
		description += " `grant_option_privileges` owns which of them a user grantee holds `WITH GRANT OPTION`."
		attributes = maps.Clone(attributes)
		attributes["grant_option_privileges"] = grantOptionAttribute()
	}

	resp.Schema = schema.Schema{Version: stateVersion, MarkdownDescription: description, Attributes: maps.Clone(attributes)}
	foldNames(&resp.Schema, r.folded...)
}

// grantOptionAttribute defines the grant option subset. It defaults to none, so options granted outside Terraform
// are revoked instead of silently kept.
func grantOptionAttribute() schema.SetAttribute {
	return schema.SetAttribute{
		Optional: true, Computed: true, ElementType: types.StringType,
		Validators:          []validator.Set{setvalidator.NoNullValues()},
		Default:             setdefault.StaticValue(types.SetValueMust(types.StringType, nil)),
		MarkdownDescription: "Subset of `privileges` that the grantee also holds `WITH GRANT OPTION`, so it can grant them to others. Only a `USER` grantee can hold grant options. Defaults to none. Removing a privilege from this set keeps the privilege and revokes only its grant option; Redshift rejects that while the grantee's own grants depend on it, because the provider never cascades.",
	}
}

// target prepares the tuple and applies the recipient override.
func (r *privilegeResource) target(data types.Object) (privilegeTarget, error) {
	target, err := r.prepare(data)
	if err != nil || r.recipient == nil {
		return target, err
	}

	grantee, err := r.recipient(data)
	if err != nil {
		return privilegeTarget{}, err
	}

	target.grant.grantee = grantee

	return target, nil
}

// optionGrantee reports whether the tuple's recipient can hold grant options; Redshift grants them only to users.
func (r *privilegeResource) optionGrantee(data types.Object) bool {
	if r.recipient != nil {
		return false
	}

	if r.optionRecipient != nil {
		return r.optionRecipient(data)
	}

	return objectString(data, "grantee_type") == "USER"
}

// read verifies parents, normalizes explicit privileges, and rejects unmanaged grant options.
func (r *privilegeResource) read(ctx context.Context, data *types.Object) (privilegeTarget, bool, error) {
	return r.readPrivileges(ctx, data, true)
}

// readPrivileges normalizes catalog permissions; managed reads additionally reject unsafe mutation cases.
func (r *privilegeResource) readPrivileges(ctx context.Context, data *types.Object, managed bool) (privilegeTarget, bool, error) {
	target, err := r.target(*data)
	if err != nil {
		return target, false, err
	}

	if target.completeCatalog {
		rows, err := r.selectRows(ctx, r.database.ValueString(), grantCatalogVisibilityQuery())
		if err != nil {
			return target, false, err
		}

		if len(rows) != 1 || (rows[0]["usesuper"] != "true" && rows[0]["usesuper"] != "t") {
			return target, false, fmt.Errorf("shared routine grants and snapshots require a SQL superuser to verify complete catalog visibility; refusing to infer object absence or independent name ownership from filtered metadata")
		}
	}

	for _, check := range target.checks {
		if check.sql == "" {
			continue
		}

		database := r.database.ValueString()
		if check.local {
			database = r.targetDatabase(target)
		}

		rows, err := r.queryDatabase(ctx, database, check.sql, check.parameters)
		if err != nil || len(rows) == 0 {
			return target, false, err
		}
	}

	rows, found, err := r.privilegeRows(ctx, target)
	if err != nil {
		return target, false, err
	}

	if !found {
		return target, false, nil
	}

	var fold privilegeFold

	for _, row := range rows {
		if target.filter != nil && !target.filter(row) {
			continue
		}

		name, option := fold.add(row)
		if managed && option && !r.grantOptions {
			return target, false, fmt.Errorf("grant options are not managed; remove them explicitly before importing")
		}

		if managed && !privilegeAllowed(target.allowed, name) {
			return target, false, fmt.Errorf("unsupported catalog privilege %q", name)
		}
	}

	*data = withGrantOptions(withPrivileges(*data, fold.names(false)), fold.names(true))

	return target, true, nil
}

// privilegeFold collects the privileges and grant options of one tuple from its catalog rows.
type privilegeFold struct {
	// privileges records each normalized privilege the rows report.
	privileges map[string]bool
	// options records the privileges at least one row reports with the grant option.
	options map[string]bool
}

// add records one catalog row and returns its normalized privilege and whether the row carries the grant option.
// Another grantor's plain grant can report the same privilege, so one row with the option is enough.
func (f *privilegeFold) add(row sqlclient.Row) (string, bool) {
	if f.privileges == nil {
		f.privileges, f.options = map[string]bool{}, map[string]bool{}
	}

	name, option := normalizePrivilege(row["privilege_type"]), catalogTrue(row["admin_option"])
	f.privileges[name] = true
	f.options[name] = f.options[name] || option

	return name, option
}

// names returns the sorted privileges, or only those held with the grant option.
func (f *privilegeFold) names(options bool) []string {
	names := []string{}

	for name := range f.privileges {
		if !options || f.options[name] {
			names = append(names, name)
		}
	}

	sort.Strings(names)

	return names
}

// privilegeSet returns the folded privileges as a Terraform set.
func (f *privilegeFold) privilegeSet() types.Set {
	return types.SetValueMust(types.StringType, grantStringValues(f.names(false)))
}

// optionSet returns the privileges held with the grant option as a Terraform set.
func (f *privilegeFold) optionSet() types.Set {
	return types.SetValueMust(types.StringType, grantStringValues(f.names(true)))
}

// catalogTrue reports a catalog boolean, which the Data API renders as true and the direct transport as t.
func catalogTrue(value string) bool {
	return value == "true" || value == "t"
}

// privilegeGroup is one listed permission tuple: its key, the first catalog row reporting it, and its privileges.
type privilegeGroup struct {
	// key identifies the tuple and orders the listing.
	key []string
	// row is the first row of the tuple, which carries its identity columns.
	row sqlclient.Row
	// fold collects the tuple's privileges and grant options.
	fold privilegeFold
}

// groupPrivilegeRows folds catalog rows into one group per tuple key, ordered by key, so a listing reports each
// tuple once with the privilege sets its lookup reads. Rows whose key is nil are skipped.
func groupPrivilegeRows(rows []sqlclient.Row, key func(sqlclient.Row) []string) []*privilegeGroup {
	groups := map[string]*privilegeGroup{}

	var ordered []*privilegeGroup

	for _, row := range rows {
		fields := key(row)
		if fields == nil {
			continue
		}

		id := strings.Join(fields, "\x00")

		group, ok := groups[id]
		if !ok {
			group = &privilegeGroup{key: fields, row: row}
			groups[id] = group
			ordered = append(ordered, group)
		}

		group.fold.add(row)
	}

	slices.SortFunc(ordered, func(a, b *privilegeGroup) int { return slices.Compare(a.key, b.key) })

	return ordered
}

// targetDatabase selects the tuple's database for privilege reads and mutations, defaulting to the admin database.
func (r *privilegeResource) targetDatabase(target privilegeTarget) string {
	if target.database != "" {
		return target.database
	}

	return r.database.ValueString()
}

// normalizePrivilege maps catalog privilege abbreviations to the names accepted in configuration.
func normalizePrivilege(name string) string {
	switch name {
	case "EXFUNC":
		return "EXTERNAL FUNCTION"
	case "TEMP":
		return "TEMPORARY"
	default:
		return name
	}
}

// validate checks the tuple and desired privileges without issuing SQL.
func (r *privilegeResource) validate(data types.Object) error {
	if r.destroyPrivileges != nil {
		if _, err := r.destroyPrivileges(data); err != nil {
			return err
		}
	}

	target, err := r.target(data)
	if err != nil {
		return err
	}

	for _, value := range data.Attributes()["privileges"].(types.Set).Elements() {
		if !privilegeAllowed(target.allowed, value.(types.String).ValueString()) {
			return fmt.Errorf("unsupported privilege %q", value.(types.String).ValueString())
		}
	}

	options := grantOptionPrivileges(data)
	if len(options) != 0 && !r.optionGrantee(data) {
		return fmt.Errorf("grant_option_privileges requires a user recipient; Redshift grants options only to users")
	}

	privileges := knownStrings(data.Attributes()["privileges"].(types.Set))
	for _, option := range options {
		if !slices.Contains(privileges, option) {
			return fmt.Errorf("grant option privilege %q is not in privileges", option)
		}
	}

	return nil
}

// reconcile applies privilege-set differences and verifies catalog convergence.
func (r *privilegeResource) reconcile(ctx context.Context, data types.Object) error {
	if err := r.validate(data); err != nil {
		return err
	}

	actual := data

	target, found, err := r.read(ctx, &actual)
	if err != nil {
		return err
	}

	if !found {
		return fmt.Errorf("target object or identity does not exist")
	}

	return r.reconcilePrivileges(ctx, data, actual, target)
}

// snapshotRounds bounds how often a scope-wide grant repeats its idempotent statements to cover objects that
// parallel resources create in the schema between its write and its verification.
const snapshotRounds = 3

// reconcilePrivileges reuses an observed tuple, so Delete does not repeat parent and privilege discovery.
func (r *privilegeResource) reconcilePrivileges(ctx context.Context, data, actual types.Object, target privilegeTarget) error {
	desired := data.Attributes()["privileges"].(types.Set)

	desiredOptions := grantOptionPrivileges(data)
	for round := 1; ; round++ {
		statements, err := reconcileStatements(data, actual, target)
		if err != nil {
			return err
		}

		if target.mutationGuard != nil && (len(knownStrings(desired)) != 0 || len(statements) != 0) {
			guard := target.mutationGuard

			rows, err := r.queryDatabase(ctx, r.targetDatabase(target), guard.sql, guard.parameters)
			if err != nil {
				return err
			}

			if len(rows) != 0 {
				return fmt.Errorf("unsafe privilege overlap: %s", target.mutationConflict)
			}
		}

		if err := r.exec(ctx, r.targetDatabase(target), statements...); err != nil {
			return err
		}

		observed, found, err := r.read(ctx, &actual)
		switch {
		case err != nil:
			return err
		case !found && len(knownStrings(desired)) == 0:
			// The object or its last member was dropped in parallel, which leaves nothing holding the privileges.
			return nil
		case found && actual.Attributes()["privileges"].Equal(desired) && slices.Equal(grantOptionPrivileges(actual), desiredOptions):
			return nil
		case !found || !target.scopeWide || round == snapshotRounds:
			return fmt.Errorf("privileges did not converge")
		}

		target = observed
	}
}

// reconcileStatements renders the GRANT and REVOKE statements that move the observed tuple to the desired one.
func reconcileStatements(data, actual types.Object, target privilegeTarget) ([]string, error) {
	desiredPrivileges := knownStrings(data.Attributes()["privileges"].(types.Set))
	current := actual.Attributes()["privileges"].(types.Set)
	desiredOptions := grantOptionPrivileges(data)
	currentOptions := grantOptionPrivileges(actual)

	if target.snapshot != nil {
		for _, option := range target.snapshot.optionUnion {
			if !slices.Contains(desiredOptions, option) && !slices.Contains(currentOptions, option) {
				currentOptions = append(currentOptions, option)
			}
		}

		sort.Strings(currentOptions)
	}

	if target.implicitOptions {
		for _, privilege := range desiredPrivileges {
			if !slices.Contains(desiredOptions, privilege) && !slices.Contains(currentOptions, privilege) {
				currentOptions = append(currentOptions, privilege)
			}
		}

		sort.Strings(currentOptions)
	}

	held := knownStrings(current)
	for _, privilege := range target.implicit {
		// REVOKE of a privilege the grantee does not hold changes nothing, so revoking an unseen default is safe.
		if !slices.Contains(held, privilege) && !slices.Contains(desiredPrivileges, privilege) {
			held = append(held, privilege)
		}
	}

	grants := []grantSpec{target.grant}
	if target.snapshot != nil && target.snapshot.grant != nil {
		grants = target.snapshot.mutations
	}

	var statements []string

	for _, grant := range grants {
		changes, err := privilegeOptionStatements(grant, target.allowed,
			privilegeSets{privileges: held, options: currentOptions},
			privilegeSets{privileges: desiredPrivileges, options: desiredOptions})
		if err != nil {
			return nil, err
		}

		statements = append(statements, changes...)
	}

	return statements, nil
}

// Create records tuple ownership before applying idempotent privilege mutations.
func (r *privilegeResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}
	// Invalid tuples must fail before ownership is recorded, or Read and Delete could never succeed.
	if err := r.validate(data); err != nil {
		resp.Diagnostics.AddError("Create "+r.name, err.Error())
		return
	}

	fields := map[string]string{}
	for _, field := range r.fields {
		if value := identityText(data, field); value != "" {
			fields[field] = value
		}
	}

	if r.canonical != nil {
		r.canonical(fields)
	}

	attributes := data.Attributes()
	attributes["id"] = identity(fields)
	data = types.ObjectValueMust(data.AttributeTypes(ctx), attributes)
	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)

	if err := r.reconcile(ctx, data); err != nil {
		resp.Diagnostics.AddError("Create "+r.name, err.Error())
	}
}

// ValidateConfig checks each tuple constraint once its dependencies are known.
func (r *privilegeResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data types.Object
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	if err := r.validateConfig(data); err != nil {
		resp.Diagnostics.AddError("Invalid "+r.name, err.Error())
	}
}

// Read refreshes explicit privileges or removes a tuple whose parents are missing.
func (r *privilegeResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data types.Object
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, found, err := r.read(ctx, &data)
	if err != nil {
		resp.Diagnostics.AddError("Read "+r.name, err.Error())
		return
	}

	if !found {
		resp.State.RemoveResource(ctx)
		return
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
}

// Update reconciles privileges within the existing permission identity. A plan that keeps both privilege sets only
// respells the identity, so it runs no SQL: reconciling a snapshot would also revoke grants on some of its objects.
func (r *privilegeResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, prior types.Object
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)

	if resp.Diagnostics.HasError() {
		return
	}

	unchanged := data.Attributes()["privileges"].Equal(prior.Attributes()["privileges"]) && slices.Equal(grantOptionPrivileges(data), grantOptionPrivileges(prior))
	if !unchanged {
		if err := r.reconcile(ctx, data); err != nil {
			resp.Diagnostics.AddError("Update "+r.name, err.Error())
			return
		}
	}

	resp.Diagnostics.Append(resp.State.Set(ctx, data)...)
}

// Delete revokes the tuple or restores its opted-in built-in default, leaving other tuples intact.
func (r *privilegeResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data types.Object
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	target, found, err := r.read(ctx, &data)
	if err != nil {
		resp.Diagnostics.AddError("Read "+r.name, err.Error())
		return
	}

	if !found {
		return
	}

	var desired []string
	if r.destroyPrivileges != nil {
		desired, err = r.destroyPrivileges(data)
		if err != nil {
			resp.Diagnostics.AddError("Delete "+r.name, err.Error())
			return
		}
	}

	planned := withGrantOptions(withPrivileges(data, desired), nil)
	if err := r.validate(planned); err != nil {
		resp.Diagnostics.AddError("Delete "+r.name, err.Error())
		return
	}

	if err := r.reconcilePrivileges(ctx, planned, data, target); err != nil {
		resp.Diagnostics.AddError("Delete "+r.name, err.Error())
	}
}

// ImportState restores required and optional permission identity fields from JSON.
func (r *privilegeResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	contract := importContract{canonical: r.canonical}

	for _, field := range r.fields {
		if r.attributes[field].IsOptional() {
			contract.optional = append(contract.optional, field)
		} else {
			contract.required = append(contract.required, field)
		}
	}

	values := importFields(ctx, req, resp, contract)

	if resp.Diagnostics.HasError() {
		return
	}

	for _, field := range r.fields {
		if !r.attributes[field].IsOptional() || values[field] == "" {
			continue
		}

		var value any = values[field]
		if _, ok := r.attributes[field].(schema.ListAttribute); ok {
			value = objectGrantArgumentTypes(values[field])
		}

		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(field), value)...)
	}
}

// privilegeAttributes supplies the shared ID and authoritative privilege-set attributes.
func privilegeAttributes() map[string]schema.Attribute {
	return map[string]schema.Attribute{
		"id":         idAttribute(),
		"privileges": schema.SetAttribute{Required: true, ElementType: types.StringType, Validators: []validator.Set{setvalidator.NoNullValues()}, MarkdownDescription: "Exact explicit privilege set. An empty set revokes owned privileges."},
	}
}

// granteeAttributes adds explicit SQL identity name and type attributes.
func granteeAttributes(attributes map[string]schema.Attribute) {
	attributes["grantee"] = privilegeString("Receiving identity name; use public for PUBLIC.", false)
	attributes["grantee_type"] = privilegeString("ROLE, USER, GROUP, or PUBLIC.", false, "ROLE", "USER", "GROUP", "PUBLIC")
}
