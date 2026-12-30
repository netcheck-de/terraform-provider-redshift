package provider

import (
	"context"
	"maps"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/tfsdk"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	testresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
	"github.com/netcheck-de/terraform-provider-redshift/internal/sqlclient"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestKeywordAttributes requires uppercase choices and that no top-level keyword replaces its object when only its case
// changes.
func TestKeywordAttributes(t *testing.T) {
	ctx := context.Background()
	total := 0

	for _, factory := range registeredResources() {
		var response resource.SchemaResponse
		factory().Schema(ctx, resource.SchemaRequest{}, &response)

		keywords := keywordPaths{}
		keywords.collect("", response.Schema.Attributes, response.Schema.Blocks)

		for name, choices := range keywords {
			total++

			for _, choice := range choices {
				assert.Equal(t, strings.ToUpper(choice), choice, "%s.%s", registeredResourceName(factory), name)
			}

			attribute, ok := response.Schema.Attributes[name].(schema.StringAttribute)
			if !ok {
				continue
			}

			for _, modifier := range attribute.PlanModifiers {
				state := emptyState(t, factory())
				state.Raw = tftypes.NewValue(state.Raw.Type(), tftypes.UnknownValue)
				request := planmodifier.StringRequest{
					State: state, StateValue: types.StringValue(choices[0]), PlanValue: types.StringValue(strings.ToLower(choices[0])), ConfigValue: types.StringValue(strings.ToLower(choices[0])),
				}
				request.Plan.Schema, request.Plan.Raw = state.Schema, state.Raw
				result := planmodifier.StringResponse{PlanValue: request.PlanValue}
				modifier.PlanModifyString(ctx, request, &result)
				assert.False(t, result.RequiresReplace, "%s.%s", registeredResourceName(factory), name)
			}
		}
	}

	assert.Greater(t, total, 25, "keyword attributes must be declared with keywordOneOf")
}

// TestKeywordPathsKeepSpelling canonicalizes nested keywords and restores a configured spelling only while it still
// names the same keyword.
func TestKeywordPathsKeepSpelling(t *testing.T) {
	column := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"name": tftypes.String, "encoding": tftypes.String}}
	columns := func(encodings ...any) tftypes.Value {
		values := make([]tftypes.Value, len(encodings))
		for i, encoding := range encodings {
			values[i] = tftypes.NewValue(column, map[string]tftypes.Value{"name": tftypes.NewValue(tftypes.String, "raw"), "encoding": tftypes.NewValue(tftypes.String, encoding)})
		}

		object := tftypes.Object{AttributeTypes: map[string]tftypes.Type{"column": tftypes.List{ElementType: column}}}

		return tftypes.NewValue(object, map[string]tftypes.Value{"column": tftypes.NewValue(tftypes.List{ElementType: column}, values)})
	}
	keywords := keywordPaths{"column.encoding": {"RAW", "ZSTD"}}

	configured := columns("zstd", "Raw", nil, tftypes.UnknownValue, "invalid")
	canonical := columns("ZSTD", "RAW", nil, tftypes.UnknownValue, "invalid")
	assert.True(t, keywords.canonical(configured).Equal(canonical))
	assert.True(t, keywords.restore(canonical, configured).Equal(configured))
	assert.True(t, keywords.restore(columns("RAW", "RAW", "ZSTD"), configured).Equal(columns("RAW", "Raw", "ZSTD")), "a drifted or new keyword is reported canonically")
	assert.True(t, keywords.restore(canonical, tftypes.NewValue(configured.Type(), nil)).Equal(canonical))
}

// TestContractKeywordsInAnyCase applies lowercase keywords, keeps them in state without a further plan, and records
// another spelling in place without SQL.
func TestContractKeywordsInAnyCase(t *testing.T) {
	t.Parallel()

	c := fullCatalog()
	delete(fakeState[*tableFake](c, "table").tables, "serving.events")

	upper := strings.Replace(tableConfig(tableIDColumn+tableLabelColumn, ""), "  distribution {\n    key = \"id\"", "  distribution {\n    style = \"KEY\"\n    key   = \"id\"", 1)
	lower := strings.NewReplacer(`"LZO"`, `"lzo"`, `"KEY"`, `"key"`).Replace(upper)
	require.Contains(t, lower, `"lzo"`)
	require.Contains(t, lower, `style = "key"`)

	writes := 0

	testresource.UnitTest(t, testresource.TestCase{
		ProtoV6ProviderFactories: tablePlanProviders(c),
		Steps: []testresource.TestStep{
			{Config: lower, Check: testresource.TestCheckResourceAttr("redshift_table.events", "distribution.style", "key")},
			{
				Config: upper, PreConfig: func() { writes = len(c.writes) },
				ConfigPlanChecks: testresource.ConfigPlanChecks{PreApply: []plancheck.PlanCheck{plancheck.ExpectResourceAction("redshift_table.events", plancheck.ResourceActionUpdate)}},
				Check:            testresource.TestCheckResourceAttr("redshift_table.events", "distribution.style", "KEY"),
			},
			{Config: lower, PlanOnly: true, ExpectNonEmptyPlan: true, PreConfig: func() { assert.Len(t, c.writes, writes, "respelling a keyword must run no SQL") }},
		},
	})
}

// TestRespelledKeywordsRunNoSQL records another spelling of the same values without a write, although a real update of
// both resources writes unconditionally: a snapshot grant revokes privileges only some objects hold, and an exclusive
// membership adds all objects again.
func TestRespelledKeywordsRunNoSQL(t *testing.T) {
	ctx := context.Background()

	snapshot := map[string]string{"database": "warehouse", "schema": "serving", "object_type": "ALL TABLES", "grantee_type": "USER", "grantee": "analyst"}
	grants := newObjectGrantResource().(*privilegeResource)
	respelled := map[string]string{"database_type": "local", "object_type": "all tables", "grantee_type": "user"}
	maps.Copy(respelled, map[string]string{"database": "warehouse", "schema": "serving", "grantee": "analyst"})

	membership := datashareMembershipFixture("TABLES")
	membership.ID = types.StringValue("{}")
	lowercase := membership
	lowercase.ObjectType = types.StringValue("tables")

	partial := &privilegeCatalog{values: map[string]bool{"SELECT": true}, grantee: "analyst", kind: "user", scope: "ALL TABLES"}
	shares := fullCatalog()
	shares.includeNew = false

	for name, test := range map[string]struct {
		factory        func() resource.Resource
		client         sqlclient.Client
		writes         func() []string
		prior, planned any
	}{
		"snapshot grant": {newObjectGrantResource, partial, func() []string { return partial.writes }, privilegeObject(t, grants, snapshot, "SELECT"), privilegeObject(t, grants, respelled, "SELECT")},
		"membership":     {newDatashareMembershipResource, shares, func() []string { return shares.writes }, membership, lowercase},
	} {
		t.Run(name, func(t *testing.T) {
			r := registeredWrapper(test.factory)()
			configureTestResource(t, r, test.client)

			state, diagnostics := applyOperation(t, r, "update", test.prior, test.planned, nil)
			require.False(t, diagnostics.HasError(), "%v", diagnostics)
			assert.Empty(t, test.writes())

			var objectType types.String
			require.False(t, state.GetAttribute(ctx, path.Root("object_type"), &objectType).HasError())
			assert.Equal(t, strings.ToLower(objectType.ValueString()), objectType.ValueString(), "state records the configured spelling")
		})
	}
}

// TestEveryKeywordRespellsWithoutWrites creates every object that has keywords, plans the same values in lowercase, and
// requires an update that only reads.
func TestEveryKeywordRespellsWithoutWrites(t *testing.T) {
	ctx := context.Background()
	respelled := 0

	for _, test := range lifecycleCases() {
		r, ok := registeredWrapper(test.new)().(*keywordResource)
		if !ok {
			continue
		}

		t.Run(test.name, func(t *testing.T) {
			c := test.catalog()
			if test.absent != nil {
				test.absent(c)
			}

			test.applyPrepare(c, "create")

			updating := false

			configureTestResource(t, r.Resource, queryFunc(func(ctx context.Context, target sqlclient.Connection, sql string, parameters map[string]string) ([]sqlclient.Row, error) {
				if updating {
					assert.True(t, fakeRead(sql), "a respelled keyword ran %s", sql)
				}

				return c.Query(ctx, target, sql, parameters)
			}))

			state, diagnostics := applyOperation(t, r, "create", nil, test.model, nil)
			require.False(t, diagnostics.HasError(), "%v", diagnostics)

			planned := tfsdk.Plan{Schema: state.Schema, Raw: r.keywords.transform(state.Raw, func(_ *tftypes.AttributePath, text string, _ []string) string { return strings.ToLower(text) })}
			if planned.Raw.Equal(state.Raw) {
				return
			}

			respelled++
			updating = true
			resp := resource.UpdateResponse{State: state}
			r.Update(ctx, resource.UpdateRequest{Plan: planned, State: state, Config: tfsdk.Config(planned)}, &resp)
			require.False(t, resp.Diagnostics.HasError(), "%v", resp.Diagnostics)
			assert.True(t, resp.State.Raw.Equal(planned.Raw), "state records the configured spelling")
		})
	}

	assert.Greater(t, respelled, 10)
}
