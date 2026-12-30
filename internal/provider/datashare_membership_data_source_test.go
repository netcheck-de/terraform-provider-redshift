package provider

import (
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
)

var _ = registerParity(parityCase{source: newDatashareMembershipDataSource, resource: newDatashareMembershipResource, selectors: []string{"database", "datashare", "schema", "object_type"}})

// TestDatashareMembershipLookup reports full coverage for the tables and functions of a schema whose objects are all
// shared.
func TestDatashareMembershipLookup(t *testing.T) {
	for _, kind := range []string{"TABLES", "FUNCTIONS"} {
		c := fullCatalog()
		c.includeNew = false
		exerciseCatalogLookup(t, newDatashareMembershipDataSource, map[string]string{"database": "admin", "datashare": "producer", "schema": "serving", "object_type": kind}, map[string]attr.Value{"exists": types.BoolValue(true), "all": types.BoolValue(true)}, c)
	}
}

// TestDatashareMembershipRestrictedLookupIsObservational lets the lookup report the visible subset of a restricted
// catalog, where the resource fails closed.
func TestDatashareMembershipRestrictedLookupIsObservational(t *testing.T) {
	c := fullCatalog()
	f := fakeState[*fakeDatashares](c, "datashare")
	f.restricted = true
	f.bulkCandidates["TABLES"], f.bulkMembers["TABLES"] = nil, nil

	exerciseCatalogLookup(t, newDatashareMembershipDataSource, map[string]string{"database": "admin", "datashare": "producer", "schema": "serving", "object_type": "TABLES"}, map[string]attr.Value{"exists": types.BoolValue(true), "all": types.BoolValue(true)}, c)
}

// TestDatashareMembershipLookupDescriptionsAreObservational keeps resource-only requirements, such as all = true and
// include_new = false, out of the lookup's descriptions.
func TestDatashareMembershipLookupDescriptionsAreObservational(t *testing.T) {
	source := dataSourceSchema(newDatashareMembershipDataSource)
	all := source.Attributes["all"].GetMarkdownDescription()
	assert.Contains(t, all, "visible")
	assert.NotContains(t, all, "Must be true")
	assert.NotContains(t, all, "next apply")
	assert.NotContains(t, source.Attributes["schema"].GetMarkdownDescription(), "include_new = false")
}
