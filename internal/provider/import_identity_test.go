package provider

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// importedID imports an ID through the registered resource, as Terraform does, and returns the recorded ID.
func importedID(t *testing.T, factory func() resource.Resource, id string) (string, diag.Diagnostics) {
	t.Helper()

	ctx := context.Background()
	r := registeredWrapper(factory)()
	resp := resource.ImportStateResponse{State: emptyState(t, r)}
	r.(resource.ResourceWithImportState).ImportState(ctx, resource.ImportStateRequest{ID: id}, &resp)

	if resp.Diagnostics.HasError() {
		return "", resp.Diagnostics
	}

	var recorded types.String
	require.False(t, resp.State.GetAttribute(ctx, path.Root("id"), &recorded).HasError())

	return recorded.ValueString(), resp.Diagnostics
}

// registeredWrapper returns the factory as the provider registers it, with keyword handling.
func registeredWrapper(factory func() resource.Resource) func() resource.Resource {
	return withKeywords([]func() resource.Resource{factory})[0]
}

// TestImportRestoresCreatedIdentity imports the ID every resource records on create, requires the same ID back, and
// rejects the ID with one more key: a retired or misspelled key would otherwise be ignored and widen the object.
func TestImportRestoresCreatedIdentity(t *testing.T) {
	ctx := context.Background()

	for _, test := range lifecycleCases() {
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

			imported, diagnostics := importedID(t, test.new, id.ValueString())
			require.False(t, diagnostics.HasError(), "%v", diagnostics)
			assert.Equal(t, id.ValueString(), imported)

			var fields map[string]string
			require.NoError(t, json.Unmarshal([]byte(id.ValueString()), &fields))

			for _, key := range []string{"schema_name", "shcema", "workgroup_name"} {
				unknown := maps.Clone(fields)
				unknown[key] = "serving"
				_, diagnostics = importedID(t, test.new, identity(unknown).ValueString())
				require.True(t, diagnostics.HasError(), key)
				assert.Contains(t, diagnostics[0].Detail(), key)
			}
		})
	}
}

// TestImportCanonicalizesIdentity records one ID for every spelling of the same object.
func TestImportCanonicalizesIdentity(t *testing.T) {
	const namespace = "13b8833d-17c6-4f16-8fe4-1a018f5ed00d"

	for name, test := range map[string]struct {
		factory       func() resource.Resource
		id, canonical map[string]string
	}{
		"namespace ARN": {
			newDatashareGrantResource,
			map[string]string{"database": "sales", "datashare": "orders", "consumer_namespace": "arn:aws:redshift:eu-central-1:123456789012:namespace:" + namespace},
			map[string]string{"database": "sales", "datashare": "orders", "consumer_namespace": namespace},
		},
		"local database and lowercase keywords": {
			newObjectGrantResource,
			map[string]string{"database": "sales", "database_type": "local", "schema": "serving", "object": "orders", "object_type": "table", "grantee": "readers", "grantee_type": "role"},
			map[string]string{"database": "sales", "schema": "serving", "object": "orders", "object_type": "TABLE", "grantee": "readers", "grantee_type": "ROLE"},
		},
		"argument type aliases": {
			newObjectGrantResource,
			map[string]string{"database": "sales", "schema": "serving", "object": "f", "object_type": "FUNCTION", "arguments": "int, varchar(10)", "grantee": "readers", "grantee_type": "ROLE"},
			map[string]string{"database": "sales", "schema": "serving", "object": "f", "object_type": "FUNCTION", "arguments": "INTEGER, CHARACTER VARYING", "grantee": "readers", "grantee_type": "ROLE"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			imported, diagnostics := importedID(t, test.factory, identity(test.id).ValueString())
			require.False(t, diagnostics.HasError(), "%v", diagnostics)
			assert.JSONEq(t, identity(test.canonical).ValueString(), imported)
		})
	}
}

// TestEveryImportRejectsUnknownFields covers the resources without a shared lifecycle case as well.
func TestEveryImportRejectsUnknownFields(t *testing.T) {
	// These select the recipient key first and report the missing one.
	recipients := []string{"role_grant", "datashare_grant"}

	for _, factory := range registeredResources() {
		name := registeredResourceName(factory)

		r := factory()
		if _, ok := r.(resource.ResourceWithImportState); !ok {
			continue
		}

		resp := resource.ImportStateResponse{State: emptyState(t, r)}
		r.(resource.ResourceWithImportState).ImportState(context.Background(), resource.ImportStateRequest{ID: `{"shcema":"serving"}`}, &resp)
		require.True(t, resp.Diagnostics.HasError(), name)

		if !slices.Contains(recipients, name) && !strings.HasPrefix(resp.Diagnostics[0].Summary(), "Import not supported") {
			assert.Contains(t, resp.Diagnostics[0].Detail(), "Unknown fields: shcema", name)
		}
	}
}
