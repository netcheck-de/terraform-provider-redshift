package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework-validators/stringvalidator"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/booldefault"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/boolplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

// datashareGrantResource manages SQL usage of an outbound share.
type datashareGrantResource struct {
	// resourceClient provides SQL execution and warehouse ownership checks.
	resourceClient
}

// datashareGrantModel is the Terraform state for a share/consumer grant.
type datashareGrantModel struct {
	// ID records producer database/share/consumer identity.
	ID types.String `tfsdk:"id"`
	// Database owns the producer share.
	Database types.String `tfsdk:"database"`
	// Datashare is the share whose usage is granted.
	Datashare types.String `tfsdk:"datashare"`
	// ConsumerAccount identifies the consumer AWS account.
	ConsumerAccount types.String `tfsdk:"consumer_account"`
	// ConsumerNamespace identifies the consumer Redshift namespace UUID.
	ConsumerNamespace types.String `tfsdk:"consumer_namespace"`
	// ViaDataCatalog grants an account usage VIA DATA CATALOG, the Lake Formation consumer form.
	ViaDataCatalog types.Bool `tfsdk:"via_data_catalog"`
}

// datashareAccountPattern validates AWS account identifiers.
var datashareAccountPattern = regexp.MustCompile(`^[0-9]{12}$`)

// datashareNamespacePattern validates Redshift namespace UUIDs.
var datashareNamespacePattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// datashareNamespaceARNPattern matches the namespace ARNs of a provisioned cluster and of Redshift Serverless.
var datashareNamespaceARNPattern = regexp.MustCompile(`^arn:[^:]+:redshift(-serverless)?:[^:]*:[0-9]{12}:namespace[:/]([^:/]+)$`)

// datashareNamespaceID returns the namespace UUID of a configured UUID or namespace ARN.
func datashareNamespaceID(configured string) string {
	if match := datashareNamespaceARNPattern.FindStringSubmatch(configured); match != nil {
		return match[2]
	}

	return configured
}

// datashareNamespaceValidator accepts a namespace UUID or ARN.
type datashareNamespaceValidator struct{}

// Description explains the accepted forms.
func (datashareNamespaceValidator) Description(context.Context) string {
	return "must be a namespace UUID or a namespace ARN"
}

// MarkdownDescription explains the accepted forms.
func (v datashareNamespaceValidator) MarkdownDescription(ctx context.Context) string {
	return v.Description(ctx)
}

// ValidateString rejects any other value during planning.
func (v datashareNamespaceValidator) ValidateString(ctx context.Context, req validator.StringRequest, resp *validator.StringResponse) {
	if req.ConfigValue.IsNull() || req.ConfigValue.IsUnknown() || datashareNamespacePattern.MatchString(datashareNamespaceID(req.ConfigValue.ValueString())) {
		return
	}

	resp.Diagnostics.AddAttributeError(req.Path, "Invalid consumer namespace", "consumer_namespace "+v.Description(ctx)+".")
}

// datashareNamespaceChanged replaces the grant unless both values name the same namespace.
func datashareNamespaceChanged(_ context.Context, req planmodifier.StringRequest, resp *stringplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = req.PlanValue.IsUnknown() || req.StateValue.IsNull() != req.PlanValue.IsNull() ||
		!strings.EqualFold(datashareNamespaceID(req.StateValue.ValueString()), datashareNamespaceID(req.PlanValue.ValueString()))
}

// Consumer kinds as they appear in GRANT USAGE ON DATASHARE … TO ACCOUNT | NAMESPACE.
const (
	datashareGrantAccount   sqlclient.Keyword = "ACCOUNT"
	datashareGrantNamespace sqlclient.Keyword = "NAMESPACE"
)

// consumer validates the resolved selector and returns its SQL type, identity key, and value.
func (data datashareGrantModel) consumer() (sqlclient.Keyword, string, string, error) {
	if data.ConsumerAccount.IsUnknown() || data.ConsumerNamespace.IsUnknown() || data.ViaDataCatalog.IsUnknown() {
		return "", "", "", fmt.Errorf("consumer identity must be known before executing SQL")
	}

	account, namespace := data.ConsumerAccount.ValueString(), datashareNamespaceID(data.ConsumerNamespace.ValueString())
	if data.ConsumerAccount.IsNull() == data.ConsumerNamespace.IsNull() {
		return "", "", "", fmt.Errorf("specify exactly one of consumer_account and consumer_namespace")
	}

	if account != "" {
		if !datashareAccountPattern.MatchString(account) {
			return "", "", "", fmt.Errorf("consumer_account must contain exactly 12 digits")
		}

		return datashareGrantAccount, "consumer_account", account, nil
	}
	// r_GRANT documents VIA DATA CATALOG only after ACCOUNT, because a Lake Formation consumer is an account.
	if data.ViaDataCatalog.ValueBool() {
		return "", "", "", fmt.Errorf("via_data_catalog requires consumer_account")
	}

	if !datashareNamespacePattern.MatchString(namespace) {
		return "", "", "", fmt.Errorf("consumer_namespace must be a namespace UUID or ARN")
	}

	return datashareGrantNamespace, "consumer_namespace", namespace, nil
}

var _ = registerResource(newDatashareGrantResource)

// newDatashareGrantResource constructs a SQL consumer share grant handler.
func newDatashareGrantResource() resource.Resource { return &datashareGrantResource{} }

// Metadata identifies the datashare grant resource to Terraform.
func (r *datashareGrantResource) Metadata(_ context.Context, req resource.MetadataRequest, resp *resource.MetadataResponse) {
	resp.TypeName = req.ProviderTypeName + "_datashare_grant"
}

// Schema defines share identity and exactly one receiving account or namespace.
func (r *datashareGrantResource) Schema(_ context.Context, _ resource.SchemaRequest, resp *resource.SchemaResponse) {
	resp.Schema = schema.Schema{
		Version:             stateVersion,
		MarkdownDescription: "Grants producer-side datashare USAGE to one consumer AWS account or Redshift namespace.",
		Attributes: map[string]schema.Attribute{
			"id":                 idAttribute(),
			"database":           schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "Local producer database owning the datashare."},
			"datashare":          schema.StringAttribute{Required: true, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "Datashare name."},
			"consumer_account":   schema.StringAttribute{Optional: true, Validators: []validator.String{stringvalidator.ExactlyOneOf(path.MatchRoot("consumer_namespace")), stringvalidator.RegexMatches(datashareAccountPattern, "must contain exactly 12 digits")}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplace()}, MarkdownDescription: "12-digit consumer AWS account ID. Specify exactly one of `consumer_account` and `consumer_namespace`."},
			"consumer_namespace": schema.StringAttribute{Optional: true, Validators: []validator.String{datashareNamespaceValidator{}}, PlanModifiers: []planmodifier.String{stringplanmodifier.RequiresReplaceIf(datashareNamespaceChanged, "Changing the namespace replaces the grant.", "Changing the namespace replaces the grant.")}, MarkdownDescription: "Consumer Redshift namespace UUID or ARN, such as `aws_redshift_cluster.example.cluster_namespace_arn`. Specify exactly one of `consumer_account` and `consumer_namespace`."},
			"via_data_catalog": schema.BoolAttribute{
				// Computed with a false default, so an omitted value, an explicit false, and an imported plain grant
				// all record the same state.
				Optional: true, Computed: true, Default: booldefault.StaticBool(false),
				PlanModifiers:       []planmodifier.Bool{boolplanmodifier.RequiresReplaceIf(datashareGrantFormChanged, datashareGrantFormChange, datashareGrantFormChange)},
				MarkdownDescription: "Grants usage `VIA DATA CATALOG`, to a Lake Formation account instead of an account that owns a cluster; requires `consumer_account`. Defaults to `false`, the plain account form. `SVV_DATASHARE_CONSUMERS` reports both forms alike, so refresh cannot detect a grant re-created in the other form.",
			},
		},
	}
	foldNames(&resp.Schema, "database", "datashare")
}

// datashareGrantFormChange explains the conditional replacement of via_data_catalog.
const datashareGrantFormChange = "Switching between the plain and the VIA DATA CATALOG account form revokes and grants again."

// datashareGrantFormChanged replaces the grant when the effective form changes, so state recorded as null before
// the default existed keeps the grant. An unknown plan value replaces too: the form it resolves to is decided only
// at apply, and Update cannot switch forms because the catalog reports both alike.
func datashareGrantFormChanged(_ context.Context, req planmodifier.BoolRequest, resp *boolplanmodifier.RequiresReplaceIfFuncResponse) {
	resp.RequiresReplace = req.PlanValue.IsUnknown() || req.StateValue.ValueBool() != req.PlanValue.ValueBool()
}

// ValidateConfig reports invalid consumer selectors during planning, once they are known.
func (r *datashareGrantResource) ValidateConfig(ctx context.Context, req resource.ValidateConfigRequest, resp *resource.ValidateConfigResponse) {
	var data datashareGrantModel
	resp.Diagnostics.Append(req.Config.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() || !req.Config.Raw.IsFullyKnown() {
		return
	}

	if _, _, _, err := data.consumer(); err != nil {
		resp.Diagnostics.AddError("Invalid datashare consumer", err.Error())
	}
}

// identityFields returns the JSON identity keys; the Data Catalog form is recorded only when set, so plain
// account and namespace identities keep their format.
func (data datashareGrantModel) identityFields(field, value string) map[string]string {
	fields := map[string]string{"database": data.Database.ValueString(), "datashare": data.Datashare.ValueString(), field: value}
	if data.ViaDataCatalog.ValueBool() {
		fields["via_data_catalog"] = "true"
	}

	return fields
}

// read checks explicitly scoped consumer share usage in the producer catalog.
func (r *datashareGrantResource) read(ctx context.Context, data datashareGrantModel) (bool, error) {
	query, err := readDatashareGrantQuery(data)
	if err != nil {
		return false, err
	}

	if exists, err := r.localDatabaseExists(ctx, data.Database.ValueString()); err != nil || !exists {
		return false, err
	}

	rows, err := r.selectRows(ctx, data.Database.ValueString(), query)

	return len(rows) > 0, err
}

// Create grants consumer usage; AWS authorization and association remain separate.
func (r *datashareGrantResource) Create(ctx context.Context, req resource.CreateRequest, resp *resource.CreateResponse) {
	var data datashareGrantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	_, field, value, err := data.consumer()
	if err != nil {
		resp.Diagnostics.AddError("Invalid datashare consumer", err.Error())
		return
	}

	sql, err := createDatashareGrantStatement(data)
	if err != nil {
		resp.Diagnostics.AddError("Invalid datashare consumer", err.Error())
		return
	}

	if err := r.exec(ctx, data.Database.ValueString(), sql); err != nil {
		resp.Diagnostics.AddError("Grant datashare usage", err.Error())
		return
	}

	data.ID = identity(data.identityFields(field, value))
	resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)

	found, err := r.read(ctx, data)
	if err != nil {
		resp.Diagnostics.AddError("Verify datashare grant", err.Error())
	} else if !found {
		resp.Diagnostics.AddError("Verify datashare grant", "The consumer grant is absent after creation.")
	}
}

// Read refreshes consumer usage and removes missing grants from state.
func (r *datashareGrantResource) Read(ctx context.Context, req resource.ReadRequest, resp *resource.ReadResponse) {
	var data datashareGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	found, err := r.read(ctx, data)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Read datashare grant", err.Error())
	case !found:
		resp.State.RemoveResource(ctx)
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

// Update verifies the immutable share/consumer grant remains present.
func (r *datashareGrantResource) Update(ctx context.Context, req resource.UpdateRequest, resp *resource.UpdateResponse) {
	var data, prior datashareGrantModel
	resp.Diagnostics.Append(req.Plan.Get(ctx, &data)...)
	resp.Diagnostics.Append(req.State.Get(ctx, &prior)...)

	if resp.Diagnostics.HasError() {
		return
	}
	// The catalog cannot tell the account forms apart, so recording a switch here would claim a grant that does not
	// exist; planning replaces the grant instead, and this guards against a plan that did not.
	if data.ViaDataCatalog.ValueBool() != prior.ViaDataCatalog.ValueBool() {
		resp.Diagnostics.AddError("Update datashare grant", "Switching via_data_catalog requires replacing the grant.")
		return
	}

	found, err := r.read(ctx, data)
	switch {
	case err != nil:
		resp.Diagnostics.AddError("Read datashare grant", err.Error())
	case !found:
		resp.Diagnostics.AddError("Update datashare grant", "The consumer grant disappeared; refresh the plan.")
	default:
		resp.Diagnostics.Append(resp.State.Set(ctx, &data)...)
	}
}

// Delete revokes only this consumer's SQL share usage and verifies removal.
func (r *datashareGrantResource) Delete(ctx context.Context, req resource.DeleteRequest, resp *resource.DeleteResponse) {
	var data datashareGrantModel
	resp.Diagnostics.Append(req.State.Get(ctx, &data)...)

	if resp.Diagnostics.HasError() {
		return
	}

	found, err := r.read(ctx, data)
	if err == nil && found {
		var sql string

		sql, err = dropDatashareGrantStatement(data)
		if err == nil {
			err = r.exec(ctx, data.Database.ValueString(), sql)
		}

		if err == nil {
			found, err = r.read(ctx, data)
			if err == nil && found {
				resp.Diagnostics.AddError("Revoke datashare usage", "The consumer grant remains after revoking.")
			}
		}
	}

	if err != nil {
		resp.Diagnostics.AddError("Revoke datashare usage", err.Error())
	}
}

// ImportState restores producer database/share/consumer ownership.
func (r *datashareGrantResource) ImportState(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse) {
	var values map[string]string
	if err := json.Unmarshal([]byte(req.ID), &values); err != nil {
		resp.Diagnostics.AddError("Invalid import identity", err.Error())
		return
	}

	data := datashareGrantModel{ConsumerAccount: types.StringNull(), ConsumerNamespace: types.StringNull(), ViaDataCatalog: types.BoolValue(false)}
	if value, ok := values["consumer_account"]; ok {
		data.ConsumerAccount = types.StringValue(value)
	}

	if value, ok := values["consumer_namespace"]; ok {
		data.ConsumerNamespace = types.StringValue(value)
	}

	if value, ok := values["via_data_catalog"]; ok {
		if value != "true" {
			resp.Diagnostics.AddError("Invalid import identity", `via_data_catalog must be "true" when present.`)
			return
		}

		data.ViaDataCatalog = types.BoolValue(true)
	}

	_, field, consumer, err := data.consumer()
	if err != nil {
		resp.Diagnostics.AddError("Invalid import identity", err.Error())
		return
	}

	importFields(ctx, req, resp, importContract{
		required: []string{"database", "datashare", field}, optional: []string{"via_data_catalog"},
		canonical: func(fields map[string]string) { fields[field] = consumer },
	})

	if !resp.Diagnostics.HasError() {
		// The identity omits the flag for the plain form, which the default records as false.
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("via_data_catalog"), data.ViaDataCatalog)...)
	}
}

// datashareGrantRenamed maps the attributes and ID keys that version 0.8 retired.
var datashareGrantRenamed = map[string]string{"account_id": "consumer_account", "namespace_id": "consumer_namespace"}

// UpgradeState renames the attributes and ID keys of state written before version 0.8.
func (r *datashareGrantResource) UpgradeState(context.Context) map[int64]resource.StateUpgrader {
	return stateUpgraders(datashareGrantRenamed, nil)
}
