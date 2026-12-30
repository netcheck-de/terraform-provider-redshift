package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ = registerDataSource(newGrantDataSource)

// newGrantDataSource reads explicit role, user, or datashare privileges for one database/schema scope.
func newGrantDataSource() datasource.DataSource {
	return newCatalogDataSource(catalogSpec{name: "grant", factory: newGrantResource, computed: []string{"privileges"}, identityFields: []string{"database", "grantee", "grantee_type", "scope", "schema"}, lookup: func(ctx context.Context, client *resourceClient, data *types.Object) (bool, error) {
		attributes := data.Attributes()
		model := grantModel{
			Database: attributes["database"].(types.String), Schema: attributes["schema"].(types.String),
			Grantee: attributes["grantee"].(types.String), GranteeType: attributes["grantee_type"].(types.String), Scope: attributes["scope"].(types.String),
		}

		_, found, err := (&grantResource{*client}).read(ctx, &model)
		if err == nil && found {
			lookupValue(data, "privileges", model.Privileges)
			lookupValue(data, "grant_option_privileges", model.GrantOptionPrivileges)
		}

		return found, err
	}})
}
