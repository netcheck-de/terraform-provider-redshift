package provider

import (
	"context"
	"encoding/json"
	"maps"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestLegacyIdentityUpgrade creates every object, gives its ID the warehouse and administration database that IDs held
// before version 0.5, and requires the state upgrade to restore the current ID. TestStateUpgradeRenamesAttributes covers
// the resources whose names changed as well.
func TestLegacyIdentityUpgrade(t *testing.T) {
	ctx := context.Background()

	for _, test := range lifecycleCases() {
		typeName := "redshift_" + resourceTypeName(test.new)
		if _, renamed := stateUpgradeCases[typeName]; renamed {
			continue
		}

		t.Run(test.name, func(t *testing.T) {
			c := test.catalog()
			if test.absent != nil {
				test.absent(c)
			}

			test.applyPrepare(c, "create")

			r := test.new()
			configureTestResource(t, r, c)
			state, diagnostics := applyOperation(t, r, "create", nil, test.model, nil)
			require.False(t, diagnostics.HasError(), "%v", diagnostics)

			var id types.String
			require.False(t, state.GetAttribute(ctx, path.Root("id"), &id).HasError())

			prior := map[string]string{}

			var database types.String
			if !state.GetAttribute(ctx, path.Root("database"), &database).HasError() {
				prior["database"] = database.ValueString()
			}

			for _, field := range warehouseIdentityFields {
				prior["id"] = legacyIdentity(t, id.ValueString(), field)
				encoded, err := json.Marshal(prior)
				require.NoError(t, err)
				assert.Equal(t, id.ValueString(), upgradedState(t, test.new, typeName, string(encoded))["id"], field)

				imported := resource.ImportStateResponse{State: emptyState(t, r)}
				r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: prior["id"]}, &imported)
				require.True(t, imported.Diagnostics.HasError(), "legacy IDs are supported only in existing state")
			}
		})
	}
}

// legacyIdentity adds the connection selector and, unless the ID has a database of its own, the administration database.
func legacyIdentity(t *testing.T, id, field string) string {
	t.Helper()

	var fields map[string]string
	require.NoError(t, json.Unmarshal([]byte(id), &fields))

	legacy := maps.Clone(fields)

	legacy[field] = "warehouse"
	if legacy["database"] == "" {
		legacy["database"] = "admin"
	}

	encoded, err := json.Marshal(legacy)
	require.NoError(t, err)

	return string(encoded)
}
