package provider

import (
	"context"
	"testing"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/diag"
	"github.com/hashicorp/terraform-plugin-framework/path"
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/resource/schema"
	"github.com/hashicorp/terraform-plugin-framework/schema/validator"
	"github.com/hashicorp/terraform-plugin-framework/types"
	"github.com/stretchr/testify/assert"
)

// TestCollectionsRejectNullElements requires every configurable list and set of strings to reject a null element, which
// would otherwise be dropped and could revoke what the element was meant to name.
func TestCollectionsRejectNullElements(t *testing.T) {
	total := 0

	var check func(name string, attributes map[string]schema.Attribute, blocks map[string]schema.Block)

	check = func(prefix string, attributes map[string]schema.Attribute, blocks map[string]schema.Block) {
		for name, attribute := range attributes {
			var diagnostics diag.Diagnostics

			switch attribute := attribute.(type) {
			case schema.ListAttribute:
				if attribute.ElementType != types.StringType || !attribute.Required && !attribute.Optional {
					continue
				}

				diagnostics = nullListDiagnostics(attribute.Validators)
			case schema.SetAttribute:
				if attribute.ElementType != types.StringType || !attribute.Required && !attribute.Optional {
					continue
				}

				diagnostics = nullSetDiagnostics(attribute.Validators)
			case schema.MapAttribute:
				element, ok := attribute.ElementType.(types.SetType)
				if !ok {
					continue
				}

				value := types.MapValueMust(element, map[string]attr.Value{"SELECT": types.SetValueMust(types.StringType, []attr.Value{types.StringNull()})})

				for _, candidate := range attribute.Validators {
					resp := validator.MapResponse{}
					candidate.ValidateMap(context.Background(), validator.MapRequest{Path: path.Root(name), PathExpression: path.MatchRoot(name), ConfigValue: value}, &resp)
					diagnostics.Append(resp.Diagnostics...)
				}
			default:
				continue
			}

			total++

			assert.True(t, diagnostics.HasError(), "%s.%s accepts a null element", prefix, name)
		}

		for name, block := range blocks {
			switch block := block.(type) {
			case schema.SingleNestedBlock:
				check(prefix+"."+name, block.Attributes, block.Blocks)
			case schema.ListNestedBlock:
				check(prefix+"."+name, block.NestedObject.Attributes, block.NestedObject.Blocks)
			case schema.SetNestedBlock:
				check(prefix+"."+name, block.NestedObject.Attributes, block.NestedObject.Blocks)
			}
		}
	}

	for _, factory := range registeredResources() {
		var response resource.SchemaResponse
		factory().Schema(context.Background(), resource.SchemaRequest{}, &response)
		check(registeredResourceName(factory), response.Schema.Attributes, response.Schema.Blocks)
	}

	assert.Greater(t, total, 20)
}

// nullListDiagnostics validates a list holding only null.
func nullListDiagnostics(validators []validator.List) diag.Diagnostics {
	var resp validator.ListResponse

	value := types.ListValueMust(types.StringType, []attr.Value{types.StringNull()})
	for _, candidate := range validators {
		candidate.ValidateList(context.Background(), validator.ListRequest{Path: path.Root("list"), PathExpression: path.MatchRoot("list"), ConfigValue: value}, &resp)
	}

	return resp.Diagnostics
}

// nullSetDiagnostics validates a set holding only null.
func nullSetDiagnostics(validators []validator.Set) diag.Diagnostics {
	var resp validator.SetResponse

	value := types.SetValueMust(types.StringType, []attr.Value{types.StringNull()})
	for _, candidate := range validators {
		candidate.ValidateSet(context.Background(), validator.SetRequest{Path: path.Root("set"), PathExpression: path.MatchRoot("set"), ConfigValue: value}, &resp)
	}

	return resp.Diagnostics
}
