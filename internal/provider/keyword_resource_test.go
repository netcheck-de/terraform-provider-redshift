package provider

import (
	"context"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema/planmodifier"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/hashicorp/terraform-plugin-go/tftypes"
	testresource "github.com/hashicorp/terraform-plugin-testing/helper/resource"
	"github.com/hashicorp/terraform-plugin-testing/plancheck"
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
