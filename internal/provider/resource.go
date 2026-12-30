package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/stringplanmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
)

// resourceClient supplies transport-neutral execution to SQL resources.
type resourceClient struct {
	// client executes statements within its configured warehouse.
	client sqlclient.Client
	// warehouse validates the connection configuration before SQL execution.
	warehouse warehouseBinding
	// database is the default administration database; resources may select another local database.
	database types.String
	// datashareARN performs read-only AWS discovery when a lookup needs a complete producer ARN.
	datashareARN func(context.Context, shareSource) (string, error)
	// region returns the warehouse's AWS Region, or "" when unknown; ARNs of its own objects need it.
	region func(context.Context) string
}

// Configure receives the shared SQL client and configured connection selectors.
func (r *resourceClient) Configure(_ context.Context, req resource.ConfigureRequest, resp *resource.ConfigureResponse) {
	if req.ProviderData == nil {
		return
	}

	data, ok := req.ProviderData.(providerData)
	if !ok {
		resp.Diagnostics.AddError("Unexpected provider client", fmt.Sprintf("Expected provider connection data, got %T.", req.ProviderData))
		return
	}

	r.client, r.warehouse, r.database = data.client, data.warehouse, data.database
	r.datashareARN, r.region = data.datashareARN, data.region
}

// idAttribute defines a computed import identity retained across unknown plans.
func idAttribute() schema.StringAttribute {
	return schema.StringAttribute{
		Computed: true, MarkdownDescription: "JSON import identity within the configured warehouse; independent of connection method and Data API execution history.",
		PlanModifiers: []planmodifier.String{stringplanmodifier.UseStateForUnknown()},
	}
}

// connection selects a database only after the provider connection selectors are known.
func (r *resourceClient) connection(database string) (sqlclient.Connection, error) {
	if r.warehouse.value.IsUnknown() || r.warehouse.value.IsNull() || r.warehouse.value.ValueString() == "" || database == "" {
		return sqlclient.Connection{}, fmt.Errorf("provider %s and database must be known before executing SQL", r.warehouse.field)
	}

	return sqlclient.Connection{Database: database}, nil
}

// query executes SQL in the configured local administration database.
func (r *resourceClient) query(ctx context.Context, sql string, parameters map[string]string) ([]sqlclient.Row, error) {
	return r.queryDatabase(ctx, r.database.ValueString(), sql, parameters)
}

// queryDatabase executes SQL against an explicitly selected database in this warehouse.
func (r *resourceClient) queryDatabase(ctx context.Context, database, sql string, parameters map[string]string) ([]sqlclient.Row, error) {
	target, err := r.connection(database)
	if err != nil {
		return nil, err
	}

	return r.client.Query(ctx, target, sql, parameters)
}

// exec runs DDL statements in order without parameters. It stops at the first failure because later
// statements assume the earlier ones applied.
func (r *resourceClient) exec(ctx context.Context, database string, statements ...string) error {
	for _, statement := range statements {
		if _, err := r.queryDatabase(ctx, database, statement, nil); err != nil {
			return err
		}
	}

	return nil
}

// selectRows runs a catalog query in database after Build has checked its placeholders against its parameters.
func (r *resourceClient) selectRows(ctx context.Context, database string, query sqlclient.Query) ([]sqlclient.Row, error) {
	sql, parameters, err := query.Build()
	if err != nil {
		return nil, err
	}

	return r.queryDatabase(ctx, database, sql, parameters)
}

// localDatabaseExists distinguishes a dropped target database from query failures, so refresh can drop orphaned state.
func (r *resourceClient) localDatabaseExists(ctx context.Context, database string) (bool, error) {
	if database == r.database.ValueString() {
		return true, nil
	}

	rows, err := r.selectRows(ctx, r.database.ValueString(), localDatabaseQuery(database))

	return len(rows) > 0, err
}

// identity encodes the object's complete provider-relative tuple without adding connection context.
func identity(fields map[string]string) types.String {
	encoded, _ := json.Marshal(fields) // String maps are always JSON-serializable.

	return types.StringValue(string(encoded))
}

// warehouseIdentityFields are the connection selectors that IDs carried before version 0.5.
var warehouseIdentityFields = []string{"workgroup_name", "cluster_identifier", "endpoint"}

// importIdentity imports an object whose ID holds exactly the given fields and records them.
func importIdentity(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, fields ...string) {
	importFields(ctx, req, resp, importContract{required: fields})
}

// importContract describes the ID of a resource whose import takes more than required nonempty fields.
type importContract struct {
	// required fields must be present and nonempty; importFields records them as attributes.
	required []string
	// optional fields may be absent. The importer records them itself, because most need converting.
	optional []string
	// canonical optionally rewrites equivalent values to the ones Create records in the ID.
	canonical func(fields map[string]string)
}

// importFields records the ID as Create does, along with the required fields, and returns every field as configured. It
// rejects unknown fields, because an ignored one, such as a retired name, could select a wider object than intended.
func importFields(ctx context.Context, req resource.ImportStateRequest, resp *resource.ImportStateResponse, contract importContract) map[string]string {
	var values map[string]string
	if err := json.Unmarshal([]byte(req.ID), &values); err != nil {
		resp.Diagnostics.AddError("Invalid import identity", "Expected a JSON object of strings: "+err.Error())
		return nil
	}

	var unknown []string

	for _, field := range slices.Sorted(maps.Keys(values)) {
		if !slices.Contains(contract.required, field) && !slices.Contains(contract.optional, field) {
			unknown = append(unknown, field)
		}
	}

	if len(unknown) != 0 {
		accepted := "The identity must contain " + strings.Join(contract.required, ", ")
		if len(contract.optional) != 0 {
			accepted += " and may contain " + strings.Join(contract.optional, ", ")
		}

		resp.Diagnostics.AddError("Invalid import identity", "Unknown fields: "+strings.Join(unknown, ", ")+". "+accepted+".")

		return nil
	}

	for _, field := range contract.optional {
		// Only routine arguments have a meaningful empty value: a routine without arguments.
		if value, present := values[field]; present && value == "" && field != routineIdentityArguments {
			resp.Diagnostics.AddError("Invalid import identity", "Field "+field+" is empty; remove it instead.")
			return nil
		}
	}

	for _, field := range contract.required {
		if values[field] == "" {
			resp.Diagnostics.AddError("Invalid import identity", "Missing nonempty field "+field+".")
			return nil
		}
	}

	recorded := maps.Clone(values)
	if contract.canonical != nil {
		contract.canonical(recorded)
	}

	resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root("id"), identity(recorded))...)

	for _, field := range contract.required {
		resp.Diagnostics.Append(resp.State.SetAttribute(ctx, path.Root(field), values[field])...)
	}

	return values
}

// privateState reads provider private state, which plan modifier, import, and update requests and responses share.
type privateState interface {
	GetKey(ctx context.Context, key string) ([]byte, diag.Diagnostics)
}
