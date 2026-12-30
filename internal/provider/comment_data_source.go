package provider

import (
	"context"

	"github.com/hashicorp/terraform-plugin-framework/datasource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

var _ = registerDataSource(newCommentDataSource)

// newCommentDataSource reads a local object's annotation without taking ownership of its text.
func newCommentDataSource() datasource.DataSource {
	return newCatalogDataSource(catalogSpec{name: "comment", factory: newCommentResource, computed: []string{"text"}, identityFields: []string{"database", "object_type", "object", "schema", "column", "constraint"}, lookup: func(ctx context.Context, client *resourceClient, data *types.Object) (bool, error) {
		attributes := data.Attributes()
		model := commentModel{Database: attributes["database"].(types.String), ObjectType: attributes["object_type"].(types.String), Object: attributes["object"].(types.String), Schema: attributes["schema"].(types.String), Column: attributes["column"].(types.String), Constraint: attributes["constraint"].(types.String)}

		found, err := (&commentResource{*client}).read(ctx, &model)
		if err == nil && found {
			lookupValue(data, "text", model.Text)
		}

		return found, err
	}})
}
